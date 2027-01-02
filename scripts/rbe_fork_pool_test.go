package scripts_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"gopkg.in/yaml.v3"
)

// rbe-west's fork pool (infra nativelink-cas/west README "rbe-fork"): Blacksmith
// workers for the fork scheduler, instance oss-fork, which executes untrusted
// fork and Dependabot PR actions. rbe-fork-pool.yml runs the pinned
// gastownhall/rbe-worker's blacksmith-worker.sh with WORKER_TIER=fork:
// isolation always on, every action in its own network namespace with
// loopback only (NETNS=1), no action cache, and the fork CA's worker
// certificate (CN=rbe-fork-worker), which reaches only the fork scheduler and
// the CAS. These tests pin the workflow's half of that (what the script does
// with WORKER_TIER=fork is rbe-worker's to test), and the id-based allowlist
// the fork mint reads for the rw tier.

const (
	rbeForkPoolWorkflow = ".github/workflows/rbe-fork-pool.yml"
	rbeForkAllowlist    = ".github/rbe-fork-allowlist.txt"
	// setup-bazel's, a byte copy of beads' (TestSetupBazelIsBeadsByteCopy).
	rbeForkCredential     = ".github/actions/setup-bazel/fork-credential.sh"
	blacksmithAllowlist   = ".github/blacksmith-allowlist.txt"
	rbeForkPoolMaxMinutes = 120
)

