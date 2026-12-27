package k8s

import (
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/runtime"
)

// hostContextKeys names the controller's own process context. The controller
// inherits these from the host that runs it, so their values are host paths and
// identities that mean nothing inside a container; the image supplies its own
// (HOME and the passwd identity from the image, gc from /usr/local/bin). They
// are never forwarded from the controller environment. Extend the table only
// together with a test that names the new key.
//
//   - HOME, PATH, USER, LOGNAME: the controller's login context. PATH also
//     carries the directory of the controller binary (GC_BIN).
//   - GC_HOME, GC_BIN: controller state directory and generated binary path.
//   - The credential pointers name files on the controller host.
//
// Keys with the xdgPrefix are host context too, and so are the Beads Cloud
// http credential-ladder inputs gc projects into sessions
// (runtime.IsRemoteSessionHostCredentialEnvKey: BEADS_CREDENTIALS_FILE,
// BEADS_HTTP_TOKEN_COMMAND, BEADS_HTTP_CA_FILE, BEADS_HTTP_ALLOW_INSECURE and
// the proxy keys in both spellings, since the pod's network is not the host's).
// The raw BEADS_HTTP_TOKEN is not host context: forwardedEnv drops it
// unconditionally, operator-authored or not, because a plain Pod-spec env
// entry is persisted in etcd and readable by anyone with pod read, and
// [session.k8s] secret_env refuses BEADS_ names (config.K8sSecretEnvNameReserved).
var hostContextKeys = map[string]struct{}{
	"HOME":                           {},
	"PATH":                           {},
	"USER":                           {},
	"LOGNAME":                        {},
	"GC_HOME":                        {},
	"GC_BIN":                         {},
	"GOOGLE_APPLICATION_CREDENTIALS": {},
	"AWS_SHARED_CREDENTIALS_FILE":    {},
	"AWS_CONFIG_FILE":                {},
	"AWS_WEB_IDENTITY_TOKEN_FILE":    {},
}

// xdgPrefix marks the XDG base-directory variables, which the controller
// synthesizes from its own HOME.
const xdgPrefix = "XDG_"

// isHostContextKey reports whether name is controller process context that must
// not be forwarded from the controller environment.
func isHostContextKey(name string) bool {
	if _, ok := hostContextKeys[name]; ok {
		return true
	}
	if runtime.IsRemoteSessionHostCredentialEnvKey(name) {
		return true
	}
	return strings.HasPrefix(name, xdgPrefix)
}

// forwardedEnv returns the environment buildPodEnv consumes: cfgEnv without the
// controller's host context, plus every host-context key the operator authored
// in operatorEnv with the operator's value. A host-context key that reached
// cfgEnv some other way (the controller's own environment, a supervisor
// passthrough, generated plumbing) is dropped. Operator values are forwarded
// verbatim, including empty ones; nothing here parses or remaps them. The raw
// BEADS_HTTP_TOKEN never survives, from either map.
func forwardedEnv(cfgEnv, operatorEnv map[string]string) map[string]string {
	out := make(map[string]string, len(cfgEnv))
	for key, value := range cfgEnv {
		if !isHostContextKey(key) && key != runtime.BeadsHTTPTokenEnv {
			out[key] = value
		}
	}
	for key, value := range operatorEnv {
		if isHostContextKey(key) {
			out[key] = value
		}
	}
	return out
}

// carriesRawHTTPToken reports whether a session's env names a non-empty raw
// BEADS_HTTP_TOKEN, which forwardedEnv drops.
func carriesRawHTTPToken(cfgEnv, operatorEnv map[string]string) bool {
	return strings.TrimSpace(cfgEnv[runtime.BeadsHTTPTokenEnv]) != "" ||
		strings.TrimSpace(operatorEnv[runtime.BeadsHTTPTokenEnv]) != ""
}

// warnDroppedHTTPToken tells the operator, once per agent for the provider's
// life, that the agent's raw BEADS_HTTP_TOKEN was kept out of its pod.
func (p *Provider) warnDroppedHTTPToken(agentName string) {
	if _, warned := p.httpTokenWarned.LoadOrStore(agentName, struct{}{}); warned || p.stderr == nil {
		return
	}
	fmt.Fprintf(p.stderr, "gc: warning: k8s session for agent %q in city %q: BEADS_HTTP_TOKEN was not written into the pod spec (a raw bearer would persist in etcd). To authenticate bd in the pod, set BEADS_CREDENTIALS_FILE in the agent env to a credentials file in a directory the agent's user can write, with both it and its key file owned by that user at mode 600. A Secret mounted through [session.k8s] secret_mounts is read-only at mode 0644, which bd refuses for a key file: copy both files out with `install -m 600` in pre_start, and list claude-credentials at /tmp/claude-secret in secret_mounts too, since a non-empty list replaces that default mount\n", agentName, p.cityName) //nolint:errcheck // best-effort warning
}

// claudeConfigDir is the Claude configuration directory inside the pod. The
// pod env pins CLAUDE_CONFIG_DIR to it and the credential copy fills it, so
// both derive from this one value for any HOME, including an image with none.
func claudeConfigDir(linuxUsername string) string {
	if linuxUsername != "" {
		return "/home/" + linuxUsername + "/.claude"
	}
	return "/home/gcagent/.claude"
}
