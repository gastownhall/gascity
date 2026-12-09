#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat >&2 <<'USAGE'
Usage: install-dolt-archive.sh VERSION [--cache]

Downloads a Dolt release tarball, verifies its pinned SHA-256, and installs
dolt. Use --cache on self-hosted runners to install under RUNNER_TOOL_CACHE/HOME
and add that bin directory to GITHUB_PATH.
USAGE
}

version="${1:-}"
if [[ -z "$version" ]]; then
  usage
  exit 2
fi
shift || true

use_cache=false
while (($#)); do
  case "$1" in
    --cache) use_cache=true ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Unknown argument: $1" >&2
      usage
      exit 2
      ;;
  esac
  shift
done

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *)
    echo "Unsupported OS: $(uname -s)" >&2
    exit 1
    ;;
esac

case "$(uname -m)" in
  arm64|aarch64) arch=arm64 ;;
  x86_64|amd64) arch=amd64 ;;
  *)
    echo "Unsupported architecture: $(uname -m)" >&2
    exit 1
    ;;
esac

platform_tuple="${os}-${arch}"
expected_sha=""
case "${version}:${platform_tuple}" in
  # bd 1.4 requires Dolt >= 2.6.0 outside embedded mode (bd bridge gate).
  2.6.0:linux-amd64) expected_sha="a8d4c2e2e94b85fd3592cb80748044f846ccfd03d25a536ed1f754baf7da6401" ;;
  2.6.0:linux-arm64) expected_sha="6ca5cba6af38e6b52acd66fa23471e392f054f6bd15c0004498c491b9ba6ecde" ;;
  2.6.0:darwin-amd64) expected_sha="f20ed1ec96d06d627f601176e80cf630140a063ede0ebf125c28cf0ed4e789a2" ;;
  2.6.0:darwin-arm64) expected_sha="018d14904b5a644b3fa88ca2c6b5b940756cace592c69b05a8587a94587e17dd" ;;
  2.2.0:linux-amd64) expected_sha="1f7ad8c2622995789420a3fb0f2d16b4aa7430000a825dd91d5938f36480cbf6" ;;
  2.2.0:linux-arm64) expected_sha="a49a566d7c1ee9fdff553644855737f9d87047557c1ce1951aa7e7053277f4af" ;;
  2.2.0:darwin-amd64) expected_sha="d40b57933e2a2c025a5a3c269eb87594b1aa71ead16c9902213d521529a19b02" ;;
  2.2.0:darwin-arm64) expected_sha="c6737dc2c5806e2eeef4839ad76c28167c861f878af3071df1242a6589d81267" ;;
  2.1.7:linux-amd64) expected_sha="15983e811341ed94e5d47fbfc41d2f57d8c7aa65eee511d25a3c3fd5477e28e7" ;;
  2.1.7:linux-arm64) expected_sha="3edb3e5d05889f654dca548a8b6eb367551d4418ee0be5a79d94ea1c0f40ae8d" ;;
  2.1.7:darwin-amd64) expected_sha="67a551f6280ca0006844e1876d550dd4c750c5457d2c661dd7853b23cc5451a9" ;;
  2.1.7:darwin-arm64) expected_sha="9828815248e8f13b8d68f29cf984a81fb2abfa9c89153333e349fbb198139df0" ;;
  2.1.4:linux-amd64) expected_sha="f3bd2329fc469d9d557af377dc36280da2c4ed13315cc2e4a82fe2b5ae682929" ;;
  2.1.4:linux-arm64) expected_sha="a712ac5f7351323b5f29dcafaad581dc241cbf8a93a798fdfd82540c3c529020" ;;
  2.1.4:darwin-amd64) expected_sha="ff71962fa6d153ad17afb05399b3ca5159eb8f8272f3c31600be0e9b986d16c9" ;;
  2.1.4:darwin-arm64) expected_sha="edeec11ec5bb6a9de09127b082e72e6109371684f1fdad45290cc6e39ca5b103" ;;
  2.1.0:linux-amd64) expected_sha="0cebb4ac85e7d67b306037735e855cc24939c4a27ae04d712989b325de321826" ;;
  2.1.0:linux-arm64) expected_sha="a7685fc9c8f91c58093bf9fba1e70bcb7cf68337429db1aa27b9b58e93bc22c9" ;;
  2.1.0:darwin-amd64) expected_sha="3c2a10a48c55a412e0c3e1424fffeac995e9c0d7124ad4d2406d0252b63c8f3f" ;;
  2.1.0:darwin-arm64) expected_sha="aef502bb5ee277da60e1bc387e7c0989cbc57ac46c8f36645e8225c408408921" ;;
  2.0.3:linux-amd64) expected_sha="82445e0ef6f2366c78f959ffa225d9b47c78dd4dac9e19d4cd83c814b7dd5135" ;;
  2.0.3:linux-arm64) expected_sha="321ac97f0a44af32eff8004cadef841bc683f683101de96dea2deda6ad86f950" ;;
  2.0.3:darwin-amd64) expected_sha="592e37385313cabe3e96208e4b8edc3e7c05c18c22ee325415c65981320de584" ;;
  2.0.3:darwin-arm64) expected_sha="0bd13f4e0e06cf3cd7022bd27b926c3b2ea69ae6a1946ab9410c98cdbbc72021" ;;
  1.86.6:linux-amd64) expected_sha="1f78bdc39edf4d4e731a53131b17d455fa0d1e2e872c0f5f8daaa44d07753a8b" ;;
  1.86.6:linux-arm64) expected_sha="1caa0aedc562ca63cfc24ee4b91287e5be7446aaeddc294f199f7515e5cfdc1f" ;;
  1.86.6:darwin-amd64) expected_sha="7ac44944c068c0bbb31ef91b032826f2e1aa0d5f5e4847e6c69bd31ea6d88dc5" ;;
  1.86.6:darwin-arm64) expected_sha="d27bb39ec5b86e425d06844e7f7e5495758adc41719a4fba99b842b89c8d68fc" ;;
  1.86.1:linux-amd64) expected_sha="37b4bd73b4c44fd1779115b35ab3e046a332ed99e563cf562882eb4fdb8bde86" ;;
  1.86.1:linux-arm64) expected_sha="5dc46c9db3cb2e8a3b5154ef972e502671520efdcdcdce0df644b67bab27d958" ;;
  1.86.1:darwin-amd64) expected_sha="563c9bae968e9d3dfa935eff36b06e91c16eed8b11d6a9c0d08e2b4629cdc458" ;;
  1.86.1:darwin-arm64) expected_sha="2e92b6aed60b2b02c4defc97fb48ca8b1c79d6994c645f690944c4c39a00d3a5" ;;
  1.85.0:linux-amd64) expected_sha="58e1462ddfbd59b2ccd707a12f70aa7597f1590745b546502049a03cb52e1aa2" ;;
  1.85.0:linux-arm64) expected_sha="f668c8e0d0276f684741ee66cd0dd18f2be8bf628a92982e8c7f20d1aef7b390" ;;
  1.85.0:darwin-amd64) expected_sha="7514c125cfb40f8a377e697a88535e21aa2e354f4bb62b7cabd6994604cb4af2" ;;
  1.85.0:darwin-arm64) expected_sha="67c5848ca13290722e8f49ec32cfa01140c4c64a3f55da3a5454aecbb59fc90d" ;;
