#!/usr/bin/env sh
# One-command pure-Go installer for agy-dart (supports both `curl -fsSL .../install.sh | sh` and local repo runs)
set -eu

if ! command -v go >/dev/null 2>&1; then
  echo "Go toolchain not found. Install Go (https://go.dev/dl/) or download a prebuilt agy-dart binary from GitHub Releases:" >&2
  echo "  https://github.com/zou172866/Antigravity-agy-dart/releases" >&2
  exit 1
fi

SCRIPT_DIR=""
case "${0:-}" in
  */*)
    if [ -f "$0" ]; then
      SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
    fi
    ;;
esac

TMP_DIR="$(mktemp -d 2>/dev/null || mktemp -d -t 'agy-dart-install')"
cleanup() {
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT INT TERM

SRC_DIR=""
if [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/go.mod" ]; then
  SRC_DIR="$SCRIPT_DIR"
elif [ -f "./go.mod" ] && [ -d "./cmd/agy-dart" ]; then
  SRC_DIR="$(pwd)"
else
  SRC_DIR="$TMP_DIR/repo"
  if command -v git >/dev/null 2>&1; then
    echo "[agy-dart] Fetching latest release from GitHub..."
    git clone --depth 1 --quiet "https://github.com/zou172866/Antigravity-agy-dart.git" "$SRC_DIR"
  elif command -v curl >/dev/null 2>&1; then
    echo "[agy-dart] Downloading archive from GitHub..."
    mkdir -p "$SRC_DIR"
    curl -fsSL "https://github.com/zou172866/Antigravity-agy-dart/archive/refs/heads/main.tar.gz" | tar -xz --strip-components=1 -C "$SRC_DIR"
  elif command -v wget >/dev/null 2>&1; then
    echo "[agy-dart] Downloading archive from GitHub..."
    mkdir -p "$SRC_DIR"
    wget -qO- "https://github.com/zou172866/Antigravity-agy-dart/archive/refs/heads/main.tar.gz" | tar -xz --strip-components=1 -C "$SRC_DIR"
  else
    echo "Error: git, curl, or wget is required for remote installation." >&2
    exit 1
  fi
fi

BIN_PATH="$TMP_DIR/agy-dart"
echo "[agy-dart] Building pure Go binary..."
(cd "$SRC_DIR" && CGO_ENABLED=0 go build -ldflags="-s -w" -o "$BIN_PATH" ./cmd/agy-dart)

if [ "$#" -eq 0 ]; then
  exec "$BIN_PATH" install
else
  exec "$BIN_PATH" "$@"
fi
