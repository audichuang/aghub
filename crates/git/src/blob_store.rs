//! On-disk, content-addressed blob store shared across processes.
//!
//! A git blob oid IS the hash of its bytes, so an entry can never go stale and
//! needs no invalidation: every read re-hashes and treats a mismatch (torn
//! write, disk corruption, tampering) as a miss. That makes it safe to share
//! between repositories and credentials too — a hit only returns bytes whose
//! hash the caller already holds from a tree it was allowed to read.
//!
//! Writes go to a temp file in the target dir and are renamed into place, so
//! concurrent CLI / desktop / scheduled runs never see a half-written entry.
//! Every failure is a miss or a skipped write, never an error: this is a cache.
//!
//! Both stores are byte-capped and evict least-recently-USED first: a hit
//! refreshes the entry's mtime, so an unmoved source keeps its ETag (and its
//! free 304) while superseded trees age out. Without this the ETag store grew
//! one full `?recursive=1` tree per upstream commit, forever — a large repo
//! (14 MB tree) re-checked a few times a day reached 1.6 GiB in a month.

use std::path::{Path, PathBuf};
use std::sync::{Arc, Once};
use std::time::{Duration, SystemTime};

use crate::tree::BlobHasher;

/// Size cap of the blob store. gix backfill writes every file of a fetched
/// repo, so it must hold a few large repos' worth of tips.
const BLOB_STORE_MAX_BYTES: u64 = 256 << 20;
/// Size cap of the ETag store: comfortably above the live set (one tree per
/// tracked repo tip; the largest seen is ~14 MB) so a still-current entry is
/// never the one evicted.
const ETAG_STORE_MAX_BYTES: u64 = 128 << 20;
/// Files this young are never deleted: another process may still be writing a
/// temp file, and the entry just written must survive the sweep it triggered.
const SWEEP_MIN_AGE: Duration = Duration::from_secs(60);

/// Directory of blobs keyed by lowercase SHA-1 oid (`<oid[..2]>/<oid[2..]>`).
#[derive(Clone, Debug)]
pub struct BlobStore {
	dir: PathBuf,
	cap: Cap,
}

impl BlobStore {
	/// A store rooted at `dir` (created lazily on first write).
	pub fn new(dir: impl Into<PathBuf>) -> Self {
		Self {
			dir: dir.into(),
			cap: Cap::new(BLOB_STORE_MAX_BYTES),
		}
	}

	/// The entry path, or `None` for anything that is not a 40-hex oid — the
	/// oid comes from a server response and must never steer a path.
	fn path(&self, oid: &str) -> Option<PathBuf> {
		let valid = oid.len() == 40
			&& oid.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f'));
		valid.then(|| self.dir.join(&oid[..2]).join(&oid[2..]))
	}

	/// Whether an entry exists. Cheap; does not verify — [`Self::get`] does.
	pub fn contains(&self, oid: &str) -> bool {
		self.path(oid).is_some_and(|p| p.is_file())
	}

	/// The bytes for `oid`, only if they still hash to it.
	pub fn get(&self, oid: &str) -> Option<Vec<u8>> {
		let path = self.path(oid)?;
		let bytes = std::fs::read(&path).ok()?;
		(blob_oid(&bytes).as_deref() == Some(oid)).then(|| {
			touch(&path);
			bytes
		})
	}

	/// Store `bytes` under `oid` if they hash to it; otherwise do nothing.
	/// Overwrites: callers only `put` after a verified miss, and a corrupted
	/// entry must be replaced or it would miss forever.
	pub fn put(&self, oid: &str, bytes: &[u8]) {
		let Some(path) = self.path(oid) else { return };
		if blob_oid(bytes).as_deref() != Some(oid) {
			return;
		}
		if let Err(e) = write_atomic(&path, bytes) {
			log::debug!("blob store: skipped writing {oid}: {e}");
		}
		self.cap.sweep_once(&self.dir);
	}
}

/// On-disk ETag cache for GitHub JSON GETs (`/commits/<ref>`, `/git/trees/<sha>`).
///
/// A conditional request answered `304 Not Modified` while authorized does not
/// count against the REST rate limit, so a repeated tip check of an unmoved
/// source costs nothing. Keyed by the full URL (no token): the SERVER decides
/// the 304 for this request's own credential — one that cannot read the repo
/// gets a 404, never the cached body. Each entry stores its URL and is ignored
/// unless it matches, so a key-hash collision is a miss. Failures are misses.
/// A tree URL names its tree SHA, so every upstream commit adds an entry that
/// is never asked for again once the tip moves: the byte cap is what removes it.
#[derive(Clone, Debug)]
pub struct EtagStore {
	dir: PathBuf,
	cap: Cap,
}

impl EtagStore {
	/// A store rooted at `dir` (created lazily on first write).
	pub fn new(dir: impl Into<PathBuf>) -> Self {
		Self {
			dir: dir.into(),
			cap: Cap::new(ETAG_STORE_MAX_BYTES),
		}
	}

