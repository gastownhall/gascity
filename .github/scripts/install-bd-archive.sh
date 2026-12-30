#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat >&2 <<'USAGE'
Usage: install-bd-archive.sh VERSION [--cache]

Downloads a bd release tarball, verifies its pinned SHA-256, and installs bd.
Use --cache on self-hosted runners to install under RUNNER_TOOL_CACHE/HOME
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

version_no_v="${version#v}"
platform_tuple="${os}_${arch}"
expected_sha=""
case "${version}:${platform_tuple}" in
  v1.4.0:linux_amd64) expected_sha="aa15ed0645ad56ccccfb152d636c88877a3b8715c5c0c4a517da72dab0b81c5d" ;;
  v1.4.0:linux_arm64) expected_sha="aeeb3adf3bec5d6d85a682d6e45db42f674d0f874e4dd17b8cc75047dd233ad0" ;;
  v1.4.0:darwin_arm64) expected_sha="2bb68c65ba44767c92c8958ad75faab36b0586da00825430c7fb0af252720039" ;;
  v1.4.0:darwin_amd64) expected_sha="bbf73cc13c9c40ab5a298c47ad61166e36855b331689021ff25a10d4b22944d5" ;;
  v1.5.1:linux_amd64) expected_sha="c9558741cf49a18d33d386c2fe1164a996756d2e8d3a4b29f49de14db1ba74db" ;;
  v1.5.1:linux_arm64) expected_sha="47e4b56969ad911cf6a44e5a9603cdf44325f7bcb52b3a891804d268b9ea21cd" ;;
  v1.5.1:darwin_arm64) expected_sha="4d49f7d4db9b5fa5aeddacd18281a8367744f9b7bdd113dea55aef9d4892942a" ;;
  v1.5.1:darwin_amd64) expected_sha="e189da8615fb6ecd3f43661caf1191f26d1cf13e264fbba6645b5dfc43d33bdc" ;;
  v1.5.0:linux_amd64) expected_sha="a228b6b53687bc4cf20b4af9b6519d8dec2e0032ca22715f6f9a1a0bdcccaffb" ;;
  v1.5.0:linux_arm64) expected_sha="15f8bfdda6ecccc54ad9b7eb56752e9d4b476c625a60d2b4317a5b24c2ca63f0" ;;
  v1.5.0:darwin_arm64) expected_sha="f6465569d18794221161a564e2062994a9e349a195a505f511351912375cd85e" ;;
  v1.5.0:darwin_amd64) expected_sha="6d2e13c6ad2d81a2c56995063a6507a6be3e27d673551a98667f2d2bfa0b7982" ;;
  v1.5.0-rc.3:linux_amd64) expected_sha="daba13db060ddcea7af6114063037fd9a85a12b76b2d8bed05ad9312b91049c6" ;;
  v1.5.0-rc.3:linux_arm64) expected_sha="3769e191cbd61a3e4711d47ab475368bb23aede3b4e5913d58a522fe689dff5c" ;;
  v1.5.0-rc.3:darwin_arm64) expected_sha="29cc92a68395547494c4bd01cd1429cd24a3d998a40fe5d768b4ecacfd7b3c44" ;;
  v1.5.0-rc.3:darwin_amd64) expected_sha="9d966b13178c52f1663950d0c5a2b4cbe3156fc4b9d8ff9e88f45a2d88d13dfc" ;;
  v1.5.0-rc.2:linux_amd64) expected_sha="45b964f152f23f1d5bdfdd92fdb8c4d02d4ad4c44b19d5342c462955da831bd3" ;;
  v1.5.0-rc.2:linux_arm64) expected_sha="dec3e5991b2a5506248def5b9e46db3d5ee3c349c15fc6706ce5494554b67189" ;;
  v1.5.0-rc.2:darwin_arm64) expected_sha="55fbaec35dff2df60a5d470b1650263c08b988632ecebea9b498aaeffa1c083c" ;;
  v1.5.0-rc.2:darwin_amd64) expected_sha="c68db60e62e9d765c347474ea289f600cabcdc1c8381b4defc33914ff7ec01a6" ;;
  v1.5.0-rc.1:linux_amd64) expected_sha="d112e7e7fbe6b1663182f0c99bbe9327336520bbbcaac2831d6ddff779b021d6" ;;
  v1.5.0-rc.1:linux_arm64) expected_sha="9466a3b9b0f28c662e44201bc623edc3ca3169bb6c38514a398131dd0f6f0fdc" ;;
  v1.5.0-rc.1:darwin_arm64) expected_sha="4070d8ea6b4b488f80f2040b577f0ce4c904699cf98bbb7eda3d757a11608537" ;;
  v1.5.0-rc.1:darwin_amd64) expected_sha="f0e8bfde6dd14486c5532d3b3afac3783217b3217662fa751962b910dba1b937" ;;
  v1.4.2:linux_amd64) expected_sha="14b7d8edd3c45a1799f45bdfdfcf1a57dd85a83ec05432d9bcc8f4eb434d676b" ;;
  v1.4.2:linux_arm64) expected_sha="984bb87255cba294343b22cc2e783531edf2e08842a1eb4b5568313dd80f3318" ;;
  v1.4.2:darwin_arm64) expected_sha="78456b1e8db1f77033b36237adcb77212c68882d57148eae7d530af0758e7673" ;;
  v1.4.2:darwin_amd64) expected_sha="cfbfdff8a78cba9b95177dc1090d0dc95f9b7dd658d123fc9423c4c83f95baeb" ;;
  v1.3.4:linux_amd64) expected_sha="175c26904bde3ff9168d2282ff6b56f17b17f60c22fa5acb3dacc9fb3465303a" ;;
  v1.3.4:linux_arm64) expected_sha="f4ee6eb3ec79bb2d7eb9d717c73efbcb6fa763cc70f726b4d055b72afdd68ad5" ;;
  v1.3.4:darwin_arm64) expected_sha="b08a9c15bff80c42235f32946f94a6566a7d90944fe8afe45f3fd2f350596cdb" ;;
  v1.3.4:darwin_amd64) expected_sha="05e713a2da8eeaba40b924184735d9a34d2da8669e4d3ac50cc716605ba10640" ;;
  v1.3.3:linux_amd64) expected_sha="10a7aebfd50549c33c43d185e3870bbd82b4f900b2a5e3129369ee6e2b0fb2e5" ;;
  v1.3.3:linux_arm64) expected_sha="7cbaeff861ed5f8b336ae94e4c22342363df8ade113f95f95098940da9bd808c" ;;
  v1.3.3:darwin_arm64) expected_sha="dff94fd00ae921fe3f84d4750847e4126b5844bc868c253c45b391f112ff60aa" ;;
  v1.3.3:darwin_amd64) expected_sha="650808fc8efef9931ded0fd83de49f15d7588611638e1698309d87173af794ca" ;;
  v1.3.2:linux_amd64) expected_sha="c6ea3281f6ff82628351b2d0967c9eb85862c8a0ec0ebc24e63e645c8b02462e" ;;
  v1.3.2:linux_arm64) expected_sha="39b34a1246b7216031a98ae838c785a7dbba29cf9f50f109114ac462a4b85e7c" ;;
  v1.3.2:darwin_arm64) expected_sha="b29b44499d11944bb5cecdd60b49eaf1481f4c3fe031ab45a2df1a36dadb8445" ;;
  v1.3.2:darwin_amd64) expected_sha="255ac728729fdf431c3dd0d23ac03cce6d51998cc88a883ec8bc7be9323b0b05" ;;
  v1.3.1:linux_amd64) expected_sha="3219443a9734b89b93fb16ee8d65844759fa1b3cd3cf139c606b7353cfb0715c" ;;
  v1.3.1:linux_arm64) expected_sha="c3b32c71a6c0cd6358a12c28272b17e6818db991da192f87df52339c222e423a" ;;
  v1.3.1:darwin_arm64) expected_sha="508ba807996e2b9c992c538a6f405f2fc7d2e16cf8b4e5b0d1bf9fe860367007" ;;
  v1.3.1:darwin_amd64) expected_sha="13bddb0b4774503d97d57e94204acc2b7c6b775fecc22fa38bc1b831718e234d" ;;
  v1.3.1-rc.2:linux_amd64) expected_sha="6d0e89f1c943faffe0809f99b1ebd5d66358ca740a337532bf0bcb0cee47e2c6" ;;
  v1.3.1-rc.2:linux_arm64) expected_sha="115db7f44eddaae2ad380eaea9d9fb0faf75aeaf4999505e3f48559faccf18c9" ;;
  v1.3.1-rc.2:darwin_arm64) expected_sha="f61495b643ddb1c099171139e8ea23fb653c01d5be6eefbb1d099c73cd87c7e3" ;;
  v1.3.1-rc.2:darwin_amd64) expected_sha="ac339fa2aa229007de619eafaaf1fa5096188b1bbb4ce07afa71cabb296f7bea" ;;
  v1.3.0:linux_amd64) expected_sha="2f92b904ecf35b607e44dc5c39229173af69c54f1183e8d709f1773540cdcf3b" ;;
  v1.3.0:linux_arm64) expected_sha="4ce9446a68edc13202b76c84a47d66fb3dad2787b6464c9522a108faf9c1c608" ;;
  v1.3.0:darwin_arm64) expected_sha="7cc77367d0b84c50243a1108bc1f73648699211257d414b917540bf868e6bb85" ;;
  v1.3.0:darwin_amd64) expected_sha="dfd8a6918bc2a58a0dbc727f7e4039766e323dfa15e4ccab250d640851e290d5" ;;
  v1.2.2:linux_amd64) expected_sha="8140098a51d3b81d5548d1c5e6db1a2d9930e5d141efe2a4bff7d079c4d321e8" ;;
  v1.2.2:linux_arm64) expected_sha="501f38a1070d4b9b3b6261a86a3c92c4a52366869021560430a4bb0036afd83a" ;;
  v1.2.2:darwin_amd64) expected_sha="e192dcb60f0f48d9463cd3bcf425d41fc0a632080cf9a06153c97ce12368c4bb" ;;
  v1.2.2:darwin_arm64) expected_sha="2aa1245c666419900d2d6993a05049e92c40e0e601d19579cca5b07a7bb8021d" ;;
  v1.3.0-rc.2:linux_amd64) expected_sha="e669c358a74e9d9cf244069797e2752a3bc5dd83332127f2dc15649f7f001080" ;;
  v1.3.0-rc.2:linux_arm64) expected_sha="3d01b7b7683e8d1d480fdf538d355462337c534434a146601e1dcc5d67db6149" ;;
  v1.3.0-rc.2:darwin_amd64) expected_sha="a8d3ff137714089e55a5d62deb9c12459c1537de54ff6e7a507e0d6f0eb91cae" ;;
  v1.3.0-rc.2:darwin_arm64) expected_sha="ac132fbf451b479f75b98e7a02f86455aef5418762c527456ff14cdcdee944b9" ;;
  v1.3.0-rc.1:linux_amd64) expected_sha="f023b6e6295dd16f368658ba5d4bffe991c3685de40e6dce9275fa5869abf6ce" ;;
  v1.3.0-rc.1:linux_arm64) expected_sha="34ca4f1f78a3d27c8d83302ef66c9d6396e009f71b18707a8225538cfdf50d8c" ;;
  v1.3.0-rc.1:darwin_amd64) expected_sha="37ad05ad70d378a83af5044a70ccabb377cf1640b54c4edef6ce5dfe6407d596" ;;
  v1.3.0-rc.1:darwin_arm64) expected_sha="ab1c530b09219cd2a8fcca08bdcb91ffc4a210da5b0a3b4523c6097e50171c2f" ;;
  v1.1.0:linux_amd64) expected_sha="b0f3dd607c3fb989ee08d0a6854fba80d0402971eb108f9af6170bc14d491a34" ;;
  v1.1.0:linux_arm64) expected_sha="e64eb6f5f998c9eae3ef9ec786f5f1c907ab3ed04fe220ebf265ca9952e21b2f" ;;
  v1.1.0:darwin_amd64) expected_sha="5d7d30fdadcf012b7e0c1933a62cdfaef106e2561509b904e50a6733621cf8da" ;;
  v1.1.0:darwin_arm64) expected_sha="c42e24d83b258f7ba9f52a6d2d5f6b055869dfe7807165055988b12e7ea8c564" ;;
  v1.0.5:linux_amd64) expected_sha="24706f65c7131c7b3261388709ae8781c8db53f0795398f67aa40538750aacf3" ;;
  v1.0.5:linux_arm64) expected_sha="ccae5eb4478876ae224687ba98baef46848e603470b241966b63ccd3e01129a4" ;;
  v1.0.5:darwin_amd64) expected_sha="0b0b017a3f2b23a1a9b53056ff160de318ebbca6a991c3db5924f5f48390e490" ;;
  v1.0.5:darwin_arm64) expected_sha="648a2d19d767e8700bee809d4667cb52be3443d877dadb8106be550396982f58" ;;
  v1.0.4:linux_amd64) expected_sha="643e602e27f666c8726abff0f22001e2b5883988fa960204bde20a3129d448a5" ;;
  v1.0.4:linux_arm64) expected_sha="48cdf571cd8b64bae81da829c1309e402bc12e6a4cc6b87606dfc9220b7ece60" ;;
  v1.0.4:darwin_amd64) expected_sha="8a52f7e54fe038d369cc9ea0e65f76853b75f5469c70c9c693d64671623c4ce9" ;;
  v1.0.4:darwin_arm64) expected_sha="0c53479fea070a1cabe8eb31e3824d74c5643b1deca71a5fe832ebd38e9ef877" ;;
  v1.0.3:linux_amd64) expected_sha="1ef5dca818d7e81574df9e9f9fc2a16ab711da09b0fa7b822ae162d9a81c8912" ;;
  v1.0.3:linux_arm64) expected_sha="243a9c75012e794888fcafb957e7624b8fefdfef033d14cd03ebc9831c3bc12f" ;;
  v1.0.3:darwin_amd64) expected_sha="6bd75ac056288a5e8bbb203750e95af5a441d5ad1d20ca5511e60cd6c813e54b" ;;
  v1.0.3:darwin_arm64) expected_sha="fe6e4465751f46d9f3a670c3cf656714a171e44c8bc318fe19054f513b8306ed" ;;
  v1.0.0:linux_amd64) expected_sha="7057db1e92428fcf5c08d5dc6b07ead57e588b262cba78b9a26893d55bd29fdb" ;;
  v1.0.0:linux_arm64) expected_sha="9bb30413041e50dac945a0f8aa64011e4b345ebfd0a3f9b5fccd646c6dca61a7" ;;
  v1.0.0:darwin_amd64) expected_sha="9a3d5bca07c9ce809c205ef9a20f73de6503ab3714655239ce306d862ceeb0d0" ;;
  v1.0.0:darwin_arm64) expected_sha="b8763b428e6b68550eb2b2505483797794b49ae497a2e265ed3c60f0f0a0bcd2" ;;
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

