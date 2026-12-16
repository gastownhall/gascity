---
title: Installation
description: Install Gas City from Homebrew, a release tarball, or source.
---

<Warning>
Already have a city? Follow [Upgrading an existing city](/getting-started/upgrading)
before changing your tools. Homebrew can upgrade Beads and Dolt alongside
Gas City. Back up every store before running the upgrade.
</Warning>

## Homebrew (recommended)

For a first install on macOS or Linux, [Homebrew](https://brew.sh) installs
Gas City, Beads, Dolt, tmux, jq and flock together. If Oh My Zsh uses `gc`
for `git commit`, run `unalias gc` first or [remove the alias permanently](/getting-started/troubleshooting#oh-my-zsh-git-plugin-hides-gc).

```bash
brew install gascity
gc version
bd version
dolt version
```

With Git, Python 3 and a signed-in coding CLI (Claude Code, Codex or Gemini),
you're ready to [run a three-agent team](/getting-started/quickstart).

## Which method should I use?

- Use [Homebrew](#homebrew-recommended) for the current release.
- [Download a release](#direct-download) to pin a version or install in a container.
- [Build from source](#build-from-source) to contribute or try unreleased changes.

## Prerequisites

For the [Quickstart](/getting-started/quickstart), install and sign in to
one coding CLI. Choose [Claude Code](https://code.claude.com/docs/en/quickstart)
(`claude`), [Codex](https://developers.openai.com/codex/cli/) (`codex`) or
[Gemini CLI](https://geminicli.com/docs/get-started/installation/) (`gemini`).
Run its command in your terminal to check that you can start a session.
Agents also need `python3` on your `PATH` to claim tasks.

For a new city, use Beads (`bd`) 1.4.x and a stable Dolt release (2.6.0 or newer).
For an existing city, match the tools to your Gas City build.

| Gas City | Supported Beads | Minimum Dolt |
|---|---|---|
| [1.5.2](https://github.com/gastownhall/gascity/releases/tag/v1.5.2) | 1.3.x | 2.1.0 |
| 1.5.2 | 1.4.x | 2.6.0 |
| Current `main` (source) | 1.4.x | 2.6.0 |

These versions apply to the default Dolt-backed provider. For manual installs,
check the following tools too.

| Tool | Required | Min version | macOS | Linux | Notes |
|------|----------|-------------|-------|-------|-------|
| tmux | Yes | — | `brew install tmux` | `apt install tmux` | Session management |
| jq | Yes | — | `brew install jq` | `apt install jq` | JSON processing |
| git | Yes | — | `brew install git` | `apt install git` | Version control |
| pgrep | Yes | — | Included | `apt install procps` | Process lookup |
| lsof | Yes | — | Included | `apt install lsof` | Open files |
| dolt | Yes | See table | `brew install dolt` | [releases](https://github.com/dolthub/dolt/releases) | Work storage |
| bd | Yes | See table | `brew install beads` | [releases](https://github.com/gastownhall/beads/releases) | Beads CLI |
| flock | Yes | — | `brew install flock` | (built-in via util-linux) | File locking |
| gh | Optional | — | `brew install gh` | [cli.github.com](https://cli.github.com/) | GitHub gate checks |
| Go 1.26+ | Source only | 1.26 | `brew install go` | [golang.org](https://go.dev/dl/) | Compiler |
| make | Source only | — | (built-in) | `apt install make` (or `build-essential`) | Drives `make install` |

For split storage, put the actual `bd` binary on `PATH`. Gas City verifies
its commands and flags. A wrapper or version-manager shim can prevent that
check. See [Single-store cities](/getting-started/troubleshooting#gc-init-created-a-single-store-city).

## Direct download

Release tarballs are published for every tagged version. Supported platforms:

| OS | Architecture | Archive name |
|----|-------------|--------------|
| macOS (darwin) | Apple Silicon (arm64) | `gascity_VERSION_darwin_arm64.tar.gz` |
| macOS (darwin) | Intel (amd64) | `gascity_VERSION_darwin_amd64.tar.gz` |
| Linux | x86_64 (amd64) | `gascity_VERSION_linux_amd64.tar.gz` |
| Linux | ARM (arm64) | `gascity_VERSION_linux_arm64.tar.gz` |

### Download and install

Run these commands in an empty directory. This example pins the
[1.5.2 release](https://github.com/gastownhall/gascity/releases/tag/v1.5.2).

```bash
VERSION=1.5.2

# Detect platform
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m)
case "$ARCH" in
  x86_64)         ARCH=amd64 ;;
  aarch64|arm64)  ARCH=arm64 ;;
esac

ARCHIVE="gascity_${VERSION}_${OS}_${ARCH}.tar.gz"
curl -fsSLO "https://github.com/gastownhall/gascity/releases/download/v${VERSION}/${ARCHIVE}"
```

### Verify release artifacts

Homebrew verifies release checksums from the formula automatically. For direct
downloads, verify the archive before installing it:

```bash
CHECKSUMS="gascity_${VERSION}_checksums.txt"

curl -fsSLO "https://github.com/gastownhall/gascity/releases/download/v${VERSION}/${CHECKSUMS}"
grep "  ${ARCHIVE}$" "${CHECKSUMS}" > "${ARCHIVE}.sha256"

if command -v sha256sum >/dev/null 2>&1; then
  sha256sum -c "${ARCHIVE}.sha256"
else
  shasum -a 256 -c "${ARCHIVE}.sha256"
fi
```

Release archives are also published with GitHub artifact attestations. If you
have the GitHub CLI installed, verify the downloaded archive against the
`gastownhall/gascity` repository:

```bash
gh attestation verify "${ARCHIVE}" --repo gastownhall/gascity
```

Once the checksum passes, extract and install the binary in a directory
on your `PATH`.

```bash
tar -xzf "${ARCHIVE}" gc &&
  sudo install -m 755 gc /usr/local/bin/gc &&
  gc version
```

Each release also includes an SPDX SBOM asset:

```bash
curl -fsSLO "https://github.com/gastownhall/gascity/releases/download/v${VERSION}/gascity-v${VERSION}.spdx.json"
```

### Upgrading a direct-download install

To upgrade Gas City alone, repeat the download and verification steps.
Check `gc version` to confirm which binary your shell found. Consult the
[upgrade guide](/getting-started/upgrading) before changing Beads or Dolt.

## Build from source

Building `main` requires `make`, Go 1.27.5+ and ICU development headers
(`brew install icu4c` on macOS or `apt install libicu-dev` on Linux).

```bash
git clone https://github.com/gastownhall/gascity.git
cd gascity
make install        # builds and installs to $(GOPATH)/bin/gc
gc version
```

To build without installing globally:

```bash
make build          # outputs bin/gc in the repo root
./bin/gc version
```

On macOS, `make build` signs the binary with a stable local codesigning
identity when one is available, which helps macOS remember local permission
grants across rebuilds. Without a stable identity, the build leaves Go's
linker-produced signature unchanged. Set `GC_SIGN_IDENTITY=<certificate name>`
to choose a specific certificate, `GC_SIGN_IDENTIFIER=<identifier>` to use a
separate local TCC identity, or `GC_ADHOC_SIGN=1` to opt into ad-hoc signing
for a local experiment. Successful local signing also removes stale
`com.apple.provenance` metadata when present.

### Contributor setup

After building, install the dev toolchain and pre-commit hooks:

```bash
make setup
make check          # runs fmt, lint, vet, and unit tests
```

See [CONTRIBUTING.md](https://github.com/gastownhall/gascity/blob/main/CONTRIBUTING.md)
for the full contributor workflow.

## Verify your installation

Run `gc version`, `bd version` and `dolt version`. Compare the results
with the [version table](#prerequisites), then
[run your first team](/getting-started/quickstart).

## Upgrading via Homebrew

Even `brew upgrade gascity` can update Beads and Dolt. Follow the
[upgrade guide](/getting-started/upgrading) to back up your stores and
decide whether to pin Beads or migrate.

## Uninstalling via Homebrew

One supervisor serves all your cities. Stop each city first. Uninstall the
supervisor only when you're done with all of them.

```bash
gc stop ~/my-city
gc supervisor uninstall
brew uninstall gascity
```
