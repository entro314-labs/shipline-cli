#!/bin/sh
# Installs the Shipline CLI for this computer (macOS, or Linux on arm64 or amd64) from its public
# releases. It needs curl and tar, and no account anywhere.
#
#   curl -fsSL https://raw.githubusercontent.com/entro314-labs/shipline-cli/main/install.sh | sh
#   sh install.sh /some/dir                 installs into that folder, not ~/.local/bin
#   SHIPLINE_VERSION=v0.4.0 sh install.sh   installs that release, not the newest
set -eu

repo=entro314-labs/shipline-cli
dir=${1:-$HOME/.local/bin}

os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m)
case $arch in
  x86_64 | amd64) arch=x86_64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) echo "The Shipline CLI is built for arm64 and amd64, not for $arch." >&2; exit 1 ;;
esac
case $os in
  # One build for macOS runs on both kinds of Mac.
  darwin) os=macOS; arch=all ;;
  linux) ;;
  *) echo "The Shipline CLI is built for macOS and Linux, not for $os." >&2; exit 1 ;;
esac
for tool in curl tar; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "This script needs $tool, which was not found." >&2
    exit 1
  fi
done

# The newest release: GitHub answers /releases/latest by sending the browser on to its tag.
tag=${SHIPLINE_VERSION:-$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest" | sed 's|.*/tag/||')}
case $tag in
  v[0-9]*) ;;
  *) echo "No release of the Shipline CLI was found at github.com/$repo." >&2; exit 1 ;;
esac

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
name=shipline_${tag#v}_${os}_$arch.tar.gz
from=https://github.com/$repo/releases/download/$tag
if ! curl -fsSL -o "$tmp/$name" "$from/$name" || ! curl -fsSL -o "$tmp/checksums.txt" "$from/checksums.txt"; then
  echo "Could not download $name of release $tag from github.com/$repo. Nothing was installed." >&2
  exit 1
fi

# The file must be the one the release was built with.
if ! grep " $name\$" "$tmp/checksums.txt" >"$tmp/expected"; then
  echo "The release $tag lists no checksum for $name." >&2
  exit 1
fi
if command -v sha256sum >/dev/null 2>&1; then
  sum="sha256sum -c expected"
else
  sum="shasum -a 256 -c expected"
fi
if ! (cd "$tmp" && $sum >/dev/null 2>&1); then
  echo "The download does not match the checksum of release $tag. Nothing was installed." >&2
  exit 1
fi

tar -xzf "$tmp/$name" -C "$tmp" shipline
mkdir -p "$dir"
install -m 755 "$tmp/shipline" "$dir/shipline"
echo "Installed Shipline CLI $("$dir/shipline" version) to $dir/shipline."
case ":$PATH:" in
  *":$dir:"*) ;;
  *) echo "$dir is not on your PATH: add it, or run the command by its full path." ;;
esac
echo "Next: shipline login, then shipline roots add <the folder your projects are in>, then shipline sync."
