#!/usr/bin/env bash
# Installs a kubectl release binary from dl.k8s.io into the given directory after checking its published SHA-256.
# Called by make tools.kubectl.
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

base=https://dl.k8s.io/release/v${version}/bin/${os}/${arch}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

curl -fsSL -o "$work/kubectl" "$base/kubectl"
# The published checksum file holds the bare digest.
printf '%s  kubectl\n' "$(curl -fsSL "$base/kubectl.sha256")" >"$work/kubectl.sha256sum"
if command -v sha256sum >/dev/null; then
  (cd "$work" && sha256sum --check --quiet kubectl.sha256sum)
else
  (cd "$work" && shasum -a 256 --check --quiet kubectl.sha256sum)
fi
mkdir -p "$bin_dir"
install -m 0755 "$work/kubectl" "$bin_dir/kubectl"
