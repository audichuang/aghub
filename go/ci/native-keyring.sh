#!/usr/bin/env bash
# The native keyring tests, against a throwaway keyring. CI only: it replaces the
# default keychain and writes to the credential store.
set -euo pipefail
if [ -z "${CI:-}" ]; then
    echo "refusing to run outside CI: this writes to the real keyring" >&2
    exit 1
fi
cd "$(dirname "$0")/.."
export AGHUB_TEST_NATIVE_KEYRING=1
run=(go test -count=1 -v ./internal/keyring/)

case "$(uname -s)" in
Linux)
    sudo apt-get update -qq
    sudo apt-get install -y -qq gnome-keyring dbus >/dev/null
    dbus-run-session -- bash -c 'printf ci | gnome-keyring-daemon --unlock --components=secrets >/dev/null && exec "$@"' _ "${run[@]}"
    ;;
Darwin)
    export AGHUB_TEST_KEYCHAIN="$RUNNER_TEMP/aghub-test.keychain-db"
    export AGHUB_TEST_KEYCHAIN_PASSWORD=ci
    security create-keychain -p "$AGHUB_TEST_KEYCHAIN_PASSWORD" "$AGHUB_TEST_KEYCHAIN"
    security set-keychain-settings "$AGHUB_TEST_KEYCHAIN"
    security unlock-keychain -p "$AGHUB_TEST_KEYCHAIN_PASSWORD" "$AGHUB_TEST_KEYCHAIN"
    security list-keychains -d user -s "$AGHUB_TEST_KEYCHAIN"
    security default-keychain -d user -s "$AGHUB_TEST_KEYCHAIN"
    "${run[@]}"
    ;;
*) "${run[@]}" ;;
esac