archive="beads_${version_no_v}_${platform_tuple}.tar.gz"
if [[ -z "$expected_sha" ]]; then
  expected_sha="$(github_release_asset_sha "gastownhall/beads" "$version" "$archive")"
  if [[ -z "$expected_sha" ]]; then
    echo "No bd checksum found for ${version}/${platform_tuple}" >&2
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
  bin_dir="${cache_root}/gascity-bd/${version}/${platform_tuple}/bin"
else
  bin_dir="${BD_INSTALL_BIN_DIR:-/usr/local/bin}"
fi

target="${bin_dir}/bd"
if [[ -x "$target" ]]; then
  echo "Reusing cached bd ${version} at ${target}"
else
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  curl -fsSL --retry 5 --retry-delay 2 --retry-all-errors --retry-connrefused -o "${tmp}/${archive}" \
    "https://github.com/gastownhall/beads/releases/download/${version}/${archive}"
  actual_sha="$(sha256_file "${tmp}/${archive}")"
  if [[ "$actual_sha" != "$expected_sha" ]]; then
    echo "bd checksum mismatch for ${version}/${platform_tuple}" >&2
    echo "expected: $expected_sha" >&2
    echo "actual:   $actual_sha" >&2
    exit 1
  fi
  tar -xzf "${tmp}/${archive}" -C "$tmp"
  src="${tmp}/bd"
  if [[ ! -x "$src" ]]; then
    src="${tmp}/beads_${version_no_v}_${platform_tuple}/bd"
  fi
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
