#!/bin/sh
set -eu

REPO="machugram/inform"
BIN_NAME="inform"
VERSION="${INFORM_VERSION:-latest}"

need_cmd() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "error: required command not found: $1" >&2
    exit 1
  fi
}

need_cmd uname
need_cmd curl

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$OS" in
  darwin|linux) ;;
  *)
    echo "error: unsupported OS: $OS (expected darwin or linux)" >&2
    exit 1
    ;;
esac

ARCH="$(uname -m)"
case "$ARCH" in
  arm64|aarch64) ARCH="arm64" ;;
  x86_64|amd64)  ARCH="amd64" ;;
  *)
    echo "error: unsupported architecture: $ARCH (expected arm64 or amd64)" >&2
    exit 1
    ;;
esac

ASSET="${BIN_NAME}-${OS}-${ARCH}"
if [ "$VERSION" = "latest" ]; then
  BASE_URL="https://github.com/${REPO}/releases/latest/download"
else
  BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"
fi

TMPDIR="$(mktemp -d)"
trap 'rm -rf "$TMPDIR"' EXIT

echo "Downloading ${ASSET} from ${BASE_URL}..."
curl -fsSL "${BASE_URL}/${ASSET}" -o "${TMPDIR}/${ASSET}"
curl -fsSL "${BASE_URL}/SHA256SUMS.txt" -o "${TMPDIR}/SHA256SUMS.txt"

EXPECTED="$(awk -v f="$ASSET" '$2 == f || $2 == ("*" f) { print $1 }' "${TMPDIR}/SHA256SUMS.txt")"
if [ -z "$EXPECTED" ]; then
  echo "error: checksum entry for ${ASSET} not found in SHA256SUMS.txt" >&2
  exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
  ACTUAL="$(sha256sum "${TMPDIR}/${ASSET}" | awk '{ print $1 }')"
elif command -v shasum >/dev/null 2>&1; then
  ACTUAL="$(shasum -a 256 "${TMPDIR}/${ASSET}" | awk '{ print $1 }')"
else
  echo "error: neither sha256sum nor shasum found to verify download" >&2
  exit 1
fi

if [ "$ACTUAL" != "$EXPECTED" ]; then
  echo "error: checksum mismatch for ${ASSET}" >&2
  echo "  expected: $EXPECTED" >&2
  echo "  actual:   $ACTUAL" >&2
  exit 1
fi

INSTALL_DIR="${INSTALL_DIR:-/usr/local/bin}"
if [ ! -d "$INSTALL_DIR" ] || [ ! -w "$INSTALL_DIR" ]; then
  INSTALL_DIR="${HOME}/.local/bin"
  mkdir -p "$INSTALL_DIR"
fi

chmod +x "${TMPDIR}/${ASSET}"
mv "${TMPDIR}/${ASSET}" "${INSTALL_DIR}/${BIN_NAME}"

echo "Installed ${BIN_NAME} to ${INSTALL_DIR}/${BIN_NAME} (checksum verified)."
case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *) echo "note: add ${INSTALL_DIR} to your PATH to run '${BIN_NAME}' from anywhere." ;;
esac
echo "Try: ${BIN_NAME} ui   (or: ${BIN_NAME} tui)"
