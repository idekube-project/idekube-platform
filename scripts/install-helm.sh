#!/usr/bin/env bash
# Installs a Helm release binary from get.helm.sh into the given directory after checking its published SHA-256.
# Called by make tools.helm.
set -euo pipefail

[[ $# -eq 2 ]] || { echo "usage: $0 <version without v> <bin-dir>" >&2; exit 2; }
version=$1
bin_dir=$2

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

archive=helm-v${version}-${os}-${arch}.tar.gz
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

curl -fsSL -o "$work/$archive" "https://get.helm.sh/$archive"
curl -fsSL -o "$work/$archive.sha256sum" "https://get.helm.sh/$archive.sha256sum"
if command -v sha256sum >/dev/null; then
  (cd "$work" && sha256sum --check --quiet "$archive.sha256sum")
else
  (cd "$work" && shasum -a 256 --check --quiet "$archive.sha256sum")
fi
tar -xzf "$work/$archive" -C "$work" "${os}-${arch}/helm"
mkdir -p "$bin_dir"
install -m 0755 "$work/${os}-${arch}/helm" "$bin_dir/helm"
