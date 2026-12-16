#!/usr/bin/env bash
set -euo pipefail

repo="${GITFILE_REPO:-ProjectUnified/GitFile}"
version="${GITFILE_VERSION:-latest}"

os="$(uname -s)"
arch="$(uname -m)"
case "$os" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "gitfile: unsupported OS: $os" >&2; exit 1 ;;
esac
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "gitfile: unsupported architecture: $arch" >&2; exit 1 ;;
esac

asset="gitfile-$os-$arch"
if [ -n "${GITFILE_RELEASE_BASE:-}" ]; then
  base="$GITFILE_RELEASE_BASE"
elif [ "$version" = latest ]; then
  base="https://github.com/$repo/releases/latest/download"
else
  base="https://github.com/$repo/releases/download/$version"
fi

install_dir="${GITFILE_INSTALL_DIR:-}"
if [ -z "$install_dir" ]; then
  if [ "$(id -u)" -eq 0 ] || [ -w /usr/local/bin ]; then
    install_dir=/usr/local/bin
  else
    install_dir="$HOME/.local/bin"
  fi
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

curl -fsSL "$base/$asset" -o "$tmp/$asset"
curl -fsSL "$base/SHA256SUMS" -o "$tmp/SHA256SUMS"
expected="$(awk -v a="$asset" '$2 == a || $2 == "*" a {print $1; exit}' "$tmp/SHA256SUMS")"
if [ -z "$expected" ]; then
  echo "gitfile: $asset missing from SHA256SUMS" >&2
  exit 1
fi
if command -v sha256sum >/dev/null 2>&1; then
  actual="$(sha256sum "$tmp/$asset" | awk '{print $1}')"
else
  actual="$(shasum -a 256 "$tmp/$asset" | awk '{print $1}')"
fi
if [ "$actual" != "$expected" ]; then
  echo "gitfile: checksum mismatch for $asset" >&2
  exit 1
fi

mkdir -p "$install_dir"
install -m 0755 "$tmp/$asset" "$install_dir/gitfile"
echo "installed $install_dir/gitfile"
case ":$PATH:" in
  *":$install_dir:"*) ;;
  *) echo "note: add $install_dir to PATH" >&2 ;;
esac