	fn path(&self, url: &str) -> Option<PathBuf> {
		let key = blob_oid(url.as_bytes())?;
		Some(self.dir.join(&key[..2]).join(&key[2..]))
	}

	/// `(etag, body)` last stored for exactly `url`.
	pub fn get(&self, url: &str) -> Option<(String, Vec<u8>)> {
		let path = self.path(url)?;
		let raw = std::fs::read(&path).ok()?;
		let mut parts = raw.splitn(3, |b| *b == b'\n');
		let (stored_url, etag, body) =
			(parts.next()?, parts.next()?, parts.next()?);
		if stored_url != url.as_bytes() || etag.is_empty() {
			return None;
		}
		let etag = String::from_utf8(etag.to_vec()).ok()?;
		touch(&path);
		Some((etag, body.to_vec()))
	}

	/// Remember `body` as the representation `etag` names for `url`.
	pub fn put(&self, url: &str, etag: &str, body: &[u8]) {
		if url.contains('\n') || etag.contains('\n') || etag.is_empty() {
			return;
		}
		let Some(path) = self.path(url) else { return };
		let mut raw = format!("{url}\n{etag}\n").into_bytes();
		raw.extend_from_slice(body);
		if let Err(e) = write_atomic(&path, &raw) {
			log::debug!("etag store: skipped writing {url}: {e}");
		}
		self.cap.sweep_once(&self.dir);
	}
}

/// A store's byte cap, enforced at most once per store instance (its first
/// write): one CLI run or API request trims, and a run that writes nothing —
/// every source unmoved — never scans the directory.
#[derive(Clone, Debug)]
struct Cap {
	max_bytes: u64,
	swept: Arc<Once>,
}

impl Cap {
	fn new(max_bytes: u64) -> Self {
		Self {
			max_bytes,
			swept: Arc::new(Once::new()),
		}
	}

	fn sweep_once(&self, dir: &Path) {
		self.swept.call_once(|| sweep(dir, self.max_bytes));
	}
}

/// Delete least-recently-used entries (oldest mtime first) until the store's
/// two-level `<xx>/<rest>` layout holds at most `max_bytes`. Best effort: an
/// entry another process deletes or reads meanwhile is just a miss for it.
fn sweep(dir: &Path, max_bytes: u64) {
	let Ok(shards) = std::fs::read_dir(dir) else {
		return;
	};
	let mut files = Vec::new();
	let mut total = 0u64;
	for shard in shards.flatten() {
		let Ok(entries) = std::fs::read_dir(shard.path()) else {
			continue;
		};
		for entry in entries.flatten() {
			let Ok(meta) = entry.metadata() else { continue };
			if !meta.is_file() {
				continue;
			}
			total += meta.len();
			let mtime = meta.modified().unwrap_or(SystemTime::UNIX_EPOCH);
			files.push((mtime, meta.len(), entry.path()));
		}
	}
	if total <= max_bytes {
		return;
	}
	let protect_after = SystemTime::now()
		.checked_sub(SWEEP_MIN_AGE)
		.unwrap_or(SystemTime::UNIX_EPOCH);
	files.sort_by_key(|(mtime, _, _)| *mtime);
	for (mtime, len, path) in files {
		if total <= max_bytes || mtime > protect_after {
			break;
		}
		if std::fs::remove_file(&path).is_ok() {
			total -= len;
		}
	}
}

/// Mark an entry as just used so the LRU sweep keeps it. Write access is what
/// Windows needs to set times; opening for write does not truncate.
fn touch(path: &Path) {
	let _ = std::fs::OpenOptions::new()
		.write(true)
		.open(path)
		.and_then(|f| f.set_modified(SystemTime::now()));
}

/// Temp file in the target dir, then rename: concurrent CLI / desktop /
/// scheduled runs never see a half-written entry.
fn write_atomic(path: &std::path::Path, bytes: &[u8]) -> std::io::Result<()> {
	let parent = path
		.parent()
		.ok_or_else(|| std::io::Error::other("entry path has no parent"))?;
	std::fs::create_dir_all(parent)?;
	let mut tmp = tempfile::NamedTempFile::new_in(parent)?;
	std::io::Write::write_all(&mut tmp, bytes)?;
	tmp.persist(path).map_err(|e| e.error)?;
	Ok(())
}

fn blob_oid(bytes: &[u8]) -> Option<String> {
	let mut hasher = BlobHasher::new(bytes.len() as u64);
	hasher.update(bytes);
	hasher.finish()
}

#[cfg(test)]
mod tests {
	use super::*;

	// `git hash-object` of "hello\n".
	const HELLO: &str = "ce013625030ba8dba906f756967f9e9ca394464a";
	// `git hash-object /dev/null`.
	const EMPTY: &str = "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391";

