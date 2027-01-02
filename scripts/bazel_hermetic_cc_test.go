package scripts_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"
)

// rules_go builds the Go stdlib and every cgo package with the registered C
// toolchain, and every Go compile depends on the stdlib, so the C toolchain
// is an input of nearly every action key. A host-detected toolchain
// (local_config_cc) puts the host's gcc path, its lld availability and
// gcc-version-specific generated files into those keys, so developer, fork
// and CI runs never share results. MODULE.bazel therefore registers LLVM and
// a sysroot fetched by sha256 (byte-identical on every Linux x86_64 host),
// and .bazelrc turns host detection off so nothing falls back to the host
// compiler silently.

const (
	hermeticCCModuleFile   = "MODULE.bazel"
	hermeticCCDetectOff    = "--repo_env=BAZEL_DO_NOT_DETECT_CPP_TOOLCHAIN=1"
	hermeticCCToolchains   = `register_toolchains("@llvm_toolchain//:all")`
	hermeticCCSysrootLabel = "@cc_sysroot_noble_amd64//:sysroot"
	hermeticCCLLVMLabel    = "@llvm_dist_linux_x86_64//:BUILD.bazel"
	// Every other host's sha256-pinned stock LLVM release.
	hermeticCCHostLLVMLabel = "@llvm_dist_host//:BUILD.bazel"
	// Only Apple Silicon needs the SDK 27 TAPI fix; Linux keeps its slice.
	hermeticCCLLVMVersions = `LLVM_VERSIONS = {
    "": LLVM_VERSION,
    "darwin-aarch64": "23.1.3",
}`
	hermeticCCDarwinArchive = "LLVM-23.1.3-macOS-ARM64.tar.xz"
	hermeticCCDarwinSHA256  = "3dcfd88aec10be204a24037bcb0dc0ad777882e9dbe8ac60e2639060d8a794b1"
)

var (
	sha256HexRE = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// snapshot.ubuntu.com serves each timestamp's archive state forever, so
	// the package pins stay resolvable at the snapshot they were taken from.
	ubuntuSnapshotRE = regexp.MustCompile(`^https://snapshot\.ubuntu\.com/ubuntu/\d{8}T\d{6}Z/\{path\}$`)
	// archive.ubuntu.com drops superseded versions: a fallback, never first.
	ubuntuMovingMirrorRE = regexp.MustCompile(`^https?://([a-z0-9-]+\.)*archive\.ubuntu\.com/`)
	// deb_sysroot's URL templates: {path} (pool path), {file} (its basename)
	// and {sha256} (the pin) are the only placeholders.
	debURLPlaceholderRE = regexp.MustCompile(`\{[^}]*\}`)
)

// moduleCall returns the argument text of the single top-level call
// `<fn>(\n...\n)` in MODULE.bazel whose arguments contain marker.
func moduleCall(module, fn, marker string) (string, error) {
	var found []string
	for _, m := range regexp.MustCompile(`(?ms)^`+regexp.QuoteMeta(fn)+`\(\n(.*?)^\)`).FindAllStringSubmatch(module, -1) {
		if strings.Contains(m[1], marker) {
			found = append(found, m[1])
		}
	}
	if len(found) != 1 {
		return "", errors.New(hermeticCCModuleFile + ": want exactly one " + fn + "(...) naming " + marker)
	}
	return found[0], nil
}

// quotedPairs returns the "key": "value" entries of a Starlark dict body.
func quotedPairs(s string) map[string]string {
	out := map[string]string{}
	for _, m := range regexp.MustCompile(`"([^"]+)":\s*"([^"]*)"`).FindAllStringSubmatch(s, -1) {
		out[m[1]] = m[2]
	}
	return out
}

