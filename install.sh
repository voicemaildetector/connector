#!/bin/sh
# Installs the Voicemail Detector connector for Asterisk:
#   curl -fsSL https://voicemaildetector.com/install.sh | sudo sh
# then run: sudo voicemaildetector setup
set -eu

repo=voicemaildetector/connector
version=${VOICEMAILDETECTOR_VERSION:-latest}
prefix=${PREFIX:-/usr/local/bin}

fail() { echo "voicemaildetector install: $*" >&2; exit 1; }

[ "$(uname -s)" = Linux ] || fail "the connector runs on Linux"
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) fail "unsupported architecture $(uname -m); amd64 and arm64 are built" ;;
esac
[ "$(id -u)" = 0 ] || fail "run it as root, for example: curl -fsSL https://voicemaildetector.com/install.sh | sudo sh"

if command -v curl >/dev/null 2>&1; then
  get() { curl -fsSL "$1" -o "$2"; }
elif command -v wget >/dev/null 2>&1; then
  get() { wget -q "$1" -O "$2"; }
else
  fail "needs curl or wget"
fi

if [ "$version" = latest ]; then
  base="https://github.com/$repo/releases/latest/download"
else
  base="https://github.com/$repo/releases/download/v${version#v}"
fi
file="voicemaildetector_linux_$arch.tar.gz"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "Downloading $file"
get "$base/$file" "$tmp/$file"
get "$base/checksums.txt" "$tmp/checksums.txt"
(cd "$tmp" && grep " $file\$" checksums.txt | sha256sum -c - >/dev/null) || fail "checksum mismatch for $file"
tar -xzf "$tmp/$file" -C "$tmp" voicemaildetector
install -m 0755 "$tmp/voicemaildetector" "$prefix/voicemaildetector"

echo "Installed $("$prefix/voicemaildetector" version) at $prefix/voicemaildetector"
echo "Next: sudo voicemaildetector setup"
