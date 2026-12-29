#!/usr/bin/env bash
# Offline reproducibility tests for the vendored AmneziaWG installer.
# Safe to run anywhere: never fetches the network and never executes the
# installer; it only hashes files and applies the patch in a temp directory.
set -euo pipefail
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)

"$SCRIPT_DIR/update.sh" --check

TMP=$(mktemp -d "${TMPDIR:-/tmp}/awg-installer-test.XXXXXX")
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$TMP/reverse" "$TMP/forward"
cp "$SCRIPT_DIR/../../packaging/scripts/install_amneziawg.sh" "$TMP/reverse/install_amneziawg.sh"
patch --batch --reverse --fuzz=0 -p1 -d "$TMP/reverse" < "$SCRIPT_DIR/avari.patch" >/dev/null
cp "$TMP/reverse/install_amneziawg.sh" "$TMP/forward/install_amneziawg.sh"
patch --batch --forward --fuzz=0 -p1 -d "$TMP/forward" < "$SCRIPT_DIR/avari.patch" >/dev/null
cmp -s "$TMP/forward/install_amneziawg.sh" "$SCRIPT_DIR/../../packaging/scripts/install_amneziawg.sh"
cmp -s "$SCRIPT_DIR/../../packaging/scripts/install_amneziawg.sh" "$SCRIPT_DIR/../../internal/protocol/awg/scripts/install_amneziawg.sh"
echo "awg-installer reproducibility tests passed"