func checkHermeticCCModule(module string) []error {
	var errs []error
	for _, want := range []string{
		`bazel_dep(name = "toolchains_llvm", `,
		hermeticCCToolchains,
		`LLVM_VERSION = "22.1.8"`,
		hermeticCCLLVMVersions,
	} {
		if !strings.Contains(module, want) {
			errs = append(errs, errors.New(hermeticCCModuleFile+" must contain "+want))
		}
	}
	for _, m := range regexp.MustCompile(`(?s)register_toolchains\((.*?)\)`).FindAllStringSubmatch(module, -1) {
		if strings.Contains(m[1], "local_config_cc") || strings.Contains(m[1], "@bazel_tools//tools/cpp") {
			errs = append(errs, errors.New(hermeticCCModuleFile+" registers a host-detected C/C++ toolchain: "+m[0]))
		}
	}

	if sysroot, err := moduleCall(module, "llvm.sysroot", hermeticCCSysrootLabel); err != nil {
		errs = append(errs, err)
	} else if !strings.Contains(sysroot, `targets = ["linux-x86_64"]`) {
		errs = append(errs, errors.New("llvm.sysroot must apply to linux-x86_64"))
	}
	if _, err := moduleCall(module, "llvm.toolchain_root", hermeticCCLLVMLabel); err != nil {
		errs = append(errs, err)
	}
	// toolchains_llvm creates no stock distribution once any toolchain_root
	// is set, and fails every build on a host no root covers ("LLVM toolchain
	// root missing"), so the other hosts (macOS, Linux arm64) need a root
	// without targets.
	if root, err := moduleCall(module, "llvm.toolchain_root", hermeticCCHostLLVMLabel); err != nil {
		errs = append(errs, err)
	} else if strings.Contains(root, "targets") {
		errs = append(errs, errors.New("llvm.toolchain_root naming "+hermeticCCHostLLVMLabel+" must be the fallback (no targets)"))
	}
	if dist, err := moduleCall(module, "llvm_host_dist", `name = "llvm_dist_host"`); err != nil {
		errs = append(errs, err)
	} else {
		// A scalar llvm_version takes precedence over the bare rule's map.
		if !strings.Contains(dist, "llvm_versions = LLVM_VERSIONS,") || regexp.MustCompile(`(?m)^\s*llvm_version\s*=`).MatchString(dist) {
			errs = append(errs, errors.New("llvm_host_dist must use only llvm_versions = LLVM_VERSIONS"))
		}
		pins := regexp.MustCompile(`(?s)extra_llvm_distributions = \{(.*?)\}`).FindStringSubmatch(dist)
		if pins == nil || len(quotedPairs(pins[1])) != 1 || quotedPairs(pins[1])[hermeticCCDarwinArchive] != hermeticCCDarwinSHA256 {
			errs = append(errs, errors.New("llvm_host_dist must pin the Darwin ARM64 LLVM 23.1.3 xz archive by sha256"))
		}
	}
	if config, err := moduleCall(module, "llvm.toolchain", `name = "llvm_toolchain"`); err != nil {
		errs = append(errs, err)
	} else if !strings.Contains(config, "llvm_versions = LLVM_VERSIONS,") || regexp.MustCompile(`(?m)^\s*llvm_version\s*=`).MatchString(config) {
		errs = append(errs, errors.New("llvm.toolchain must use the same LLVM_VERSIONS map as llvm_host_dist, without a scalar llvm_version"))
	}

	if dist, err := moduleCall(module, "llvm_dist", `name = "llvm_dist_linux_x86_64"`); err != nil {
		errs = append(errs, err)
	} else {
		if m := regexp.MustCompile(`(?m)^\s*sha256 = "([^"]*)"`).FindStringSubmatch(dist); m == nil || !sha256HexRE.MatchString(m[1]) {
			errs = append(errs, errors.New("llvm_dist must pin its archive by sha256"))
		}
		errs = append(errs, checkLLVMRuntimeDebs(module, dist)...)
	}

	if _, err := moduleCall(module, "deb_sysroot", `name = "cc_sysroot_noble_amd64"`); err != nil {
		errs = append(errs, err)
	}
	for _, m := range regexp.MustCompile(`(?ms)^deb_sysroot\(\n(.*?)^\)`).FindAllStringSubmatch(module, -1) {
		name := "deb_sysroot"
		if n := regexp.MustCompile(`name = "([^"]+)"`).FindStringSubmatch(m[1]); n != nil {
			name += " " + n[1]
		}
		errs = append(errs, checkDebPins(module, m[1], name, "urls", "packages")...)
	}
	return errs
}