	#[test]
	fn round_trips_and_rejects_what_does_not_hash() {
		let dir = tempfile::tempdir().unwrap();
		let store = BlobStore::new(dir.path());
		store.put(HELLO, b"not hello\n");
		assert!(
			!store.contains(HELLO),
			"mismatched bytes must not be stored"
		);
		store.put(HELLO, b"hello\n");
		assert_eq!(store.get(HELLO).as_deref(), Some(&b"hello\n"[..]));
	}

	#[test]
	fn a_corrupted_entry_reads_as_a_miss() {
		let dir = tempfile::tempdir().unwrap();
		let store = BlobStore::new(dir.path());
		store.put(HELLO, b"hello\n");
		std::fs::write(store.path(HELLO).unwrap(), b"tampered\n").unwrap();
		assert_eq!(store.get(HELLO), None);
	}

	#[test]
	fn an_etag_entry_serves_only_its_own_url() {
		let dir = tempfile::tempdir().unwrap();
		let store = EtagStore::new(dir.path());
		store.put("https://h/a", "W/\"1\"", b"{\"sha\":\"x\"}\n");
		assert_eq!(
			store.get("https://h/a"),
			Some(("W/\"1\"".to_string(), b"{\"sha\":\"x\"}\n".to_vec()))
		);
		assert_eq!(store.get("https://h/b"), None);
		// A colliding key on disk still names its own URL: a miss, never b's body.
		let b_path = store.path("https://h/b").unwrap();
		std::fs::create_dir_all(b_path.parent().unwrap()).unwrap();
		std::fs::copy(store.path("https://h/a").unwrap(), b_path).unwrap();
		assert_eq!(store.get("https://h/b"), None);
	}

	fn age(path: &Path, secs: u64) {
		let when = SystemTime::now() - Duration::from_secs(secs);
		std::fs::OpenOptions::new()
			.write(true)
			.open(path)
			.unwrap()
			.set_modified(when)
			.unwrap();
	}

	/// The upall leak: each upstream commit adds a tree entry under a new URL.
	/// Past the cap the superseded trees go, oldest first, while the entry an
	/// unmoved source just revalidated (`get` before its 304) stays — so the
	/// next check still sends If-None-Match and costs no quota.
	#[test]
	fn the_etag_store_evicts_superseded_trees_but_keeps_what_was_just_used() {
		let dir = tempfile::tempdir().unwrap();
		let mut store = EtagStore::new(dir.path());
		let tree = vec![b'x'; 1000];
		let old_a =
			"https://api.github.com/repos/o/r/git/trees/aaa?recursive=1";
		let old_b =
			"https://api.github.com/repos/o/r/git/trees/bbb?recursive=1";
		let unmoved =
			"https://api.github.com/repos/o/s/git/trees/ccc?recursive=1";
		for url in [old_a, old_b, unmoved] {
			store.put(url, "W/\"1\"", &tree);
		}
		age(&store.path(old_a).unwrap(), 3 * 3600);
		age(&store.path(old_b).unwrap(), 2 * 3600);
		age(&store.path(unmoved).unwrap(), 4 * 3600);
		assert!(store.get(unmoved).is_some(), "the unmoved source re-checks");

		store = EtagStore {
			cap: Cap::new(2500),
			..store
		};
		let tip = "https://api.github.com/repos/o/r/git/trees/ddd?recursive=1";
		store.put(tip, "W/\"2\"", &tree);

		assert_eq!(store.get(old_a), None, "oldest superseded tree evicted");
		assert_eq!(
			store.get(old_b),
			None,
			"next oldest evicted to fit the cap"
		);
		assert!(store.get(unmoved).is_some(), "a just-used entry survives");
		assert!(store.get(tip).is_some(), "the entry just written survives");
	}

	#[test]
	fn the_blob_store_sweeps_once_per_instance_and_spares_young_files() {
		let dir = tempfile::tempdir().unwrap();
		let store = BlobStore {
			dir: dir.path().to_path_buf(),
			cap: Cap::new(1),
		};
		store.put(HELLO, b"hello\n");
		assert!(store.contains(HELLO), "younger than SWEEP_MIN_AGE: kept");
		age(&store.path(HELLO).unwrap(), 3600);
		// Same instance: already swept on its first write, no second scan.
		store.put(HELLO, b"hello\n");
		age(&store.path(HELLO).unwrap(), 3600);
		store.put(EMPTY, b"");
		assert!(store.contains(HELLO), "one sweep per instance");
		let next = BlobStore {
			dir: dir.path().to_path_buf(),
			cap: Cap::new(1),
		};
		next.put(EMPTY, b"");
		assert!(
			!store.contains(HELLO),
			"a new instance trims the stale entry"
		);
	}

	#[test]
	fn a_non_oid_never_becomes_a_path() {
		let store = BlobStore::new("/nonexistent");
		assert!(store.path("../../etc/passwd").is_none());
		assert!(store.path(&"A".repeat(40)).is_none());
	}
}
