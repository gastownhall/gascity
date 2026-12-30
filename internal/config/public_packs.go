package config

const (
	// PublicGastownPackSource is the concrete durable source for the wave-one
	// public gastown pack. Registry selectors resolve to this same concrete
	// source before being written to pack.toml.
	PublicGastownPackSource = "https://github.com/gastownhall/gascity-packs/tree/main/gastown"

	// PublicGastownPackVersion pins fresh init output to the registry release
	// content commit from gastownhall/gascity-packs (main, or a gastown
	// release branch such as release/gastown-0.1.11).
	PublicGastownPackVersion = "sha:66897e7132c9d1160509ee47dd1b935bbd3b9664"

	// PublicGascityPackSource is the concrete durable source for the
	// gascity planning/implementation skills pack.
	PublicGascityPackSource = "https://github.com/gastownhall/gascity-packs/tree/main/gascity"

	// PublicGascityPackVersion pins fresh init output to the registry
	// release content commit from gastownhall/gascity-packs main
	// (gascity 0.1.7).
	PublicGascityPackVersion = "sha:5bf643ca55bd20f080994cc31414ee4596015a0c"

	// PublicGascityRolesPackSource is the concrete durable source for the
	// gascity role-agents subpack (gc-roles): the providerless, rig-scoped
	// agents (run-operator, requirements-planner, design-author, ...) that the
	// gascity formulas route to. It lives in the same repo as
	// PublicGascityPackSource and is pinned to the same release commit
	// (PublicGascityPackVersion), so a fresh gascity city's formulas and the
	// rig roles they coordinate always come from one matching release.
	//
	// It is a bundled subpack of the gascity pack (builtinpacks
	// bundledSubpacks): at PublicGascityPackVersion it resolves offline from
	// the gascity pack's embedded tree, in the same synthetic cache directory,
	// so gc init and gc rig add never clone gascity-packs for it (ga-73eoo).
	PublicGascityRolesPackSource = "https://github.com/gastownhall/gascity-packs/tree/main/gascity/roles"

	// BundledPackImportVersion pins the [imports.core]/[imports.bd] entries
	// gc init writes for the gascity.git packs bundled with the binary.
	// This is the CANONICAL pin: the only commit the binary pre-seeds into
	// the repo cache from its embedded content (in a binary-content-hashed
	// cache slot, so different binaries never fight over one entry). A
	// bundled source pinned at any other commit is an ordinary remote
	// import and is fetched from git for real — so editing a pin always
	// does what it says. The pin names a real gascity.git commit whose
	// bundled pack trees match the content this binary embeds, so a gc that
	// does not know the pin (an older release reading a newer city) fetches
	// the same bytes. scripts/check-embedded-pins (RC Gate) checks that the
	// commit is an ancestor of the release ref with identical core/bd/dolt
	// trees; bump the pin (and append the old value to
	// SupersededBundledPackImportVersions) when cutting a release whose
	// bundled core/bd/dolt content changed.
	BundledPackImportVersion = "sha:567d1e39c4f5382dca477449287c292298d3762c"
)