// checkLLVMRuntimeDebs: the shared libraries llvm_dist bundles into the
// distribution's lib/ (runtime_libs) come from .debs pinned exactly as a
// deb_sysroot's packages are; neither attribute is set without the other.
func checkLLVMRuntimeDebs(module, dist string) []error {
	hasDebs := regexp.MustCompile(`(?m)^\s*runtime_debs = `).MatchString(dist)
	libs := regexp.MustCompile(`(?m)^\s*runtime_libs = \[([^\]]*)\]`).FindStringSubmatch(dist)
	hasLibs := libs != nil && strings.TrimSpace(libs[1]) != ""
	switch {
	case !hasDebs && !hasLibs:
		return nil
	case !hasDebs:
		return []error{errors.New("llvm_dist runtime_libs needs the runtime_debs that provide them")}
	case !hasLibs:
		return []error{errors.New("llvm_dist runtime_debs bundles nothing without runtime_libs")}
	}
	return checkDebPins(module, dist, "llvm_dist runtime_debs", "runtime_deb_urls", "runtime_debs")
}

// checkDebPins: every package in the call's packagesAttr dict is an amd64
// pool .deb pinned by sha256, and the urlsAttr templates give each package
// more than one host, keep the snapshot the pins were taken from, and never
// start with a moving mirror.
func checkDebPins(module, call, name, urlsAttr, packagesAttr string) []error {
	var errs []error
	urls, err := debURLTemplates(module, call, urlsAttr)
	if err != nil {
		errs = append(errs, errors.New(name+": "+err.Error()))
	} else {
		hosts := map[string]bool{}
		snapshot := false
		for _, u := range urls {
			holes := debURLPlaceholderRE.FindAllString(u, -1)
			if len(holes) != 1 || (holes[0] != "{path}" && holes[0] != "{file}" && holes[0] != "{sha256}") {
				errs = append(errs, errors.New(name+": url "+u+" must name the package by exactly one of {path}, {file} or {sha256}"))
			}
			snapshot = snapshot || ubuntuSnapshotRE.MatchString(u)
			host, _, _ := strings.Cut(strings.TrimPrefix(u, "https://"), "/")
			hosts[host] = true
		}
		if !snapshot {
			errs = append(errs, errors.New(name+": urls must include an immutable https://snapshot.ubuntu.com/ubuntu/<timestamp>/{path}"))
		}
		if len(hosts) < 2 {
			errs = append(errs, errors.New(name+": urls must span at least two hosts, so one outage cannot fail a cold fetch"))
		}
		if len(urls) > 0 && ubuntuMovingMirrorRE.MatchString(urls[0]) {
			errs = append(errs, errors.New(name+": the first url must not be a moving mirror (archive.ubuntu.com drops superseded packages)"))
		}
	}
	body := regexp.MustCompile(`(?ms)^\s*` + packagesAttr + ` = \{(.*?)\}`).FindStringSubmatch(call)
	if body == nil {
		return append(errs, errors.New(name+" has no "+packagesAttr))
	}
	pkgs := quotedPairs(body[1])
	if len(pkgs) == 0 {
		errs = append(errs, errors.New(name+" has no "+packagesAttr))
	}
	for path, sum := range pkgs {
		if !strings.HasPrefix(path, "pool/") || !strings.HasSuffix(path, "_amd64.deb") || !sha256HexRE.MatchString(sum) {
			errs = append(errs, errors.New(name+" package "+path+" must be an amd64 pool .deb pinned by sha256"))
		}
	}
	return errs
}

// debURLTemplates returns the url templates a call's attr names: an inline
// list, or a top-level MODULE.bazel list constant.
func debURLTemplates(module, call, attr string) ([]string, error) {
	m := regexp.MustCompile(`(?ms)^\s*` + attr + ` = (\[.*?\]|[A-Z][A-Z0-9_]*),`).FindStringSubmatch(call)
	if m == nil {
		return nil, errors.New("no " + attr)
	}
	list := m[1]
	if !strings.HasPrefix(list, "[") {
		def := regexp.MustCompile(`(?ms)^` + list + ` = (\[.*?^\])`).FindStringSubmatch(module)
		if def == nil {
			return nil, errors.New(attr + " names " + list + ", which MODULE.bazel does not define as a list")
		}
		list = def[1]
	}
	var urls []string
	for _, q := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(list, -1) {
		urls = append(urls, q[1])
	}
	if len(urls) == 0 {
		return nil, errors.New("no " + attr)
	}
	return urls, nil
}

