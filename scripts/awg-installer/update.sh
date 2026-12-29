#!/usr/bin/env bash
# Rebuild the Avari-patched AmneziaWG installer from the pinned upstream file.
#
#   scripts/awg-installer/update.sh --check
#   scripts/awg-installer/update.sh --apply [--upstream-file PATH]
#
# --check validates the two vendored copies, their Go SHA-256 constant, the
# patch checksum, and the off-line patch round trip (patched -> upstream ->
# patched). --apply downloads the pinned upstream commit (or uses the supplied
# file), verifies its checksum, applies scripts/awg-installer/avari.patch,
# verifies the result checksum, and updates both copies plus the Go constant.
# The installer itself is never executed.
set -euo pipefail
export LC_ALL=C

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(CDPATH= cd -- "$SCRIPT_DIR/../.." && pwd)
PATCH_FILE="$SCRIPT_DIR/avari.patch"
# shellcheck source=manifest.env
. "$SCRIPT_DIR/manifest.env"

PACKAGED="$ROOT/packaging/scripts/install_amneziawg.sh"
EMBEDDED="$ROOT/internal/protocol/awg/scripts/install_amneziawg.sh"
GO_FILE="$ROOT/internal/protocol/awg/amneziawg.go"

tmpdir=
cleanup() { [[ -n "$tmpdir" ]] && rm -rf "$tmpdir"; }
trap cleanup EXIT

die() { printf 'error: %s\n' "$*" >&2; exit 1; }

sha256_file() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | awk '{print $1}'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$1" | awk '{print $1}'
    elif command -v openssl >/dev/null 2>&1; then
        openssl dgst -sha256 "$1" | awk '{print $NF}'
    else
        die "need sha256sum, shasum or openssl"
    fi
}

need_file() { [[ -f "$1" ]] || die "missing file: $1"; }

check_patch_hash() {
    need_file "$PATCH_FILE"
    local got
    got=$(sha256_file "$PATCH_FILE")
    [[ "$got" == "$PATCH_SHA256" ]] || die "avari.patch SHA-256 mismatch: got $got, want $PATCH_SHA256"
}

go_sha_count() {
    need_file "$GO_FILE"
    grep -Ec "^[[:space:]]*amneziaWGInstallerSHA256 = \"${1}\"$" "$GO_FILE" || true
}

check_local() {
    need_file "$PACKAGED"
    need_file "$EMBEDDED"
    check_patch_hash
    cmp -s "$PACKAGED" "$EMBEDDED" || die "packaged and embedded installers differ"
    local got
    got=$(sha256_file "$PACKAGED")
    [[ "$got" == "$AVARI_SHA256" ]] || die "installer SHA-256 mismatch: got $got, want $AVARI_SHA256"
    [[ $(go_sha_count "$AVARI_SHA256") == 1 ]] || die "amneziaWGInstallerSHA256 in $GO_FILE does not match $AVARI_SHA256"

    tmpdir=$(mktemp -d "${TMPDIR:-/tmp}/awg-installer-check.XXXXXX")
    local tmp=$tmpdir
    mkdir -p "$tmp/reverse" "$tmp/forward"
    cp "$PACKAGED" "$tmp/reverse/install_amneziawg.sh"
    patch --batch --reverse --fuzz=0 -p1 -d "$tmp/reverse" < "$PATCH_FILE" >/dev/null \
        || die "patch does not reverse-apply to the vendored installer"
    local upstream
    upstream=$(sha256_file "$tmp/reverse/install_amneziawg.sh")
    [[ "$upstream" == "$UPSTREAM_SHA256" ]] || die "reversed installer SHA-256 mismatch: got $upstream, want $UPSTREAM_SHA256"
    cp "$tmp/reverse/install_amneziawg.sh" "$tmp/forward/install_amneziawg.sh"
    patch --batch --forward --fuzz=0 -p1 -d "$tmp/forward" < "$PATCH_FILE" >/dev/null \
        || die "patch does not forward-apply to upstream ${UPSTREAM_VERSION}"
    local patched
    patched=$(sha256_file "$tmp/forward/install_amneziawg.sh")
    [[ "$patched" == "$AVARI_SHA256" ]] || die "patched installer SHA-256 mismatch: got $patched, want $AVARI_SHA256"
    printf 'ok: upstream %s (%s) -> avari (%s)\n' "$UPSTREAM_VERSION" "$UPSTREAM_SHA256" "$AVARI_SHA256"
}