type rbeForkPoolWorkflowFile struct {
	On          map[string]any    `yaml:"on"`
	Permissions map[string]string `yaml:"permissions"`
	Jobs        map[string]struct {
		If             string `yaml:"if"`
		RunsOn         string `yaml:"runs-on"`
		TimeoutMinutes int    `yaml:"timeout-minutes"`
		Steps          []struct {
			Uses string            `yaml:"uses"`
			With map[string]any    `yaml:"with"`
			Env  map[string]string `yaml:"env"`
			Run  string            `yaml:"run"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

func TestRBEForkPoolWorkflow(t *testing.T) {
	text := readFile(t, repoRoot(t), rbeForkPoolWorkflow)
	var wf rbeForkPoolWorkflowFile
	if err := yaml.Unmarshal([]byte(text), &wf); err != nil {
		t.Fatalf("parse %s: %v", rbeForkPoolWorkflow, err)
	}

	// Started only by rbe-west's fork pool scaler (or an operator): a dispatch
	// with the scaler's inputs, never a PR, push or schedule. The third input,
	// role, only names the run (TestRBEPoolWorkflowsNameTheirRole).
	if len(wf.On) != 1 || wf.On["workflow_dispatch"] == nil {
		t.Errorf("on: %v, want workflow_dispatch only", rbeSortedKeys(wf.On))
	}
	dispatch, _ := wf.On["workflow_dispatch"].(map[string]any)
	inputs, _ := dispatch["inputs"].(map[string]any)
	for name, def := range map[string]string{"idle_minutes": "10", "max_minutes": strconv.Itoa(rbeForkPoolMaxMinutes)} {
		in, _ := inputs[name].(map[string]any)
		if in == nil || in["default"] != def || in["type"] != "string" {
			t.Errorf("workflow_dispatch input %s = %v, want a string defaulting to %q", name, in, def)
		}
	}
	// And rbe_worker_sha, the canary commit (by hand, never the scaler:
	// TestRBEPoolCanaryInput), empty by default.
	// And hot_precheck_digest, the hot tier's pre-check (by hand:
	// TestRBEHotPrecheckInput), empty by default.
	c, _ := inputs["rbe_worker_sha"].(map[string]any)
	h, _ := inputs["hot_precheck_digest"].(map[string]any)
	if len(inputs) != 5 || inputs["role"] == nil || c == nil || c["default"] != "" || c["type"] != "string" ||
		h == nil || h["default"] != "" || h["type"] != "string" {
		t.Errorf("workflow_dispatch inputs %v, want idle_minutes, max_minutes and role (what the scaler sends), rbe_worker_sha and hot_precheck_digest (empty)", rbeSortedKeys(inputs))
	}
	if len(wf.Permissions) != 1 || wf.Permissions["contents"] != "read" {
		t.Errorf("permissions %v, want contents: read only", wf.Permissions)
	}

	// The worker-env drift jobs beside it, and its measure step, are
	// TestRBEPoolWorkflowsReportDriftWhileServing's.
	job, ok := wf.Jobs["worker"]
	if !ok || len(wf.Jobs) != 4 || wf.Jobs["hot-precheck"].RunsOn == "" {
		t.Fatalf("%s: jobs %v, want worker, await-drift, report-drift and hot-precheck", rbeForkPoolWorkflow, rbeSortedKeys(wf.Jobs))
	}
	// Blacksmith donates this compute for our OSS repos' workflows; the
	// default branch only, as rbe-worker-pool.yml.
	// (No worker on a hot tier pre-check run.)
	if want := "github.ref == format('refs/heads/{0}', github.event.repository.default_branch) && inputs.hot_precheck_digest == ''"; job.If != want {
		t.Errorf("worker if: %q, want %q", job.If, want)
	}
	if job.RunsOn != "blacksmith-32vcpu-ubuntu-2404" {
		t.Errorf("worker runs-on %q, want blacksmith-32vcpu-ubuntu-2404 (the OSS pool's image)", job.RunsOn)
	}
	// max_minutes, then up to 5 minutes of drain (blacksmith-worker.sh), then
	// setup: the job outlives its worker; a compromised VM lives no longer.
	if job.TimeoutMinutes < rbeForkPoolMaxMinutes+10 || job.TimeoutMinutes > rbeForkPoolMaxMinutes+30 {
		t.Errorf("worker timeout-minutes %d, want %d-%d", job.TimeoutMinutes, rbeForkPoolMaxMinutes+10, rbeForkPoolMaxMinutes+30)
	}

	var checkout, worker bool
	for _, step := range job.Steps {
		if strings.HasPrefix(step.Uses, "actions/checkout@") {
			checkout = true
			if v, _ := step.With["persist-credentials"].(bool); v || step.With["persist-credentials"] == nil {
				t.Errorf("checkout must set persist-credentials: false, got %v", step.With["persist-credentials"])
			}
		}
		// The step runs "$RBE_WORKER_DIR/blacksmith-worker.sh", the pinned
		// rbe-worker the fetch step checked out.
		run := strings.TrimSpace(step.Run)
		if run != `"$RBE_WORKER_DIR/blacksmith-worker.sh"` || step.Env["WORKER_MODE"] == "measure" {
			continue
		}
		worker = true
		// Exactly these: isolation is not the repository variable (no
		// rollback to 0, no canary), the fork CA's worker certificate and the
		// fork endpoint, nothing more (no sticky disk shared across fork
		// workers: the only warm start is the read-only warm set).
		want := map[string]string{
			"RBE_WORKER_TLS_CERT":  "${{ secrets.RBE_FORK_WORKER_TLS_CERT }}",
			"RBE_WORKER_TLS_KEY":   "${{ secrets.RBE_FORK_WORKER_TLS_KEY }}",
			"RBE_WEST_HOST":        "rbe-fork.ops.gascity.com",
			"RBE_WEST_PORT":        "8444",
			"WORKER_TIER":          "fork",
			"WORKER_MODE":          "pool",
			"POOL_IDLE_MINUTES":    "${{ inputs.idle_minutes }}",
			"POOL_MAX_MINUTES":     "${{ steps.canary.outputs.max_minutes || inputs.max_minutes }}", // capped for a canary
			"WORKER_NAME":          "gha-fork-${{ github.event.repository.name }}-${{ github.run_id }}-${{ github.run_attempt }}",
			"RBE_ACTION_ISOLATION": "1",
			// The fetch step's outputs.
			"RBE_WORKER_DIR":      "${{ steps.rbe-worker.outputs.dir }}",
			"RBE_WORKER_REVISION": "${{ steps.rbe-worker.outputs.sha }}",
			// zstd fetches only (blacksmith-worker.sh keeps uploads identity),
			// off unless the repository variable says 1: merging changes
			// nothing, and rollback is the variable.
			"RBE_WIRE_ZSTD": "${{ vars.RBE_FORK_WIRE_ZSTD || '0' }}",
			// The dedicated zread host; the worker refuses zstd without it.
			"RBE_WIRE_ZSTD_READ_URL": "${{ vars.RBE_FORK_WIRE_ZSTD_READ_URL || '' }}",
			// The read-only warm set (no writable cache shared with any tier):
			// off unless the repository variable names it; one run in N.
			"RBE_WARM_URL":   "${{ vars.RBE_FORK_WARM_URL || '' }}",
			"RBE_WARM_EVERY": "${{ vars.RBE_FORK_WARM_EVERY || '1' }}",
			// The read-only R2 hot tier (needs zstd): off unless the repository
			// variable names it; the same run-id parity as the warm set.
			"RBE_HOT_URL":   "${{ vars.RBE_FORK_HOT_URL || '' }}",
			"RBE_HOT_EVERY": "${{ vars.RBE_FORK_HOT_EVERY || '1' }}",
			// The local CAS cap: empty is the script's 150 GB default.
			"CAS_MAX_BYTES": "${{ vars.RBE_FORK_CAS_MAX_BYTES || '' }}",
			// The setup downloads' mirror (rbe-fetch; every file checked
			// against the pin's sha256): off unless the variable names it.
			"RBE_DIST_MIRROR": "${{ vars.RBE_FORK_DIST_MIRROR || '' }}",
		}
		for k, v := range want {
			if step.Env[k] != v {
				t.Errorf("worker step %s = %q, want %q", k, step.Env[k], v)
			}
		}
		for k, v := range step.Env {
			if _, ok := want[k]; !ok {
				t.Errorf("worker step sets %s=%q; the fork worker takes nothing else", k, v)
			}
		}
	}
	if !checkout || !worker {
		t.Fatalf("%s: checkout step found %v, worker step found %v", rbeForkPoolWorkflow, checkout, worker)
	}

	// No secret but the fork worker certificate (never the OSS worker's, which
	// writes AC_OSS), and no repository variables but RBE_FORK_WIRE_ZSTD,
	// RBE_FORK_WIRE_ZSTD_READ_URL, RBE_FORK_WARM_URL, RBE_FORK_WARM_EVERY,
	// RBE_FORK_HOT_URL, RBE_FORK_HOT_EVERY and RBE_FORK_CAS_MAX_BYTES (pinned
	// above), and RBE_FORK_DIST_MIRROR (the measure and worker steps, twice):
	// none can turn isolation down, and none picks the worker code (always
	// the pin).
	secrets := map[string]bool{}
	for _, m := range regexp.MustCompile(`secrets\.([A-Za-z0-9_]+)`).FindAllStringSubmatch(text, -1) {
		secrets[m[1]] = true
	}
	if got := rbeSortedKeys(secrets); strings.Join(got, ",") != "RBE_FORK_WORKER_TLS_CERT,RBE_FORK_WORKER_TLS_KEY" {
		t.Errorf("%s uses secrets %v, want RBE_FORK_WORKER_TLS_CERT and RBE_FORK_WORKER_TLS_KEY only", rbeForkPoolWorkflow, got)
	}
	if n := strings.Count(text, "vars."); n != 9 || strings.Count(text, "vars.RBE_FORK_DIST_MIRROR ") != 2 || !strings.Contains(text, "vars.RBE_FORK_WIRE_ZSTD ") ||
		!strings.Contains(text, "vars.RBE_FORK_WIRE_ZSTD_READ_URL ") || !strings.Contains(text, "vars.RBE_FORK_WARM_URL ") ||
		!strings.Contains(text, "vars.RBE_FORK_WARM_EVERY ") || !strings.Contains(text, "vars.RBE_FORK_HOT_URL ") ||
		!strings.Contains(text, "vars.RBE_FORK_HOT_EVERY ") || !strings.Contains(text, "vars.RBE_FORK_CAS_MAX_BYTES ") {
		t.Errorf("%s reads repository variables %d times; want RBE_FORK_WIRE_ZSTD, RBE_FORK_WIRE_ZSTD_READ_URL, RBE_FORK_WARM_URL, RBE_FORK_WARM_EVERY, RBE_FORK_HOT_URL, RBE_FORK_HOT_EVERY and RBE_FORK_CAS_MAX_BYTES once each and RBE_FORK_DIST_MIRROR twice, nothing else", rbeForkPoolWorkflow, n)
	}
}

// The run name says a worker's role, for people (no scaler reads it):
// each pool workflow takes input role, a choice of
// burst (the default: CI pre-warm and hand dispatches) or floor, and puts it
// and idle_minutes in run-name. The worker never reads role; idle_minutes is
// what changes its behavior.
func TestRBEPoolWorkflowsNameTheirRole(t *testing.T) {
	for _, tc := range []struct{ path, name string }{
		{rbeWorkerWorkflow, "rbe-worker-pool"},
		{rbeForkPoolWorkflow, "rbe-fork-pool"},
		{rbeWorkerLegacyWorkflow, "rbe-worker-legacy"},
	} {
		text := readFile(t, repoRoot(t), tc.path)
		var wf struct {
			Name    string         `yaml:"name"`
			RunName string         `yaml:"run-name"`
			On      map[string]any `yaml:"on"`
		}
		if err := yaml.Unmarshal([]byte(text), &wf); err != nil {
			t.Fatalf("parse %s: %v", tc.path, err)
		}
		want := "${{ format('" + tc.name + " ({0}, idle {1}m)', inputs.role || 'burst', inputs.idle_minutes) }}"
		if tc.path != rbeWorkerLegacyWorkflow {
			// A canary (rbe_worker_sha) is named canary, never floor or
			// burst, and names its commit (TestRBEPoolCanaryInput).
			want = "${{ format('" + tc.name + " ({0}, idle {1}m){2}', inputs.rbe_worker_sha && 'canary' || inputs.role || 'burst', inputs.idle_minutes, inputs.rbe_worker_sha && format(' rbe-worker {0}', inputs.rbe_worker_sha) || '') }}"
		}
		if tc.path == rbeForkPoolWorkflow {
			// And a hot tier pre-check, hot-precheck with its digest
			// (TestRBEHotPrecheckInput).
			want = "${{ format('" + tc.name + " ({0}, idle {1}m){2}', inputs.hot_precheck_digest && 'hot-precheck' || inputs.rbe_worker_sha && 'canary' || inputs.role || 'burst', inputs.idle_minutes, inputs.hot_precheck_digest && format(' digest {0}', inputs.hot_precheck_digest) || inputs.rbe_worker_sha && format(' rbe-worker {0}', inputs.rbe_worker_sha) || '') }}"
		}
		if wf.Name != tc.name || wf.RunName != want {
			t.Errorf("%s: name %q run-name %q, want %q and %q", tc.path, wf.Name, wf.RunName, tc.name, want)
		}
		dispatch, _ := wf.On["workflow_dispatch"].(map[string]any)
		inputs, _ := dispatch["inputs"].(map[string]any)
		role, _ := inputs["role"].(map[string]any)
		opts, _ := role["options"].([]any)
		if role == nil || role["type"] != "choice" || role["default"] != "burst" || len(opts) != 2 || opts[0] != "burst" || opts[1] != "floor" {
			t.Errorf("%s: workflow_dispatch input role = %v, want a choice of burst (default) or floor", tc.path, role)
		}
		// run-name alone reads role: no other reference (inputs.role,
		// inputs['role'], github.event.inputs.role) and no whole-inputs
		// exposure (toJSON(inputs), toJSON(github.event), toJSON(github),
		// github.event.inputs) a step could read. Expressions ignore case
		// (Inputs.Role, toJson), so the patterns do too.
		refs := rbeRoleInputRef.FindAllStringIndex(text, -1)
		if len(refs) != 1 || !strings.HasPrefix(text[strings.LastIndex(text[:refs[0][0]], "\n")+1:], "run-name: ") {
			t.Errorf("%s: input role referenced %d times, want once, in run-name (the worker never reads it)", tc.path, len(refs))
		}
		if m := rbeWholeInputs.FindString(text); m != "" {
			t.Errorf("%s: %q exposes every input, role included, beyond run-name", tc.path, m)
		}
	}
}

var (
	rbeRoleInputRef = regexp.MustCompile(`(?i)inputs\s*(\.\s*role\b|\[\s*['"]role['"]\s*\])`)
	rbeWholeInputs  = regexp.MustCompile(`(?i)toJSON\(\s*(github(\s*\.\s*event(\s*\.\s*inputs)?)?|inputs)\s*\)|github\s*\.\s*event\s*\.\s*inputs`)
)

func rbeSortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// The mint gives a fork PR the rw tier (trusted OSS pool, results cached in
// AC_OSS) only if its author and the run's triggering actor are listed here.
// Logins can be re-registered after a rename; numeric ids never change hands
// (decision D9). One id per line with its login as a comment, the same people
// as the Blacksmith allowlist.
func TestRBEForkAllowlistIsIDBased(t *testing.T) {
	root := repoRoot(t)
	line := regexp.MustCompile(`^([1-9][0-9]{0,11}) # ([A-Za-z0-9](?:[A-Za-z0-9-]{0,38}))$`)
	ids := map[string]string{}
	var logins []string
	for i, l := range strings.Split(readFile(t, root, rbeForkAllowlist), "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		m := line.FindStringSubmatch(l)
		if m == nil {
			t.Errorf("%s:%d: %q is not \"<numeric id> # <login>\"", rbeForkAllowlist, i+1, l)
			continue
		}
		if prev, dup := ids[m[1]]; dup {
			t.Errorf("%s:%d: id %s listed twice (%s, %s)", rbeForkAllowlist, i+1, m[1], prev, m[2])
		}
		ids[m[1]] = m[2]
		logins = append(logins, strings.ToLower(m[2]))
	}
	var blacksmith []string
	for _, l := range strings.Split(readFile(t, root, blacksmithAllowlist), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			blacksmith = append(blacksmith, strings.ToLower(l))
		}
	}
	sort.Strings(logins)
	sort.Strings(blacksmith)
	if len(logins) == 0 || strings.Join(logins, ",") != strings.Join(blacksmith, ",") {
		t.Errorf("%s lists %v, %s lists %v: keep the same people (look up ids with gh api users/<login> --jq .id)",
			rbeForkAllowlist, logins, blacksmithAllowlist, blacksmith)
	}
}

// fork-credential.sh is beads' setup-bazel one, byte for byte. Whatever the mint answers, a build only ever
// goes to the fork endpoint, with ro on oss-fork or rw on oss, and its key is
// PKCS#8 (Bazel's TLS refuses SEC1).
func TestRBEForkCredentialPins(t *testing.T) {
	script := readFile(t, repoRoot(t), rbeForkCredential)
	for _, want := range []string{
		"set -euo pipefail\n",
		`ENDPOINT_RE=${RBE_FORK_ENDPOINT_RE:-'^grpcs://rbe-fork\.ops\.gascity\.com:8444$'}`,
		`[[ $endpoint =~ $ENDPOINT_RE ]] || { echo "::error::rbe-fork mint returned endpoint '$endpoint'" >&2; exit 1; }`,
		`case "$tier/$instance" in ro/oss-fork | rw/oss) ;; *) echo "::error::rbe-fork mint returned tier '$tier' instance '$instance'" >&2; exit 1 ;; esac`,
		`if [ "$tier" != "$RBE_FORK_TIER" ]; then`,
		`openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$dir/fork.key"`,
		`[ "${BAZEL_FORK_REMOTE:-}" = true ] || exit 0`,
		`--connect-timeout 5 --max-time 60`,
		`case "$code" in 429 | 502 | 000) ;; *) break ;; esac`,
		`[ "$attempt" -eq 4 ] || sleep $((attempt * 10))`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("%s missing %q", rbeForkCredential, want)
		}
	}
}

// rbeForkMintCertStub stands in for curl in fork-credential.sh cert: it logs
// each request's URL and timeouts to $RBE_TEST_MINT_LOG and answers as
// RBE_TEST_MINT says: ro (a certificate for tier ro), an HTTP status with an
// error body, 000 (connection refused), or "<first>-then-<rest>" (the first
// request answers <first>). The certificate is self-signed: the script only
// prints its subject; beads' scripts/bazel_fork_mode_test.go covers the rest.
const rbeForkMintCertStub = `#!/usr/bin/env bash
set -euo pipefail
out= url= connect= max=
while [ $# -gt 0 ]; do
	case "$1" in
	-o) out=$2; shift 2 ;;
	--connect-timeout) connect=$2; shift 2 ;;
	--max-time) max=$2; shift 2 ;;
	-w | -H | --data) shift 2 ;;
	-*) shift ;;
	*) url=$1; shift ;;
	esac
done
echo "curl $url connect=$connect max=$max" >>"$RBE_TEST_MINT_LOG"
n=$(grep -c '^curl ' "$RBE_TEST_MINT_LOG")
answer=$RBE_TEST_MINT
case "$answer" in
*-then-*) if [ "$n" -eq 1 ]; then answer=${answer%%-then-*}; else answer=${answer#*-then-}; fi ;;
esac
case "$answer" in
ro)
	openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout /dev/null -days 1 \
		-subj /O=gascity/OU=rbe-fork/CN=ro.gascity.6969.4242.1.bazel -out mint-cert.pem 2>/dev/null
	jq -cn --rawfile pem mint-cert.pem \
		'{tier: "ro", instance: "oss-fork", endpoint: "grpcs://rbe-fork.ops.gascity.com:8444", cert_pem: $pem}' >"$out"
	printf 200
	;;
000) echo "curl: (7) Failed to connect to rbe-mint.ops.gascity.com port 8444" >&2; exit 7 ;;
*) printf '{"error": "stub answer %s"}' "$answer" >"$out"; printf '%s' "$answer" ;;
esac
`

// TestRBEForkCredentialRetries runs fork-credential.sh cert against a
// stubbed mint: it retries only what may pass on its own (429, 502 and
// connection failures), backs off 10, 20 and 30 s between its four
// attempts and never after the last, and gives up connecting after 5 s.
func TestRBEForkCredentialRetries(t *testing.T) {
	for _, tool := range []string{"bash", "jq", "openssl"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	bin := t.TempDir()
	for name, body := range map[string]string{
		"curl":  rbeForkMintCertStub,
		"sleep": "#!/bin/sh\necho \"sleep $*\" >>\"$RBE_TEST_MINT_LOG\"\n",
	} {
		if err := writeFixtureFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The step's $GITHUB_OUTPUT is the helper's .bazelrc.local; result and
	// error are this wrapper's.
	step := `if bash "$RBE_TEST_SCRIPT" cert >out.txt 2>&1; then r=ok; else r=failed; fi
echo "result=$r" >>.bazelrc.local
echo "error=$(grep -o 'mint refused (HTTP [0-9]*)' out.txt || true)" >>.bazelrc.local
`
	for _, c := range []struct {
		answer, result, err string
		calls               int
		sleeps              string
	}{
		{"ro", "ok", "", 1, ""},
		{"429-then-ro", "ok", "", 2, "10"},
		{"502-then-ro", "ok", "", 2, "10"},
		{"000-then-ro", "ok", "", 2, "10"},
		{"429", "failed", "mint refused (HTTP 429)", 4, "10 20 30"},
		{"502", "failed", "mint refused (HTTP 502)", 4, "10 20 30"},
		{"000", "failed", "mint refused (HTTP 000)", 4, "10 20 30"},
		{"403", "failed", "mint refused (HTTP 403)", 1, ""},
		{"503", "failed", "mint refused (HTTP 503)", 1, ""},
	} {
		secret := filepath.Join(t.TempDir(), "secret")
		if err := os.MkdirAll(secret, 0o700); err != nil {
			t.Fatal(err)
		}
		mintLog := filepath.Join(t.TempDir(), "mint.log")
		got := runBazelRCLocalStep(t, step, map[string]string{
			"PATH":                bin + string(os.PathListSeparator) + os.Getenv("PATH"),
			"GITHUB_OUTPUT":       ".bazelrc.local",
			"RBE_TEST_SCRIPT":     filepath.Join(repoRoot(t), rbeForkCredential),
			"RBE_TEST_MINT":       c.answer,
			"RBE_TEST_MINT_LOG":   mintLog,
			"BAZEL_CI_SECRET_DIR": secret,
			"ARTIFACT_ID":         "99",
			"RBE_FORK_PR":         "6969",
			"RBE_FORK_TIER":       "ro",
			"GITHUB_REPOSITORY":   "gastownhall/gascity",
			"GITHUB_RUN_ID":       "4242",
			"GITHUB_RUN_ATTEMPT":  "1",
			"GITHUB_JOB":          "bazel",
		})
		want := []string{"result=" + c.result, "error=" + c.err}
		if c.result == "ok" {
			want = append([]string{
				"cert=" + secret + "/fork.crt", "key=" + secret + "/fork.key",
				"endpoint=grpcs://rbe-fork.ops.gascity.com:8444", "instance=oss-fork", "tier=ro",
			}, want...)
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("mint %s: outputs %q, want %q", c.answer, got, want)
		}
		b, _ := os.ReadFile(mintLog)
		var calls int
		var sleeps []string
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if n, ok := strings.CutPrefix(line, "sleep "); ok {
				sleeps = append(sleeps, n)
			} else if line != "curl https://rbe-mint.ops.gascity.com:8444/v1/cert connect=5 max=60" {
				t.Errorf("mint %s: request %q, want POST /v1/cert with --connect-timeout 5 --max-time 60", c.answer, line)
			} else {
				calls++
			}
		}
		if calls != c.calls || strings.Join(sleeps, " ") != c.sleeps {
			t.Errorf("mint %s: %d requests, slept %q; want %d, %q\n%s", c.answer, calls, sleeps, c.calls, c.sleeps, b)
		}
	}
}

// The hot tier's B3 pre-check (infra nativelink-cas/west README "Hot blobs on
// R2"), vendored from gascity/infra (private: no job here can fetch it) at the
// commit below, with its sha256 beside it; the job checks the sha256 before it
// runs it. The copy carries one fix infra does not have yet: its decode check
// also fails when zstd rejects the stream, not only when the bytes zstd wrote
// hash wrong (TestRBEHotPrecheckInput's decode cases). A new infra version:
// copy the file, keep that fix until infra has it, and update
// rbe-hot-precheck.sha256 and these two constants together.
const (
	rbeHotPrecheckDir         = ".github/rbe-hot"
	rbeHotPrecheckSHA256      = "c0318d670c4f6357b254e59af875315be9b1662aefc106e3b7ed2d8752f1fc05"
	rbeHotPrecheckInfraCommit = "1dbe5d9dad6a6718ab52ac685bce532e0071df00" // gascity/infra rbe-wi/fork-path, nativelink-cas/west/rbe-hot-precheck.sh, plus the decode fix
)

// TestRBEHotPrecheckInput: rbe-fork-pool.yml's hot_precheck_digest runs the
// vendored pre-check instead of a worker: a person's dispatch alone (never
// *[bot]), a strict digest of 64 MiB or more, never with rbe_worker_sha,
// every value through env (no expression inside run), the fork worker
// certificate in 0600 files for the one step, the sha256 checked before the
// script runs, and the job failing unless the script prints "precheck: ok".
// The worker and the drift jobs skip such a run.
func TestRBEHotPrecheckInput(t *testing.T) {
	root := repoRoot(t)
	script := readFile(t, root, rbeHotPrecheckDir+"/rbe-hot-precheck.sh")
	sum := sha256.Sum256([]byte(script))
	if got := hex.EncodeToString(sum[:]); got != rbeHotPrecheckSHA256 {
		t.Errorf("%s/rbe-hot-precheck.sh sha256 %s, want %s (infra %s plus the decode fix): vendor it byte for byte", rbeHotPrecheckDir, got, rbeHotPrecheckSHA256, rbeHotPrecheckInfraCommit)
	}
	if got := readFile(t, root, rbeHotPrecheckDir+"/rbe-hot-precheck.sha256"); got != rbeHotPrecheckSHA256+"  rbe-hot-precheck.sh\n" {
		t.Errorf("rbe-hot-precheck.sha256 = %q, want the sha256sum line of %s", got, rbeHotPrecheckSHA256)
	}
	text := readFile(t, root, rbeForkPoolWorkflow)
	var wf struct {
		Jobs map[string]struct {
			If     string `yaml:"if"`
			RunsOn string `yaml:"runs-on"`
			Steps  []struct {
				Name string            `yaml:"name"`
				Uses string            `yaml:"uses"`
				With map[string]any    `yaml:"with"`
				Env  map[string]string `yaml:"env"`
				Run  string            `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(text), &wf); err != nil {
		t.Fatal(err)
	}
	const onMain = "github.ref == format('refs/heads/{0}', github.event.repository.default_branch)"
	job := wf.Jobs["hot-precheck"]
	if job.If != onMain+" && inputs.hot_precheck_digest != ''" || !strings.HasPrefix(job.RunsOn, "blacksmith-") {
		t.Errorf("hot-precheck if %q runs-on %q, want the default branch with the input, on Blacksmith (the WAF)", job.If, job.RunsOn)
	}
	if !strings.HasSuffix(wf.Jobs["worker"].If, " && inputs.hot_precheck_digest == ''") ||
		!strings.HasSuffix(wf.Jobs["await-drift"].If, " && inputs.hot_precheck_digest == ''") {
		t.Errorf("worker if %q, await-drift if %q: neither may run on a pre-check", wf.Jobs["worker"].If, wf.Jobs["await-drift"].If)
	}
	if len(job.Steps) != 3 || !strings.HasPrefix(job.Steps[0].Uses, "actions/checkout@") || job.Steps[0].With["persist-credentials"] != false {
		t.Fatalf("hot-precheck steps: want checkout (no persisted token), input, pre-check")
	}
	input, check := job.Steps[1], job.Steps[2]
	for _, st := range job.Steps {
		if strings.Contains(st.Run, "${{") {
			t.Errorf("step %q: an expression inside run", st.Name)
		}
	}
	if want := map[string]string{
		"DIGEST": "${{ inputs.hot_precheck_digest }}", "ACTOR": "${{ github.triggering_actor }}",
		"CANARY": "${{ inputs.rbe_worker_sha }}",
	}; !reflect.DeepEqual(input.Env, want) {
		t.Errorf("input step env %v, want %v", input.Env, want)
	}
	if want := map[string]string{
		"DIGEST":   "${{ inputs.hot_precheck_digest }}",
		"CERT_B64": "${{ secrets.RBE_FORK_WORKER_TLS_CERT }}", "KEY_B64": "${{ secrets.RBE_FORK_WORKER_TLS_KEY }}",
	}; !reflect.DeepEqual(check.Env, want) {
		t.Errorf("pre-check step env %v, want %v", check.Env, want)
	}
	order := []string{
		"(cd .github/rbe-hot && sha256sum --strict -c rbe-hot-precheck.sha256)",
		// Each install command its own: under set -e a failed apt-get update
		// stops the step, where an && would carry on to the promotion.
		"command -v zstd >/dev/null || { sudo apt-get update -qq; sudo apt-get install -y -qq zstd >/dev/null; }",
		// The step runs under set -e, which holds inside the EXIT trap too:
		// a failed shred (none on macOS) would end the trap before the rm and
		// leave the certificates behind.
		`trap 'shred -u "$pki"/*.pem 2>/dev/null || true; rm -rf "$pki"' EXIT`,
		`(umask 077 && printf '%s' "$CERT_B64" | base64 -d >"$pki/cert.pem" && printf '%s' "$KEY_B64" | base64 -d >"$pki/key.pem")`,
		`out=$(env -u CERT_B64 -u KEY_B64 DIGEST="$DIGEST" CERT="$pki/cert.pem" KEY="$pki/key.pem"`,
		"bash .github/rbe-hot/rbe-hot-precheck.sh 2>&1) || true",
		`grep -qx 'precheck: ok' <<<"$out" || {`,
	}
	at := 0
	for _, want := range order {
		i := strings.Index(check.Run[at:], want)
		if i < 0 {
			t.Fatalf("pre-check step: %q missing or out of order:\n%s", want, check.Run)
		}
		at += i + len(want)
	}
	if !strings.HasPrefix(strings.TrimSpace(check.Run[at:]), `echo "::error`) {
		t.Error("pre-check step: no 'precheck: ok' must fail the job")
	}
	// Secrets reach the pre-check step alone in this job.
	if n := strings.Count(text, "secrets.RBE_FORK_WORKER_TLS_"); n != 4 {
		t.Errorf("fork worker certificate secrets referenced %d times, want 4 (the worker step 2, the pre-check 2)", n)
	}

	// The step's first command checks the script with sha256sum --strict -c,
	// which the job's Ubuntu runner has and a host without coreutils does not.
	for _, tool := range []string{"bash", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH; the pre-check step runs on the job's Ubuntu runner", tool)
		}
	}

	// The pre-check step, run as the job runs it: from the checkout, with path
	// as PATH and the script's HOT_URL and PROMOTE_URL at edge. No case may
	// leave a certificate file behind.
	runCheck := func(t *testing.T, path, digest, edge string) (string, error) {
		t.Helper()
		dir := t.TempDir()
		step := filepath.Join(dir, "check.sh")
		if err := writeFixtureFile(step, []byte(check.Run), 0o755); err != nil {
			t.Fatal(err)
		}
		tmp := filepath.Join(dir, "tmp")
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			t.Fatal(err)
		}
		env := append(os.Environ(), "PATH="+path, "DIGEST="+digest, "CERT_B64=Q0VSVAo=", "KEY_B64=S0VZCg==",
			"GITHUB_STEP_SUMMARY="+filepath.Join(dir, "summary"), "TMPDIR="+tmp,
			"HOT_URL="+edge+"/h/fork", "PROMOTE_URL="+edge+"/rbe.hot.v1.Hot/Promote")
		out, stderr, err := runRBEScript(root, env, step)
		if left, _ := filepath.Glob(filepath.Join(tmp, "*", "*.pem")); len(left) != 0 {
			t.Errorf("certificate files left behind: %v", left)
		}
		return out + stderr, err
	}
	// zstdFirst puts a zstd stub first on PATH, so the step never installs
	// one. The stub decodes as the script calls it (zstd -q -dc FILE) by
	// writing the object, its own plaintext here, then runs the rest of body.
	zstdFirst := func(t *testing.T, body string) string {
		t.Helper()
		bin := t.TempDir()
		writeExecutable(t, filepath.Join(bin, "zstd"), "#!/bin/sh\ncat \"$3\"\n"+body+"\n")
		return bin + string(os.PathListSeparator) + os.Getenv("PATH")
	}
	const unreachable = "http://127.0.0.1:1"
	h := strings.Repeat("ab", 32)

	// Against nothing (the edge unreachable): the script's FAIL fails the
	// step, and the sha256 was checked first.
	t.Run("a failed pre-check fails the step", func(t *testing.T) {
		out, err := runCheck(t, zstdFirst(t, "exit 0"), h+"-103593364", unreachable)
		if err == nil || !strings.Contains(out, "::error title=rbe hot pre-check::the pre-check did not print 'precheck: ok'") {
			t.Errorf("step passed or said nothing: %v\n%s", err, out)
		}
		if !strings.Contains(out, "rbe-hot-precheck.sh: OK") {
			t.Errorf("the sha256 was not checked first:\n%s", out)
		}
	})

	// No zstd on the runner, and its install fails: the step stops there,
	// before the certificate files and the script. An && between the install
	// commands would carry on to the promotion, which spends the digest, and
	// fail only at the decode.
	t.Run("a failed zstd install stops the step", func(t *testing.T) {
		bin := rbeHostCommandsWithout(t, "zstd", "sudo")
		writeExecutable(t, filepath.Join(bin, "sudo"), "#!/bin/sh\necho \"sudo $*: refused\" >&2\nexit 1\n")
		out, err := runCheck(t, bin, h+"-103593364", unreachable)
		if err == nil || !strings.Contains(out, "sudo apt-get update -qq: refused") ||
			strings.Contains(out, "apt-get install") || strings.Contains(out, "precheck:") {
			t.Errorf("step went on past a failed zstd install (error %v):\n%s", err, out)
		}
	})

	// Check 3, the decode, against a stand-in edge that serves the promoted
	// object: "precheck: ok" needs both the bytes zstd wrote to hash to DIGEST
	// and zstd to accept the whole stream. zstd writes every byte of a valid
	// frame followed by garbage before it rejects the garbage, so the bytes
	// alone pass and only zstd's status fails that object.
	obj := []byte(strings.Repeat("hot tier pre-check\n", 1000))
	objSum := sha256.Sum256(obj)
	digest := hex.EncodeToString(objSum[:]) + "-" + strconv.Itoa(len(obj))
	decodes := "after promotion, ?r=: the object decodes to " + digest
	for _, c := range []struct {
		name, zstd, decode, verdict string
		ok                          bool
	}{
		{"zstd accepts the stream", "exit 0", "ok    " + decodes + " (zstd exit 0)", "precheck: ok", true},
		{
			"zstd rejects the stream after writing it", `echo "zstd: $3: unsupported format" >&2; exit 1`,
			"FAIL  " + decodes + " (zstd exit 1)", "precheck: FAIL (1)", false,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := runCheck(t, zstdFirst(t, c.zstd), digest, rbeHotEdge(t, digest, obj))
			lines := strings.Split(out, "\n")
			if !slices.Contains(lines, c.decode) || !slices.Contains(lines, c.verdict) || (err == nil) != c.ok {
				t.Errorf("want the lines %q and %q and the step passing = %v; error %v:\n%s", c.decode, c.verdict, c.ok, err, out)
			}
		})
	}

	// The input step, run: who may dispatch, and what digest.
	runInput := func(digest, actor, canary string) (string, error) {
		dir := t.TempDir()
		path := filepath.Join(dir, "input.sh")
		if err := writeFixtureFile(path, []byte(input.Run), 0o755); err != nil {
			t.Fatal(err)
		}
		summary := filepath.Join(dir, "summary")
		env := append(os.Environ(), "DIGEST="+digest, "ACTOR="+actor, "CANARY="+canary, "GITHUB_STEP_SUMMARY="+summary)
		out, stderr, err := runRBEScript(dir, env, path)
		return out + stderr, err
	}
	for _, c := range []struct {
		name, digest, actor, canary string
		ok                          bool
	}{
		{"a person, 103 MB", h + "-103593364", "someone", "", true},
		{"exactly 64 MiB", h + "-67108864", "someone", "", true},
		{"the scalers' App", h + "-103593364", "bazel-allocator[bot]", "", false},
		{"any bot", h + "-103593364", "dependabot[bot]", "", false},
		{"under 64 MiB", h + "-67108863", "someone", "", false},
		{"uppercase hex", strings.ToUpper(h) + "-103593364", "someone", "", false},
		{"short hash", h[:63] + "-103593364", "someone", "", false},
		// Octal 67108864: the size check alone would take it.
		{"leading zero size", h + "-0400000000", "someone", "", false},
		{"no size", h, "someone", "", false},
		{"an injection", h + "-103593364; id", "someone", "", false},
		{"two lines", h + "-103593364\n" + h + "-103593364", "someone", "", false},
		{"with a canary", h + "-103593364", "someone", strings.Repeat("c", 40), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := runInput(c.digest, c.actor, c.canary)
			if (err == nil) != c.ok {
				t.Errorf("accepted = %v, want %v\n%s", err == nil, c.ok, out)
			}
		})
	}
}

// rbeHotEdge stands in for the hot tier's edge and its promoter, over plain
// HTTP on loopback, at the pre-check's HOT_URL (<url>/h/fork) and PROMOTE_URL
// (<url>/rbe.hot.v1.Hot/Promote): every key is a 404 until a Promote of
// digest's hash and size, then digest's key answers obj, whatever the query
// string. Promote answers as infra's rbe-hot.py does (json.dumps).
func rbeHotEdge(t *testing.T, digest string, obj []byte) string {
	t.Helper()
	hash, size, _ := strings.Cut(digest, "-")
	var promoted atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/rbe.hot.v1.Hot/Promote":
			var req struct {
				Hash string      `json:"hash"`
				Size json.Number `json:"size"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Hash != hash || req.Size.String() != size {
				http.Error(w, "not a Promote of "+digest, http.StatusBadRequest)
				return
			}
			promoted.Store(true)
			_, _ = fmt.Fprintf(w, `{"key": "h/fork/%s.zst"}`, digest)
		case r.Method == http.MethodGet && r.URL.Path == "/h/fork/"+digest+".zst" && promoted.Load():
			_, _ = w.Write(obj)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// rbeHostCommandsWithout links every command on the test's PATH except names
// into a new directory, the first on PATH winning as for the shell: as PATH,
// this host without those commands.
func rbeHostCommandsWithout(t *testing.T, names ...string) string {
	t.Helper()
	bin := t.TempDir()
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue // the shell skips a missing PATH directory too
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			link := filepath.Join(bin, e.Name())
			if slices.Contains(names, e.Name()) {
				continue
			}
			if _, err := os.Lstat(link); err == nil {
				continue
			}
			if err := os.Symlink(filepath.Join(dir, e.Name()), link); err != nil {
				t.Fatal(err)
			}
		}
	}
	return bin
}