// checkHermeticCCBazelRC: host detection is off unconditionally (every
// command, every config) and nothing hands actions a host compiler.
func checkHermeticCCBazelRC(rc string) []error {
	var errs []error
	off := false
	for _, line := range strings.Split(rc, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		command, config, _ := strings.Cut(fields[0], ":")
		for _, flag := range fields[1:] {
			if strings.HasPrefix(flag, "#") {
				break
			}
			name, value, _ := strings.Cut(flag, "=")
			envName, _, _ := strings.Cut(value, "=")
			switch {
			case flag == hermeticCCDetectOff && command == "common" && config == "":
				off = true
			case envName == "BAZEL_DO_NOT_DETECT_CPP_TOOLCHAIN" && flag != hermeticCCDetectOff:
				errs = append(errs, errors.New(".bazelrc: "+line+" re-enables host C/C++ toolchain detection"))
			case (name == "--repo_env" || name == "--action_env" || name == "--host_action_env") &&
				(envName == "CC" || envName == "CXX" || envName == "BAZEL_USE_CPP_ONLY_TOOLCHAIN"):
				errs = append(errs, errors.New(".bazelrc: "+line+" points C/C++ builds at a host compiler"))
			case (name == "--extra_toolchains" || name == "--crosstool_top" || name == "--host_crosstool_top") &&
				(strings.Contains(value, "local_config_cc") || strings.Contains(value, "@bazel_tools//tools/cpp")):
				errs = append(errs, errors.New(".bazelrc: "+line+" selects the host-detected C/C++ toolchain"))
			}
		}
	}
	if !off {
		errs = append(errs, errors.New(".bazelrc must set `common "+hermeticCCDetectOff+"` unconditionally"))
	}
	return errs
}

func TestBazelHermeticCCToolchain(t *testing.T) {
	root := repoRoot(t)
	for _, err := range checkHermeticCCModule(readFile(t, root, hermeticCCModuleFile)) {
		t.Error(err)
	}
	for _, err := range checkHermeticCCBazelRC(readFile(t, root, ".bazelrc")) {
		t.Error(err)
	}
}

