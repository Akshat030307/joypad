#!/bin/sh
# Installs the latest Joypad release on Linux or macOS:
#
#   curl -fsSL https://raw.githubusercontent.com/Akshat030307/joypad/main/scripts/install.sh | sh
#
# JOYPAD_VERSION picks a release (for example v0.1.0), and JOYPAD_BIN the folder
# to install into (default ~/.local/bin). The archive is checked against the release's
# checksums before anything is installed.
set -eu

repo=Akshat030307/joypad
releases=${JOYPAD_RELEASES:-https://github.com/$repo/releases}
bin=${JOYPAD_BIN:-$HOME/.local/bin}

fail() { echo "install: $*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || fail "$1 is required"; }
need curl
need tar

case $(uname -s) in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) fail "this script is for Linux and macOS; on Windows, use the setup .exe from $releases" ;;
esac
case $(uname -m) in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) fail "there is no build for $(uname -m)" ;;
esac

tag=${JOYPAD_VERSION:-}
if [ -z "$tag" ]; then
  # The latest release's address ends in its tag.
  tag=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$releases/latest" | sed 's#.*/##')
  case $tag in v*) ;; *) fail "could not find the latest release at $releases" ;; esac
fi
version=${tag#v}
file=joypad_${version}_${os}_${arch}.tar.gz

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
echo "Downloading Joypad $version for $os/$arch"
curl -fsSL -o "$tmp/$file" "$releases/download/$tag/$file" || fail "could not download $file"
curl -fsSL -o "$tmp/checksums.txt" "$releases/download/$tag/checksums.txt" || fail "could not download the checksums"

want=$(awk -v f="$file" '$2 == f { print $1 }' "$tmp/checksums.txt")
[ -n "$want" ] || fail "$file is not in the release's checksums"
if command -v sha256sum >/dev/null 2>&1; then
  got=$(sha256sum "$tmp/$file" | awk '{ print $1 }')
else
  got=$(shasum -a 256 "$tmp/$file" | awk '{ print $1 }')
fi
[ "$got" = "$want" ] || fail "$file did not match its checksum, so nothing was installed"

tar -xzf "$tmp/$file" -C "$tmp" joypad
mkdir -p "$bin"
mv "$tmp/joypad" "$bin/joypad"
chmod 755 "$bin/joypad"
echo "Installed $bin/joypad"

case ":$PATH:" in
  *":$bin:"*) echo "Run: joypad" ;;
  *) echo "Add $bin to your PATH, then run: joypad" ;;
esac