esac

github_release_asset_sha() {
  local owner_repo="$1"
  local tag="$2"
  local asset="$3"
  if ! command -v jq >/dev/null 2>&1; then
    echo "jq is required to resolve GitHub release asset checksums" >&2
    exit 1
  fi
  local auth_header=()
  if [[ -n "${GITHUB_TOKEN:-}" ]]; then
    auth_header=(-H "Authorization: Bearer ${GITHUB_TOKEN}")
  fi
  curl -fsSL --retry 5 --retry-delay 2 --retry-all-errors --retry-connrefused "${auth_header[@]}" \
    -H "Accept: application/vnd.github+json" \
    "https://api.github.com/repos/${owner_repo}/releases/tags/${tag}" \
    | jq -r --arg asset "$asset" '.assets[] | select(.name == $asset) | .digest // empty' \
    | sed 's/^sha256://'
}

archive="dolt-${platform_tuple}.tar.gz"
if [[ -z "$expected_sha" ]]; then
  expected_sha="$(github_release_asset_sha "dolthub/dolt" "v${version}" "$archive")"
  if [[ -z "$expected_sha" ]]; then
    echo "No Dolt checksum found for ${version}/${platform_tuple}" >&2
    exit 1
  fi
fi

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d ' ' -f 1
  else
    shasum -a 256 "$1" | cut -d ' ' -f 1
  fi
}

install_binary() {
  local src="$1"
  local dst="$2"
  mkdir -p "$(dirname "$dst")"
  install -m 0755 "$src" "$dst"
}

install_binary_with_sudo_fallback() {
  local src="$1"
  local dst="$2"
  local dst_dir
  dst_dir="$(dirname "$dst")"
  mkdir -p "$dst_dir"
  if [[ -w "$dst_dir" ]]; then
    install_binary "$src" "$dst"
  elif command -v sudo >/dev/null 2>&1; then
    sudo install -m 0755 "$src" "$dst"
  else
    echo "Cannot write $dst and sudo is unavailable" >&2
    exit 1
  fi
}

if $use_cache; then
  cache_root="${RUNNER_TOOL_CACHE:-$HOME/.local}"
  bin_dir="${cache_root}/gascity-dolt/${version}/${platform_tuple}/bin"
else
  bin_dir="${DOLT_INSTALL_BIN_DIR:-/usr/local/bin}"
fi

target="${bin_dir}/dolt"
if [[ -x "$target" ]]; then
  echo "Reusing cached Dolt ${version} at ${target}"
else
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  curl -fsSL --retry 5 --retry-delay 2 --retry-all-errors --retry-connrefused -o "${tmp}/${archive}" \
    "https://github.com/dolthub/dolt/releases/download/v${version}/${archive}"
  actual_sha="$(sha256_file "${tmp}/${archive}")"
  if [[ "$actual_sha" != "$expected_sha" ]]; then
    echo "Dolt checksum mismatch for ${version}/${platform_tuple}" >&2
    echo "expected: $expected_sha" >&2
    echo "actual:   $actual_sha" >&2
    exit 1
  fi
  tar -xzf "${tmp}/${archive}" -C "$tmp"
  src="${tmp}/dolt-${platform_tuple}/bin/dolt"
  if $use_cache; then
    install_binary "$src" "$target"
  else
    install_binary_with_sudo_fallback "$src" "$target"
  fi
fi

if $use_cache && [[ -n "${GITHUB_PATH:-}" ]]; then
  echo "$bin_dir" >> "$GITHUB_PATH"
fi

"$target" version
