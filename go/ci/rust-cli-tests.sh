#!/usr/bin/env bash
# Runs the Rust CLI's own tests, crates/cli/tests, against the Go build.
#   go/ci/rust-cli-tests.sh          here: needs cargo, go and git, on Linux or macOS
#   go/ci/rust-cli-tests.sh <host>   the same in a copy of this checkout over ssh, removed
#                                    afterwards; it goes under $AGHUB_REMOTE_DIR (/tmp)
# Fails unless exactly the tests in rust-cli-tests-known.txt fail.
set -euo pipefail
cd "$(dirname "$0")/../.."

if [ $# -gt 0 ]; then
    host=$1
    dir=$(ssh -n "$host" "mktemp -d '${AGHUB_REMOTE_DIR:-/tmp}/aghub-cli-tests.XXXXXX'")
    trap 'ssh -n "$host" "rm -rf -- '"'$dir'"'"' EXIT
    git ls-files -z --cached --others --exclude-standard -- Cargo.toml Cargo.lock .cargo crates fixtures skills .agents go |
        while IFS= read -r -d '' file; do
            if [ -e "$file" ] || [ -L "$file" ]; then printf '%s\0' "$file"; fi
        done | rsync -a --from0 --files-from=- ./ "$host:$dir/src/"
    # A login shell, for the PATH that has cargo and go.
    ssh -n "$host" "cd '$dir' && mkdir tmp && TMPDIR='$dir/tmp' bash -lc 'bash src/go/ci/rust-cli-tests.sh'"
    exit
fi

root=$PWD
work=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$work"' EXIT
mkdir "$work/home" "$work/tmp"

# The tag gives the Go build the environment hooks of a Rust debug build.
(cd go && CGO_ENABLED=0 go build -trimpath -tags testhooks -o "$work/aghub-cli" ./cmd/aghub-cli)
nice -n 15 cargo test --quiet --no-run --locked -j "${JOBS:-6}" -p aghub-cli --tests --message-format json >"$work/build.json"
# One program per file in crates/cli/tests; the unit tests in src are Rust internals.
programs=$(grep '"kind":\["test"\]' "$work/build.json" | sed -n 's/.*"executable":"\([^"]*\)".*/\1/p')
files=$(find crates/cli/tests -maxdepth 1 -name '*.rs' | wc -l)
if [ "$(wc -w <<<"$programs")" -ne "$files" ]; then
    echo "expected $((files)) test programs, cargo built: $programs"
    exit 1
fi

path=$(dirname "$(command -v git)"):/usr/bin:/bin
run() { # cli program args...
    (cd "$root/crates/cli" && env -i PATH="$path" HOME="$work/home" TMPDIR="$work/tmp" \
        "CARGO_BIN_EXE_aghub-cli=$1" "$2" --test-threads "${JOBS:-6}" "${@:3}")
}

status=0
: >"$work/failed"
for program in $programs; do
    name=$(basename "$program")
    # Without the Go build in place nothing may pass, or it is the Rust one that was tested.
    if run /nonexistent "$program" --exact test_agent_list_unknown_agent_fails | grep -q '1 passed'; then
        echo "$name does not run the program it is given"
        exit 1
    fi
    run "$work/aghub-cli" "$program" >"$work/$name.log" 2>&1 || true
    if ! grep '^test result: ' "$work/$name.log"; then
        tail -n 40 "$work/$name.log"
        exit 1
    fi
    sed -n 's/^test \(.*\) \.\.\. FAILED$/\1/p' "$work/$name.log" >>"$work/failed"
done
sort -u "$work/failed" -o "$work/failed"
sed 's/[[:space:]]*#.*//; /^$/d' go/ci/rust-cli-tests-known.txt | sort -u >"$work/known"

while read -r test; do
    echo "FAILED, not in rust-cli-tests-known.txt: $test"
    awk -v head="---- $test stdout ----" '/^---- |^failures:$/ {on = $0 == head} on' "$work"/*.log
    status=1
done < <(comm -23 "$work/failed" "$work/known")
while read -r test; do
    echo "in rust-cli-tests-known.txt, but it did not fail: $test"
    status=1
done < <(comm -13 "$work/failed" "$work/known")
exit $status