// SupersededBundledPackImportVersions lists previous canonical pins for the
// gascity.git core/bd/dolt bundled packs, oldest first. Older gc releases
// wrote these as the canonical pin for content they only ever meant as "the
// builtin", so the running binary keeps serving its embedded content for
// them (never a git fetch of the old commit), and the packv2-import-state
// doctor fix rewrites them to the current BundledPackImportVersion.
// Deliberate user pins at other commits are untouched. When bumping
// BundledPackImportVersion, append the old value here.
var SupersededBundledPackImportVersions = []string{
	// Older Pack v2 lockfiles stored the bundled-pack content hash as the
	// canonical pin for gascity.git bundled packs. That value is not a git
	// commit, so current binaries must re-pin it offline instead of trying to
	// fetch it as an exact commit.
	"sha:282d2bf26b1a9396016e90b0128c1cd16b719f4d3af7cd0ea06cf25fbc426d18",
	// The June 2026 marker commit every gc through v1.5.0 wrote. Its tree
	// predates the content those binaries embedded, so it is served from
	// embedded content and never fetched (isSupersededEmbeddedOnlyPin).
	"sha:f895c0ff47d6ee9334ed282a416387eb5b084d24",
	// The pins v1.5.1 shipped from hotfix/1.5.1, whose [release-only]
	// re-pins never reached main: its first pin (274c1cfb70), its pin
	// after #7498 (40404c6cfd), and v1.5.1's own (bae3ebb2b4). Without them
	// a main build reads a city v1.5.1 created as deliberately pinned.
	"sha:3dcfe0969e26aac651c5c65c0a5d73f2d8cc16c5",
	"sha:505dcdcbce087c7b29c6a6eeb4ca37fe646b5e42",
	"sha:2e643dc2eb5ff84d9853ecaa6961a87a8e4043ae",
	// The pin v1.5.2 shipped from hotfix/v1.5.2-bd140 ([release-only] a68586f27, #9934, after #9902).
	"sha:5618ef7125124542c1765d6cfe50dfcd975b126a",
	// main's pin from #7070 until the v1.6.0 release-line re-pin; edge and
	// source builds of main wrote it as canonical.
	"sha:e38ce9cc55d15fa351199c042f0d07aba1a347af",
	// The pin v1.6.0-rc1 shipped from release/v1.6.0 ([release-only] re-pin, #10346).
	"sha:f5ced5344f4df3bc70f28bf25a84bce55191d5a2",
	// The pin v1.6.0-rc2 shipped from release/v1.6.0 ([release-only] re-pin, #10415).
	"sha:a0522d1104c6f59eee1b9b17a5b4628dfeb6b3b5",
	// The pin of release/v1.6.0 after the bd v1.5.0-rc.3 pin (#10437), before the bd v1.5.0 pin.
	"sha:efc491039c42c1044c37de43c152163472682df6",
	// The pin v1.6.0 shipped from release/v1.6.0 ([release-only] re-pin, #10445).
	"sha:f303a89de847d5f186ef31d6604f04bd0ac48af0",
}

// SupersededPublicGastownPackVersions lists previous canonical pins for the
// public gastown pack, oldest first. Older gc releases and docs wrote these
// as "the canonical pin"; the packv2-import-state doctor fix rewrites them
// to the current PublicGastownPackVersion so a pin bump never strands a
// city on a network-only resolution path for content it only ever wanted
// as "the builtin". Deliberate user pins at other commits are untouched.
// When bumping PublicGastownPackVersion, append the old value here
// (scripts/update-bundled-gastown-pack does this).
var SupersededPublicGastownPackVersions = []string{
	"sha:cb6a612882b8402569c495c90ab75bb257a51bdc",
	"sha:66c672b5ed00af143158b4eac960523c56b977ee",
	"sha:33d3a430a67d1782ad364556cb566bdb01d0afe3",
	"sha:4212acb7046c11f6f633df73307006493185233a",
	"sha:817f85e155e2b0b0c375835b076103108f8a4724",
	"sha:d3617d1319a1206ac85f69ba024ec395c49c6f4b",
	"sha:fa91a3b4f1fe5cc9d1ba9ffbdd2d26274680adf9",
	"sha:342bcfb0775ad79d2c67df3b235edf70a0a7e372",
	"sha:2cd3360f36b2ff55f6c306546841963cbca1ed69",
	"sha:92a9e8558b86854264ccc082fe9f27d48db3c749",
}

// SupersededPublicGascityPackVersions is the gascity-pack counterpart of
// SupersededPublicGastownPackVersions.
var SupersededPublicGascityPackVersions = []string{
	"sha:3b3b89f2011e06d84459aa7bea1552382f13930a",
	"sha:99464ed9240b1f6e6b7ab1d351f67016e1a973ff",
	"sha:788b6e8ec224a8951c728ef6da74dab8bc04d474",
	"sha:5fc675b85d4ae0ebca2f17cb027a24b03f2832f8",
	"sha:abf24a2a123da29563f0473e6771e3f4769de0ab",
	"sha:af1640917a24f88126c37a1e3697a619b731cc0f",
	"sha:39f07fed3524c016482b82fa0d4973aa6b4fc05e",
	"sha:7aedf80cfa39905bee4104095bfae8a02c67aaa1",
	"sha:20ac017f5417b82a300f0bfdfa7cddab3773cb07",
	"sha:ef528014c0fd6ec9d2bd6eded4fe800cf61758bc",
}
