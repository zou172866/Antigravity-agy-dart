#!/usr/bin/env sh
set -eu

fail() {
  echo "[agy-dart] $*" >&2
  exit 1
}

download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --proto '=https' --proto-redir '=https' -o "$2" "$RELEASE/$1"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$2" "$RELEASE/$1"
  else
    fail "Install curl or wget to download agy-dart."
  fi
}

# Only an installer file next to the Go sources opts into a local build.
SCRIPT_DIR=""
case "$0" in
  */*|install.sh)
    if [ -f "$0" ]; then
      SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
    fi
    ;;
esac

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/agy-dart-bootstrap.XXXXXXXXXX")"
trap 'rm -rf "$TMP_DIR"' EXIT
trap 'exit 1' HUP INT TERM
BIN_PATH="$TMP_DIR/agy-dart"
SHIM_BIN_PATH="$TMP_DIR/agy-dart-shim"
if [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/go.mod" ] && [ -f "$SCRIPT_DIR/cmd/agy-dart/main.go" ]; then
  command -v go >/dev/null 2>&1 || fail "Install Go to build from a local checkout."
  echo "[agy-dart] Building pure Go binaries (agy-dart + zero-crypto agy-dart-shim)..." >&2
  (cd "$SCRIPT_DIR" && CGO_ENABLED=0 go build -ldflags="-s -w" -o "$BIN_PATH" ./cmd/agy-dart && CGO_ENABLED=0 go build -ldflags="-s -w" -o "$SHIM_BIN_PATH" ./cmd/agy-dart-shim)
else
  RELEASE="https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.14"
  case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) fail "This installer supports Linux and macOS." ;;
  esac
  case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) fail "This installer requires amd64 or arm64." ;;
  esac
  asset="agy-dart-$os-$arch"
  download SHA256SUMS.txt "$TMP_DIR/checksums"
  expected="$(awk -v name="$asset" '{sub(/\r$/, "")} NF == 2 && $2 == name {print tolower($1)}' "$TMP_DIR/checksums")"
  [ "${#expected}" -eq 64 ] || fail "Missing or invalid SHA-256 for $asset."
  download "$asset" "$BIN_PATH"
  if command -v sha256sum >/dev/null 2>&1; then
    digest="$(sha256sum < "$BIN_PATH")"
  elif command -v shasum >/dev/null 2>&1; then
    digest="$(shasum -a 256 < "$BIN_PATH")"
  else
    fail "Install sha256sum or shasum to verify agy-dart."
  fi
  [ "${digest%% *}" = "$expected" ] || fail "SHA-256 mismatch for $asset."
  chmod 700 "$BIN_PATH"
fi

if [ "$#" -eq 0 ]; then
  set -- install
fi
"$BIN_PATH" "$@"
