#!/bin/sh
set -e

REPO="kunchenguid/no-mistakes"
INSTALL_DIR="${NO_MISTAKES_INSTALL_DIR:-$HOME/.no-mistakes/bin}"
LINK_DIR="${NO_MISTAKES_LINK_DIR:-}"

if [ -z "$LINK_DIR" ]; then
  case ":$PATH:" in
    *":$HOME/.local/bin:"*) LINK_DIR="$HOME/.local/bin" ;;
    *) LINK_DIR="/usr/local/bin" ;;
  esac
fi

BIN_PATH="$INSTALL_DIR/no-mistakes"
LINK_PATH="$LINK_DIR/no-mistakes"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

case "$OS" in
  darwin|linux) ;;
  *) echo "Unsupported OS: $OS"; exit 1 ;;
esac

case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH"; exit 1 ;;
esac

# GitHub's unauthenticated REST API is capped at 60 req/hr/IP; the HTML
# /releases/latest redirect is not, and lands on /releases/tag/<tag>.
latest_url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/${REPO}/releases/latest")"
VERSION=""
case "$latest_url" in
  */releases/tag/*)
    VERSION="${latest_url##*/releases/tag/}"
    VERSION="${VERSION%%\?*}"
    VERSION="${VERSION%%#*}"
    VERSION="${VERSION%/}"
    ;;
esac
if [ -z "$VERSION" ]; then
  echo "Could not determine latest release"
  exit 1
fi

FILENAME="no-mistakes-${VERSION}-${OS}-${ARCH}.tar.gz"
URL="https://github.com/${REPO}/releases/download/${VERSION}/${FILENAME}"
CHECKSUMS_URL="https://github.com/${REPO}/releases/download/${VERSION}/checksums.txt"

is_sha256() {
  case "$1" in
    *[!0-9a-f]*) return 1 ;;
  esac
  [ "${#1}" -eq 64 ]
}

verify_checksum() {
  archive_path="$1"
  checksums_path="$2"
  target_name="$3"
  cr="$(printf '\r')"

  expected_sha=""
  while IFS="$(printf ' \t')" read -r hash name extra || [ -n "$hash" ]; do
    hash="${hash%"$cr"}"
    name="${name%"$cr"}"
    extra="${extra%"$cr"}"
    [ -n "$hash" ] && [ -n "$name" ] && [ -z "$extra" ] || continue
    name="${name#\*}"
    if [ "$name" = "$target_name" ]; then
      expected_sha="$(printf '%s' "$hash" | tr '[:upper:]' '[:lower:]')"
    fi
  done < "$checksums_path"

  if ! is_sha256 "$expected_sha"; then
    echo "Error: no valid SHA-256 checksum for ${target_name} in checksums.txt; verify the release at https://github.com/${REPO}/releases/tag/${VERSION} before installing." >&2
    exit 1
  fi

  if command -v sha256sum >/dev/null 2>&1; then
    sha_out="$(sha256sum < "$archive_path")" || sha_out=""
  elif command -v shasum >/dev/null 2>&1; then
    sha_out="$(shasum -a 256 < "$archive_path")" || sha_out=""
  else
    echo "Error: no SHA-256 tool found (need sha256sum or shasum); install coreutils or perl shasum and re-run this installer." >&2
    exit 1
  fi

  actual_sha=""
  if [ -n "$sha_out" ]; then
    IFS="$(printf ' \t')" read -r actual_sha _ <<EOF
$sha_out
EOF
    actual_sha="$(printf '%s' "$actual_sha" | tr -d '\r' | tr '[:upper:]' '[:lower:]')"
  fi

  if ! is_sha256 "$actual_sha"; then
    echo "Error: failed to compute SHA-256 checksum for ${target_name}; check your SHA-256 tool and re-run this installer." >&2
    exit 1
  fi

  if [ "$actual_sha" != "$expected_sha" ]; then
    echo "Error: SHA-256 checksum mismatch for ${target_name} (expected ${expected_sha}, got ${actual_sha}); re-run the installer or verify the release at https://github.com/${REPO}/releases/tag/${VERSION}" >&2
    exit 1
  fi
}

TMPDIR="$(mktemp -d)"
trap 'rm -rf "$TMPDIR"' EXIT

ARCHIVE_PATH="${TMPDIR}/${FILENAME}"
CHECKSUMS_PATH="${TMPDIR}/checksums.txt"

echo "Downloading no-mistakes ${VERSION} for ${OS}/${ARCH}..."
curl -fsSL "$URL" -o "$ARCHIVE_PATH"
if ! curl -fsSL "$CHECKSUMS_URL" -o "$CHECKSUMS_PATH"; then
  echo "Error: could not download checksums.txt for ${VERSION}; retry later or verify the release manually at https://github.com/${REPO}/releases/tag/${VERSION}" >&2
  exit 1
fi

verify_checksum "$ARCHIVE_PATH" "$CHECKSUMS_PATH" "$FILENAME"
tar xzf "$ARCHIVE_PATH" -C "$TMPDIR"

if ! mkdir -p "$INSTALL_DIR"; then
  echo "Could not create install directory: $INSTALL_DIR"
  exit 1
fi

mv "${TMPDIR}/no-mistakes" "$BIN_PATH"
chmod 755 "$BIN_PATH" 2>/dev/null || true

resolve_path() {
  (cd "$1" 2>/dev/null && pwd -P)
}

REAL_INSTALL_DIR="$(resolve_path "$INSTALL_DIR")"
REAL_LINK_DIR="$(resolve_path "$LINK_DIR" 2>/dev/null || echo "")"

if [ -n "$REAL_INSTALL_DIR" ] && [ "$REAL_INSTALL_DIR" = "$REAL_LINK_DIR" ]; then
  echo "Install dir and link dir resolve to the same path; skipping symlink."
else
  if [ -w "$LINK_DIR" ] || (mkdir -p "$LINK_DIR" 2>/dev/null && [ -w "$LINK_DIR" ]); then
    rm -f "$LINK_PATH"
    ln -s "$BIN_PATH" "$LINK_PATH"
  else
    echo "Linking ${LINK_PATH} to ${BIN_PATH} (requires sudo)..."
    sudo mkdir -p "$LINK_DIR"
    sudo rm -f "$LINK_PATH"
    sudo ln -s "$BIN_PATH" "$LINK_PATH"
  fi
fi

echo "no-mistakes ${VERSION} installed to ${BIN_PATH}"
echo "Command path: ${LINK_PATH} -> ${BIN_PATH}"

"$BIN_PATH" daemon restart >/dev/null

case ":$PATH:" in
  *":$LINK_DIR:"*) ;;
  *) echo "Add ${LINK_DIR} to your PATH and restart your terminal." ;;
esac
