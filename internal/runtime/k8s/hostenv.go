package k8s

import "strings"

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
// Keys with the xdgPrefix are host context too.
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
	return strings.HasPrefix(name, xdgPrefix)
}

// forwardedEnv returns the environment buildPodEnv consumes: cfgEnv without the
// controller's host context, plus every host-context key the operator authored
// in operatorEnv with the operator's value. A host-context key that reached
// cfgEnv some other way (the controller's own environment, a supervisor
// passthrough, generated plumbing) is dropped. Operator values are forwarded
// verbatim, including empty ones; nothing here parses or remaps them.
func forwardedEnv(cfgEnv, operatorEnv map[string]string) map[string]string {
	out := make(map[string]string, len(cfgEnv))
	for key, value := range cfgEnv {
		if !isHostContextKey(key) {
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

// claudeConfigDir is the Claude configuration directory inside the pod. The
// pod env pins CLAUDE_CONFIG_DIR to it and the credential copy fills it, so
// both derive from this one value for any HOME, including an image with none.
func claudeConfigDir(linuxUsername string) string {
	if linuxUsername != "" {
		return "/home/" + linuxUsername + "/.claude"
	}
	return "/home/gcagent/.claude"
}
