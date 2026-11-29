package k8s

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// A Pod spec is the Kubernetes analog of a process argument vector: the
// apiserver stores it, `kubectl get pod -o yaml` prints it, and anyone with
// read access to pods can see every literal env value in it. The runtime-wide
// predicate [runtime.ArgvSecretEnvValue] already names which forwarded values
// must stay out of argv, so this adapter applies the same predicate to the
// Pod spec: the entries it selects (the private set) never become Pod env
// entries. They travel over `kubectl exec` stdin instead and the entrypoint
// imports them, as shell data, into the agent's environment.

const (
	// privateEnvDir is the 0700 directory the private set is staged in. It is
	// created by the delivery (so it fails closed if it already exists), read
	// once by the launcher, and removed by it whether or not the launch succeeds.
	privateEnvDir = "/tmp/gc-private-env"
	// privateEnvFile holds the payload (see encodePrivateEnv), mode 0600.
	privateEnvFile = privateEnvDir + "/env"
	// privateEnvReady is the launch gate of a prebaked pod, which has no
	// workspace-ready gate of its own. It lives in the directory the launcher
	// removes, so it never outlives the launch.
	privateEnvReady = privateEnvDir + "/ready"
)

// privateEnvTerminator ends a payload. Stdin consumers (I10) carry the command's
// own stdin after it, so the import must stop exactly here.
const privateEnvTerminator = "."

var privateEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// podEnvSkip lists forwarded controller-scope keys that never reach the pod:
// the controller's own endpoints, replaced by the projected in-cluster Dolt
// target, and its session plumbing.
var podEnvSkip = map[string]bool{
	"GC_BEADS":               true,
	"GC_SESSION":             true,
	"GC_EVENTS":              true,
	"GC_K8S_DOLT_HOST":       true,
	"GC_K8S_DOLT_PORT":       true,
	"GC_DOLT_HOST":           true,
	"GC_DOLT_PORT":           true,
	"GC_DOLT_MANAGED_LOCAL":  true,
	"BEADS_DOLT_SERVER_HOST": true,
	"BEADS_DOLT_SERVER_PORT": true,
}

// podSpecEnvKeep names forwarded keys that stay literal Pod-spec entries on
// purpose although the shared predicate would call them private. The table is
// exact-name only, it is extended only together with a test, and it does NOT
// widen the runtime-wide argv allow list: that list also serves tmux, ssh,
// herdr, acp and subprocess, and a `kubectl exec` child reads the Pod-spec
// environment, which a misclassified key would silently strip it of.
//
// Four classes, none of them credential material:
//
//	(a) values this adapter computes (the controller-path remaps of
//	    buildPodEnvWithSecretEnv): non-secret by construction;
//	(b) operator host-context keys the container's own start reads before the
//	    launcher runs (credCopy): HOME, PATH, USER, LOGNAME, the XDG_ family
//	    (see podSpecEnvKeepPrefix) and the cloud credential-file locations,
//	    which are paths, not credentials;
//	(c) ledger identity, which the exec'd in-pod init and bd read from the Pod
//	    environment: identifiers, not authenticators (GC_DOLT_USER,
//	    GC_DOLT_PASSWORD and their BEADS_DOLT_SERVER_* twins are NOT here);
//	(d) the account name the adapter's own pre-gate entrypoint consumes
//	    (userSetup, the su target and CLAUDE_CONFIG_DIR): exactly
//	    LINUX_USERNAME, by exact case-sensitive name, whatever the value. No
//	    prefix, suffix, pattern, case folding or value inspection: look-alikes
//	    such as LINUX_USERNAME_TOKEN stay private.
var podSpecEnvKeep = map[string]bool{
	// (a)
	"GC_CITY_ROOT":                        true,
	"GC_CITY_RUNTIME_DIR":                 true,
	"GC_STORE_ROOT":                       true,
	"GC_BEADS_SCOPE_ROOT":                 true,
	"GT_ROOT":                             true,
	"GC_PACK_DIR":                         true,
	"GC_PACK_STATE_DIR":                   true,
	"GC_CONTROL_DISPATCHER_TRACE_DEFAULT": true,
	// (b)
	"HOME":                           true,
	"PATH":                           true,
	"USER":                           true,
	"LOGNAME":                        true,
	"GOOGLE_APPLICATION_CREDENTIALS": true,
	"AWS_CONFIG_FILE":                true,
	"AWS_SHARED_CREDENTIALS_FILE":    true,
	"AWS_WEB_IDENTITY_TOKEN_FILE":    true,
	// (c)
	"GC_DOLT_DATABASE":           true,
	"GC_BEADS_PROJECT_ID":        true,
	"GC_BEADS_PREFIX":            true,
	"BEADS_DOLT_SERVER_DATABASE": true,
	// (d)
	"LINUX_USERNAME": true,
}

