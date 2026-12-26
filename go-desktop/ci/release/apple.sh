#!/usr/bin/env bash
# apple.sh: the Developer ID, for the runner that builds the macOS files.
#
#	apple.sh keychain           the certificate, for the rest of the job
#	apple.sh notary             the key to Apple's notary, likewise
#	apple.sh sign <program...>  sign and notarize programs that ship on their own
#	apple.sh verify <app> <dmg> what ci/release made is signed, notarized, stapled
#
# keychain takes APPLE_CERTIFICATE (base64 of a .p12) and APPLE_CERTIFICATE_PASSWORD,
# notary APPLE_API_KEY_P8, APPLE_API_KEY and APPLE_API_ISSUER: the secrets of
# release.yml. Both tell ci/release through the job's environment.
# scripts/ci-macos-sign.sh is not used because it hands the certificate's
# password to "security" in its arguments.
set -euo pipefail
[ -n "${GITHUB_ACTIONS:-}" ] || { echo "for a throwaway runner only" >&2; exit 2; }
IDENTITY="Developer ID Application: Yung Chun Chuang (37HFR5V2JJ)"
TEAM=37HFR5V2JJ
PROFILE=aghub-release # that of mygo.json

umask 077
work=$(mktemp -d "$RUNNER_TEMP/apple.XXXXXX")
trap 'rm -rf "$work"' EXIT

need() {
	local name
	for name; do
		[ -n "${!name:-}" ] || { echo "$name is not set" >&2; exit 1; }
	done
}

keychain() {
	need APPLE_CERTIFICATE APPLE_CERTIFICATE_PASSWORD
	local kc=$RUNNER_TEMP/aghub-signing.keychain-db pass
	# security takes passwords as arguments only. So the .p12 gets a new one, of
	# this job, and that one is of no use once the runner is gone.
	pass=$(uuidgen)
	printf '%s' "$APPLE_CERTIFICATE" | base64 --decode >"$work/cert.p12"
	/usr/bin/openssl pkcs12 -in "$work/cert.p12" -passin env:APPLE_CERTIFICATE_PASSWORD -nodes -out "$work/cert.pem"
	PASS=$pass /usr/bin/openssl pkcs12 -export -in "$work/cert.pem" -passout env:PASS -out "$work/new.p12"
	security create-keychain -p "$pass" "$kc"
	security set-keychain-settings -lut 7200 "$kc"
	security unlock-keychain -p "$pass" "$kc"
	security import "$work/new.p12" -k "$kc" -P "$pass" -T /usr/bin/codesign
	security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$pass" "$kc" >/dev/null
	# codesign finds the certificate, and its chain, through the search list.
	security list-keychains -d user -s "$kc" login.keychain-db
	echo "APPLE_SIGNING_IDENTITY=$IDENTITY" >>"$GITHUB_ENV"
}

notary() {
	need APPLE_API_KEY_P8 APPLE_API_KEY APPLE_API_ISSUER
	printf '%s\n' "$APPLE_API_KEY_P8" >"$work/key.p8"
	# The ID and the issuer only name the key; notarytool takes them no other way.
	xcrun notarytool store-credentials "$PROFILE" --key "$work/key.p8" --key-id "$APPLE_API_KEY" --issuer "$APPLE_API_ISSUER"
	echo "NOTARIZE=1" >>"$GITHUB_ENV"
}

signed() { # <file>: by our team, with a time stamp
	local info
	codesign --verify --strict --verbose=2 "$1"
	info=$(codesign --display --verbose=2 "$1" 2>&1)
	grep -q "^TeamIdentifier=$TEAM$" <<<"$info" || { echo "$1 is not signed by team $TEAM" >&2; exit 1; }
	grep -q '^Timestamp=' <<<"$info" || { echo "$1 has no secure timestamp" >&2; exit 1; }
}

sign() {
	local file name zip=$work/programs.zip
	for file; do
		name=$(basename "$file")
		# As the Rust releases name themselves, for what the system remembers of them.
		codesign --force --options runtime --timestamp --identifier "${name:0:9}" -s "$IDENTITY" "$file"
		signed "$file"
		zip -qj "$zip" "$file"
	done
	# A bare program holds no ticket: Gatekeeper asks Apple for it.
	xcrun notarytool submit "$zip" --keychain-profile "$PROFILE" --wait --timeout 30m --output-format json | tee "$zip.json"
	grep -Eq '"status" *: *"Accepted"' "$zip.json"
}

verify() {
	signed "$1"
	signed "$2"
	xcrun stapler validate "$1"
	xcrun stapler validate "$2"
	spctl --assess --type execute --verbose=2 "$1"
	spctl --assess --type open --context context:primary-signature --verbose=2 "$2"
}

"$@"