func TestBazelHermeticCCToolchainGuards(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	module := `bazel_dep(name = "rules_go", version = "0.63.0")
bazel_dep(name = "toolchains_llvm", version = "1.11.0")

NOBLE_DEB_URLS = [
    "https://github.com/gastownhall/gascity/releases/download/toolchain-noble-debs-20261001/{sha256}.deb",
    "https://snapshot.ubuntu.com/ubuntu/20261001T000000Z/{path}",
    "https://launchpad.net/ubuntu/+archive/primary/+files/{file}",
    "https://archive.ubuntu.com/ubuntu/{path}",
]

deb_sysroot(
    name = "cc_sysroot_noble_amd64",
    urls = NOBLE_DEB_URLS,
    packages = {
        "pool/main/g/glibc/libc6-dev_2.39-0ubuntu8.9_amd64.deb": "` + sum + `",
    },
)

llvm_dist(
    name = "llvm_dist_linux_x86_64",
    runtime_debs = {
        "pool/main/libx/libxml2/libxml2_2.9.14+dfsg-1.3ubuntu3.9_amd64.deb": "` + sum + `",
    },
    runtime_deb_urls = NOBLE_DEB_URLS,
    runtime_libs = ["libxml2.so.2"],
    sha256 = "` + sum + `",
)

LLVM_VERSION = "22.1.8"
` + hermeticCCLLVMVersions + `

llvm_host_dist(
    name = "llvm_dist_host",
    extra_llvm_distributions = {
        "` + hermeticCCDarwinArchive + `": "` + hermeticCCDarwinSHA256 + `",
    },
    llvm_versions = LLVM_VERSIONS,
)

llvm.toolchain(
    name = "llvm_toolchain",
    llvm_versions = LLVM_VERSIONS,
)

llvm.toolchain_root(
    name = "llvm_toolchain",
    label = "` + hermeticCCLLVMLabel + `",
    targets = ["linux-x86_64"],
)
llvm.toolchain_root(
    name = "llvm_toolchain",
    label = "` + hermeticCCHostLLVMLabel + `",
)
llvm.sysroot(
    name = "llvm_toolchain",
    label = "` + hermeticCCSysrootLabel + `",
    targets = ["linux-x86_64"],
)

` + hermeticCCToolchains + "\n"
	if errs := checkHermeticCCModule(module); len(errs) != 0 {
		t.Fatalf("good MODULE.bazel fixture: %v", errs)
	}
	for name, bad := range map[string]string{
		"no toolchains_llvm":       strings.Replace(module, `bazel_dep(name = "toolchains_llvm", version = "1.11.0")`, "", 1),
		"no registration":          strings.Replace(module, hermeticCCToolchains, "", 1),
		"second registration":      module + `register_toolchains("@local_config_cc//:all")` + "\n",
		"no sysroot":               strings.Replace(module, "llvm.sysroot(", "llvm.other(", 1),
		"host LLVM":                strings.Replace(module, "llvm.toolchain_root(", "llvm.other(", 1),
		"no other-host root":       strings.Replace(module, "label = \""+hermeticCCHostLLVMLabel+"\",", "", 1),
		"other-host root scoped":   strings.Replace(module, "label = \""+hermeticCCHostLLVMLabel+"\",", "label = \""+hermeticCCHostLLVMLabel+"\",\n    targets = [\"darwin-aarch64\"],", 1),
		"no other-host dist":       strings.Replace(module, "llvm_host_dist(", "other(", 1),
		"other-host scalar":        strings.Replace(module, "llvm_host_dist(\n", "llvm_host_dist(\n    llvm_version = LLVM_VERSION,\n", 1),
		"other-host dist versions": strings.Replace(module, "llvm_versions = LLVM_VERSIONS,", "", 1),
		"config version mismatch":  strings.Replace(module, "llvm.toolchain(\n", "llvm.toolchain(\n    llvm_version = LLVM_VERSION,\n", 1),
		"config missing map":       strings.Replace(module, "llvm.toolchain(\n    name = \"llvm_toolchain\",\n    llvm_versions = LLVM_VERSIONS,", "llvm.toolchain(\n    name = \"llvm_toolchain\",", 1),
		"Linux version changed":    strings.Replace(module, `LLVM_VERSION = "22.1.8"`, `LLVM_VERSION = "23.1.3"`, 1),
		"fallback version changed": strings.Replace(module, `"": LLVM_VERSION`, `"": "23.1.3"`, 1),
		"missing Darwin override":  strings.Replace(module, `"darwin-aarch64": "23.1.3",`, "", 1),
		"override affects Linux":   strings.Replace(module, `"darwin-aarch64": "23.1.3"`, `"linux-x86_64": "23.1.3"`, 1),
		"wrong Darwin archive":     strings.Replace(module, hermeticCCDarwinArchive, "LLVM-23.1.2-macOS-ARM64.tar.xz", 1),
		"unpinned Darwin archive":  strings.Replace(module, hermeticCCDarwinSHA256, "", 1),
		"unpinned LLVM":            strings.Replace(module, `    sha256 = "`+sum+`",`+"\n)", "\n)", 1),
		"moving mirror first":      strings.Replace(module, `"https://github.com/gastownhall/gascity/releases/download/toolchain-noble-debs-20261001/{sha256}.deb",`, `"https://archive.ubuntu.com/ubuntu/{path}",`, 1),
		"no snapshot":              strings.Replace(module, `"https://snapshot.ubuntu.com/ubuntu/20261001T000000Z/{path}",`, "", 1),
		"moving snapshot":          strings.Replace(module, "/ubuntu/20261001T000000Z/{path}", "/ubuntu/{path}", 1),
		"single host":              strings.NewReplacer(`"https://github.com/gastownhall/gascity/releases/download/toolchain-noble-debs-20261001/{sha256}.deb",`, "", `"https://launchpad.net/ubuntu/+archive/primary/+files/{file}",`, "", `"https://archive.ubuntu.com/ubuntu/{path}",`, "").Replace(module),
		"package-blind url":        strings.Replace(module, "/+files/{file}", "/+files/libc6.deb", 1),
		"unknown placeholder":      strings.Replace(module, "/+files/{file}", "/+files/{name}", 1),
		"undefined url list":       strings.Replace(module, "urls = NOBLE_DEB_URLS,", "urls = OTHER_URLS,", 1),
		"no urls":                  strings.Replace(module, "urls = NOBLE_DEB_URLS,", "", 1),
		"unpinned package":         strings.Replace(module, `_amd64.deb": "`+sum+`"`, `_amd64.deb": ""`, 1),
		"sysroot other targets":    strings.Replace(module, "label = \""+hermeticCCSysrootLabel+"\",\n    targets = [\"linux-x86_64\"]", "label = \""+hermeticCCSysrootLabel+"\",\n    targets = []", 1),
		"unpinned runtime deb":     strings.Replace(module, `libxml2_2.9.14+dfsg-1.3ubuntu3.9_amd64.deb": "`+sum+`"`, `libxml2_2.9.14+dfsg-1.3ubuntu3.9_amd64.deb": ""`, 1),
		"runtime deb not in pool":  strings.Replace(module, `"pool/main/libx/libxml2/`, `"libxml2/`, 1),
		"runtime debs no urls":     strings.Replace(module, "    runtime_deb_urls = NOBLE_DEB_URLS,\n", "", 1),
		"runtime debs no snapshot": strings.Replace(module, "runtime_deb_urls = NOBLE_DEB_URLS,", `runtime_deb_urls = ["https://archive.ubuntu.com/ubuntu/{path}"],`, 1),
		"runtime debs no libs":     strings.Replace(module, "    runtime_libs = [\"libxml2.so.2\"],\n", "", 1),
		"runtime libs no debs":     strings.Replace(module, "    runtime_debs = {\n        \"pool/main/libx/libxml2/libxml2_2.9.14+dfsg-1.3ubuntu3.9_amd64.deb\": \""+sum+"\",\n    },\n", "", 1),
	} {
		if len(checkHermeticCCModule(bad)) == 0 {
			t.Errorf("%s: expected an error for MODULE.bazel fixture:\n%s", name, bad)
		}
	}

	rc := "common --enable_bzlmod\ncommon " + hermeticCCDetectOff + "\ntest --test_output=errors\n"
	if errs := checkHermeticCCBazelRC(rc); len(errs) != 0 {
		t.Fatalf("good .bazelrc fixture: %v", errs)
	}
	for name, bad := range map[string]string{
		"detection on":          strings.Replace(rc, "common "+hermeticCCDetectOff+"\n", "", 1),
		"only for build":        strings.Replace(rc, "common "+hermeticCCDetectOff, "build "+hermeticCCDetectOff, 1),
		"only in a config":      strings.Replace(rc, "common "+hermeticCCDetectOff, "common:ci "+hermeticCCDetectOff, 1),
		"commented out":         strings.Replace(rc, "common "+hermeticCCDetectOff, "# common "+hermeticCCDetectOff, 1),
		"re-enabled":            rc + "build:remote-exec --repo_env=BAZEL_DO_NOT_DETECT_CPP_TOOLCHAIN=0\n",
		"host CC":               rc + "build --repo_env=CC=/usr/bin/gcc\n",
		"host CC action env":    rc + "build --action_env=CC\n",
		"local_config_cc":       rc + "build --extra_toolchains=@local_config_cc//:all\n",
		"bazel_tools crosstool": rc + "build --crosstool_top=@bazel_tools//tools/cpp:toolchain\n",
	} {
		if len(checkHermeticCCBazelRC(bad)) == 0 {
			t.Errorf("%s: expected an error for .bazelrc fixture:\n%s", name, bad)
		}
	}
}