// podSpecEnvKeepPrefix is the one prefix rule of the table: the XDG base
// directory family is host context (class b).
const podSpecEnvKeepPrefix = "XDG_"

// keepInPodSpec reports whether a forwarded key stays a literal Pod-spec entry.
func keepInPodSpec(key string) bool {
	return runtime.ArgvSafeEnvKey(key) || podSpecEnvKeep[key] || strings.HasPrefix(key, podSpecEnvKeepPrefix)
}

// podEnvIsPrivate reports whether a forwarded entry is kept out of the Pod spec.
// An empty value carries no secret and stays a literal entry, like the shared
// predicate says.
func podEnvIsPrivate(key, value string) bool {
	return !podEnvSkip[key] && value != "" && !keepInPodSpec(key)
}

// privateEnvFromConfig returns the forwarded entries kept out of the Pod spec.
// A name that is not a valid shell identifier is an error: it could not be
// imported, and dropping it silently would hide the loss.
func privateEnvFromConfig(cfgEnv map[string]string) (map[string]string, error) {
	private := map[string]string{}
	for key, value := range cfgEnv {
		if !podEnvIsPrivate(key, value) {
			continue
		}
		if !privateEnvName.MatchString(key) {
			return nil, fmt.Errorf("private environment variable name %q is not a valid shell identifier", key)
		}
		private[key] = value
	}
	return private, nil
}

