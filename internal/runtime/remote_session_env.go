package runtime

import "strings"

// BeadsHTTPTokenEnv is the raw Beads Cloud bearer on the top rung of the http
// (library-extension) credential ladder. The controller projects it into a
// session's env only when its own environment holds one.
const BeadsHTTPTokenEnv = "BEADS_HTTP_TOKEN"

// remoteSessionHostCredentialEnvKeys are the http credential-ladder inputs
// that gc projects into every session of a city with an http scope and that
// describe the controller HOST, not the machine a remote session runs on:
//
//   - BEADS_CREDENTIALS_FILE, BEADS_HTTP_TOKEN_COMMAND, BEADS_HTTP_CA_FILE name
//     files and helpers on the controller's filesystem. On a pod or a remote
//     box they shadow whatever the image or box provides, and bd fails when the
//     named helper is missing there.
//   - BEADS_HTTP_ALLOW_INSECURE is the controller's plain-http consent for the
//     controller's network path to the store; it travels with the ladder.
//   - HTTP_PROXY, HTTPS_PROXY, NO_PROXY (both spellings) describe the
//     controller host's network. A pod or a remote box sits on a different
//     network (a cluster egress, another LAN), where the host's proxy is
//     usually unreachable and its NO_PROXY list names the wrong hosts, so they
//     are host context too.
//
// Remote session providers (k8s, ssh, and exec for a runtime whose handshake
// does not declare its boxes local) keep a value for these keys only when the
// operator authored it in config (runtime.Config.OperatorEnv), which is how an
// operator points a pod or box at its own mounted file, helper, or proxy.
// Local providers (tmux, subprocess, and exec for a runtime that declares its
// boxes local) run on the controller host and receive the projection
// unchanged.
var remoteSessionHostCredentialEnvKeys = map[string]struct{}{
	"BEADS_CREDENTIALS_FILE":    {},
	"BEADS_HTTP_TOKEN_COMMAND":  {},
	"BEADS_HTTP_CA_FILE":        {},
	"BEADS_HTTP_ALLOW_INSECURE": {},
	"HTTP_PROXY":                {},
	"HTTPS_PROXY":               {},
	"NO_PROXY":                  {},
	"http_proxy":                {},
	"https_proxy":               {},
	"no_proxy":                  {},
}

// IsRemoteSessionHostCredentialEnvKey reports whether name is an http
// credential-ladder input that describes the controller host and must not be
// forwarded from the controller into a remote (k8s, ssh or non-local exec)
// session unless the operator authored it.
func IsRemoteSessionHostCredentialEnvKey(name string) bool {
	_, ok := remoteSessionHostCredentialEnvKeys[name]
	return ok
}

// RemoteSessionHostCredentialEnvKeys returns the keys
// IsRemoteSessionHostCredentialEnvKey matches, for drift tests.
func RemoteSessionHostCredentialEnvKeys() []string {
	out := make([]string, 0, len(remoteSessionHostCredentialEnvKeys))
	for key := range remoteSessionHostCredentialEnvKeys {
		out = append(out, key)
	}
	return out
}

// RemoteSessionEnv returns the environment a remote session provider may hand
// to the remote side: env without the raw BEADS_HTTP_TOKEN (never forwarded,
// even when the operator authored it, because a remote provider would persist
// it in a pod spec or on another machine) and without the controller's http
// host credential pointers, except the ones the operator authored in
// operatorEnv, which carry the operator's value. env is not modified.
// droppedToken reports whether a raw token that is not blank was removed, so
// the caller can warn.
func RemoteSessionEnv(env, operatorEnv map[string]string) (out map[string]string, droppedToken bool) {
	out = make(map[string]string, len(env))
	for key, value := range env {
		switch {
		case key == BeadsHTTPTokenEnv:
			if strings.TrimSpace(value) != "" {
				droppedToken = true
			}
		case IsRemoteSessionHostCredentialEnvKey(key):
		default:
			out[key] = value
		}
	}
	for key, value := range operatorEnv {
		if IsRemoteSessionHostCredentialEnvKey(key) {
			out[key] = value
		}
	}
	return out, droppedToken
}