apply_update() {
    local upstream_file=$1
    need_file "$PATCH_FILE"
    need_file "$GO_FILE"
    check_patch_hash
    command -v patch >/dev/null 2>&1 || die "need patch"

    tmpdir=$(mktemp -d "${TMPDIR:-/tmp}/awg-installer-update.XXXXXX")
    local tmp=$tmpdir
    mkdir -p "$tmp/upstream" "$tmp/build"
    if [[ -n "$upstream_file" ]]; then
        need_file "$upstream_file"
        cp "$upstream_file" "$tmp/upstream/install_amneziawg.sh"
    else
        command -v curl >/dev/null 2>&1 || die "need curl or --upstream-file"
        curl -fsSL --retry 3 --proto '=https' --tlsv1.2 "$UPSTREAM_URL" \
            -o "$tmp/upstream/install_amneziawg.sh" \
            || die "failed to fetch $UPSTREAM_URL"
    fi
    local upstream_sha
    upstream_sha=$(sha256_file "$tmp/upstream/install_amneziawg.sh")
    [[ "$upstream_sha" == "$UPSTREAM_SHA256" ]] \
        || die "upstream SHA-256 mismatch: got $upstream_sha, want $UPSTREAM_SHA256 (expected ${UPSTREAM_TAG} / ${UPSTREAM_COMMIT})"

    cp "$tmp/upstream/install_amneziawg.sh" "$tmp/build/install_amneziawg.sh"
    patch --batch --forward --fuzz=0 -p1 -d "$tmp/build" < "$PATCH_FILE" >/dev/null \
        || die "patch failed against upstream ${UPSTREAM_VERSION}"
    local built_sha
    built_sha=$(sha256_file "$tmp/build/install_amneziawg.sh")
    [[ "$built_sha" == "$AVARI_SHA256" ]] \
        || die "patched installer SHA-256 mismatch: got $built_sha, want $AVARI_SHA256"

    install -m 0644 "$tmp/build/install_amneziawg.sh" "$PACKAGED"
    install -m 0644 "$tmp/build/install_amneziawg.sh" "$EMBEDDED"

    if [[ $(go_sha_count "$AVARI_SHA256") != 1 ]]; then
        grep -Ec '^[[:space:]]*amneziaWGInstallerSHA256 = "[0-9a-f]{64}"$' "$GO_FILE" | grep -qx 1 \
            || die "expected exactly one amneziaWGInstallerSHA256 constant in $GO_FILE"
        sed -E "s/^([[:space:]]*amneziaWGInstallerSHA256 = \")[0-9a-f]{64}(\"$)/\1${AVARI_SHA256}\2/" \
            "$GO_FILE" > "$tmp/amneziawg.go"
        grep -Ec "^[[:space:]]*amneziaWGInstallerSHA256 = \"${AVARI_SHA256}\"$" "$tmp/amneziawg.go" | grep -qx 1 \
            || die "failed to update amneziaWGInstallerSHA256 in $GO_FILE"
        install -m 0644 "$tmp/amneziawg.go" "$GO_FILE"
    fi

    check_local
    printf 'updated: %s\n' "$PACKAGED"
    printf 'updated: %s\n' "$EMBEDDED"
    printf 'updated: %s (SHA-256 constant only)\n' "$GO_FILE"
}

mode=check
upstream_file=
while (($#)); do
    case "$1" in
        --check) mode=check ;;
        --apply) mode=apply ;;
        --upstream-file)
            (($# >= 2)) || die "--upstream-file requires a path"
            upstream_file=$2
            shift
            ;;
        -h|--help)
            sed -n '2,13p' "$0"
            exit 0
            ;;
        *) die "unknown argument: $1 (use --check or --apply)" ;;
    esac
    shift
done

case "$mode" in
    check) check_local ;;
    apply) apply_update "$upstream_file" ;;
esac