// encodePrivateEnv renders the payload: one `NAME=<base64 of the value>` line
// per entry in name order, then the terminator line. Base64 keeps every byte of
// a value (quotes, newlines, $, backticks, a trailing newline) inert and the
// text LF-only on any controller OS; the importer never evaluates it.
func encodePrivateEnv(private map[string]string) string {
	keys := make([]string, 0, len(private))
	for key := range private {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var out strings.Builder
	for _, key := range keys {
		out.WriteString(key + "=" + base64.StdEncoding.EncodeToString([]byte(private[key])) + "\n")
	}
	out.WriteString(privateEnvTerminator + "\n")
	return out.String()
}

// privateEnvImportLoop is the shell loop that reads a payload from its stdin
// and exports every entry that the shell does not already define (I5: Pod-spec
// entries, secretKeyRef projections and the entrypoint's own exports keep their
// precedence). The loop stops at the terminator or end of input. Values are
// decoded into variables and exported, never evaluated; the only eval is
// of a name that privateEnvFromConfig validated as an identifier. The trailing
// `x` keeps trailing newlines through command substitution.
const privateEnvImportLoop = `while IFS= read -r gc_l && [ "$gc_l" != ` + privateEnvTerminator + ` ]; do ` +
	`gc_k=${gc_l%%=*}; gc_v=$(printf '%s' "${gc_l#*=}" | base64 -d && printf x) || exit 1; ` +
	`eval "gc_s=\${$gc_k+x}"; ` +
	`[ "$gc_s" = x ] || export "$gc_k=${gc_v%x}"; ` +
	`done; unset gc_l gc_k gc_v gc_s; `

// privateEnvLaunchGate holds a prebaked pod's launcher until the delivery
// completes. Staged pods are already held by the workspace-ready gate.
func privateEnvLaunchGate() string {
	return fmt.Sprintf(`while [ ! -f %s ]; do sleep 0.5; done; `, privateEnvReady)
}

// privateEnvImportFromFile is the launcher's read of the staged payload: import
// it, then remove the whole directory (and the gate in it) whether or not the
// launch that follows succeeds. A missing file is tolerated by the shell.
func privateEnvImportFromFile() string {
	return "{ " + privateEnvImportLoop + "} < " + privateEnvFile + "; rm -rf " + privateEnvDir + "; "
}

// privateEnvChown hands the staged payload to the dynamic user once the
// entrypoint has created that account, before the su-wrapped launcher reads it.
// It is empty when there is no payload.
func privateEnvChown(user string, present bool) string {
	if !present {
		return ""
	}
	return "chown -R " + shellquote.Quote(user) + " " + privateEnvDir + "; "
}

// privateEnvDeliveryArgv stages a payload read from stdin. umask 077 makes the
// directory 0700 and the file 0600; mkdir without -p fails closed if the
// directory already exists.
func privateEnvDeliveryArgv() []string {
	return []string{"sh", "-c", "umask 077 && mkdir " + privateEnvDir + " && cat > " + privateEnvFile}
}

// deliverPrivateEnv writes the private set into the pod over the exec's stdin.
// Nothing about the values appears in the request's argv.
func deliverPrivateEnv(ctx context.Context, ops k8sOps, podName string, private map[string]string) error {
	_, err := ops.execInPod(ctx, podName, "agent", privateEnvDeliveryArgv(), strings.NewReader(encodePrivateEnv(private)))
	return err
}

// openLaunchGate delivers the private set and releases the launcher that waits
// on it. A failed delivery or a failed release of the private gate is returned:
// a pod that cannot carry its credentials and token fence is not handed work.
// The staged workspace-ready signal keeps its warning-only touch.
func (p *Provider) openLaunchGate(ctx context.Context, podName string, cfg runtime.Config) error {
	private, err := privateEnvFromConfig(cfg.Env)
	if err != nil {
		return err
	}
	if len(private) > 0 {
		if err := deliverPrivateEnv(ctx, p.ops, podName, private); err != nil {
			return err
		}
	}
	if !p.prebaked {
		if _, err := p.ops.execInPod(ctx, podName, "agent",
			[]string{"touch", "/workspace/.gc-workspace-ready"}, nil); err != nil {
			fmt.Fprintf(p.stderr, "gc: warning: touch .gc-workspace-ready in %s: %v\n", podName, err) //nolint:errcheck
		}
		return nil
	}
	if len(private) == 0 {
		return nil
	}
	_, err = p.ops.execInPod(ctx, podName, "agent", []string{"touch", privateEnvReady}, nil)
	return err
}

// execWithPrivateEnv runs argv in the pod with the forwarded private set in its
// environment, the way the whole forwarded set used to arrive through the Pod
// spec. A `kubectl exec` process inherits the Pod-spec environment, so a
// command that reads a credential gets it from its own stdin: the payload comes
// first and the command's own stdin follows it, untouched. Nothing is written to
// disk and nothing goes into argv. With no private set the call is unchanged.
func execWithPrivateEnv(ctx context.Context, ops k8sOps, podName string, cfgEnv map[string]string, argv []string, stdin io.Reader) error {
	private, err := privateEnvFromConfig(cfgEnv)
	if err != nil {
		return err
	}
	if len(private) == 0 {
		_, err := ops.execInPod(ctx, podName, "agent", argv, stdin)
		return err
	}
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	// A `sh -c script` command keeps its script in argv[2]: the import is
	// prepended to it. Any other command is exec'd after the import.
	wrapped := append([]string{"sh", "-c", privateEnvImportLoop + `exec "$@"`, "sh"}, argv...)
	if len(argv) == 3 && argv[0] == "sh" && argv[1] == "-c" {
		wrapped = []string{"sh", "-c", privateEnvImportLoop + argv[2]}
	}
	_, err = ops.execInPod(ctx, podName, "agent", wrapped, io.MultiReader(strings.NewReader(encodePrivateEnv(private)), stdin))
	return err
}
