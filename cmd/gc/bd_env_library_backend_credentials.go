package main

import (
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doltauth"
	"github.com/gastownhall/gascity/internal/fsys"
)

// A scope whose own metadata names a backend the linked beads library
// registered as an extension (contract.IsLibraryExtensionBackend; "http" for a
// `bd connect` Beads Cloud store) opens in process through the library's
// ambient credential ladder: BEADS_HTTP_TOKEN, then BEADS_HTTP_TOKEN_COMMAND,
// then the credentials file. gc never resolves a bearer itself; it carries the
// controller's inputs to that ladder to every process that must reach the same
// store with the same credential: the supervisor unit
// (supervisorServiceEnvKeys), agent sessions (sessionBackendEnvWithError),
// exec orders (orderExecEnvWithError), gc-spawned bd
// (applyCompleteNonDoltStorageBindingEnv), and gates
// (convergence.ConditionEnv.Environ).
//
// BEADS_CREDENTIALS_FILE is always absolute. bd keeps its client_credentials
// token cache beside the credentials file and disables it for a relative path,
// and the in-process client, gc-spawned bd, sessions and gates must all name
// the same file even when they run in other directories.
//
// BEADS_HTTP_CA_FILE is passed through unchanged. The in-process data plane
// does not read it (the library pins the CA to http_target.json's ca_file, so
// a private CA on the in-process lane goes through `bd connect --ca-file`),
// but gc-spawned bd and the client_credentials token request do. bd refuses a
// relative CA path, and gc's children must not accept what the operator's own
// bd refuses.
//
// BEADS_HTTP_ALLOW_INSECURE (plain-http consent, env-only) and the proxy keys
// are read from env by the same clients, so they travel with the ladder.
//
// The keys that contain execenv.IsSensitiveKey markers (TOKEN, CREDENTIAL)
// stay sensitive, so execenv.RedactText masks their values in captured output.
// The proxy keys carry no marker; runtime.SecretEnvValues still treats them as
// secret (its predicate is an allow list), and nothing logs these values.
const (
	beadsHTTPTokenEnv         = "BEADS_HTTP_TOKEN"
	beadsHTTPCAFileEnv        = "BEADS_HTTP_CA_FILE"
	beadsHTTPAllowInsecureEnv = "BEADS_HTTP_ALLOW_INSECURE"
	beadsCredentialsFileEnv   = "BEADS_CREDENTIALS_FILE"
)

// httpProxyEnvKeys are the proxy settings Go's http client reads from env, in
// both spellings.
var httpProxyEnvKeys = []string{
	"HTTP_PROXY",
	"HTTPS_PROXY",
	"NO_PROXY",
	"http_proxy",
	"https_proxy",
	"no_proxy",
}

// libraryBackendPinnedSessionKeys are the ladder-adjacent keys a session of an
// http city pins to "" when the controller does not hold them, so a stale copy
// (tmux's global env, a session that outlived a supervisor restart, an older
// unit) cannot sit on a higher rung than the controller's own credential.
// BEADS_CREDENTIALS_FILE is handled on its own: it always names the
// controller's file, or "" when there is none.
var libraryBackendPinnedSessionKeys = []string{
	beadsHTTPTokenEnv,
	beadsHTTPTokenCommandEnv,
	beadsHTTPCAFileEnv,
	beadsHTTPAllowInsecureEnv,
}

// libraryBackendCredentialFile returns the absolute credentials file the
// controller's own ladder reads: its BEADS_CREDENTIALS_FILE made absolute
// against its working directory, else bd's default path when that file exists,
// else "". The ambient read goes through the native-open guard because
// BEADS_CREDENTIALS_FILE is one of the keys a concurrent native Dolt open
// projects transiently into the process environment.
func libraryBackendCredentialFile() string {
	return doltauth.ResolveCredentialsFile(ambientNativeDoltOpenEnv(beadsCredentialsFileEnv))
}

// projectLibraryBackendSessionEnv sets a session's http credential inputs
// from the controller's own environment:
//
//   - BEADS_CREDENTIALS_FILE: the controller's absolute file (a value already
//     in env, which came from the controller, is made absolute), else "".
//   - each libraryBackendPinnedSessionKeys key: a non-empty value already in
//     env wins, else the controller's value, else "" (pinned).
//   - the proxy keys: the controller's value when it holds one; never pinned.
//
// The raw BEADS_HTTP_TOKEN thus reaches a session only when the controller's
// own environment holds one, so the session stays on the controller's rung.
func projectLibraryBackendSessionEnv(env map[string]string) {
	if env == nil {
		return
	}
	if value := strings.TrimSpace(env[beadsCredentialsFileEnv]); value != "" {
		env[beadsCredentialsFileEnv] = doltauth.ResolveCredentialsFile(value)
	} else {
		env[beadsCredentialsFileEnv] = libraryBackendCredentialFile()
	}
	for _, key := range libraryBackendPinnedSessionKeys {
		if strings.TrimSpace(env[key]) != "" {
			continue
		}
		env[key] = strings.TrimSpace(ambientNativeDoltOpenEnv(key))
	}
	for _, key := range httpProxyEnvKeys {
		if strings.TrimSpace(env[key]) != "" {
			continue
		}
		if ambient := strings.TrimSpace(ambientNativeDoltOpenEnv(key)); ambient != "" {
			env[key] = ambient
		}
	}
}

// projectLibraryBackendOrderEnv gives an exec order's env the controller's
// absolute credentials file. Orders already get the token command
// (projectBeadsHTTPTokenCommandExecEnv), and the CA value, plain-http consent
// and proxy keys carry no sensitive marker, so the order runner inherits them.
func projectLibraryBackendOrderEnv(env map[string]string) {
	if env == nil {
		return
	}
	if value := strings.TrimSpace(env[beadsCredentialsFileEnv]); value != "" {
		env[beadsCredentialsFileEnv] = doltauth.ResolveCredentialsFile(value)
	} else if path := libraryBackendCredentialFile(); path != "" {
		env[beadsCredentialsFileEnv] = path
	}
}

// libraryBackendOperatorOverridableKeys are the projected session keys an
// operator's own [workspace.env], provider or agent value may override (see
// withholdOperatorSetLibraryBackendEnv). BEADS_CREDENTIALS_FILE is not one:
// the in-process client reads only the controller's, so sessions must too.
var libraryBackendOperatorOverridableKeys = append(append([]string(nil), libraryBackendPinnedSessionKeys...), httpProxyEnvKeys...)

// withholdOperatorSetLibraryBackendEnv drops from backendEnv each overridable
// key an operator-authored session env layer sets to a non-empty value, so the
// backend env (merged last) does not override it.
func withholdOperatorSetLibraryBackendEnv(backendEnv map[string]string, operatorLayers ...map[string]string) {
	for _, key := range libraryBackendOperatorOverridableKeys {
		if _, ok := backendEnv[key]; !ok {
			continue
		}
		for _, layer := range operatorLayers {
			if strings.TrimSpace(layer[key]) != "" {
				delete(backendEnv, key)
				break
			}
		}
	}
}

// libraryBackendCredentialsFileWarned records the cities already warned about a
// per-city BEADS_CREDENTIALS_FILE, keyed by city path.
var libraryBackendCredentialsFileWarned sync.Map

// warnPerCityLibraryBackendCredentialsFile warns once per city when an http
// city's operator-authored session env sets BEADS_CREDENTIALS_FILE. The
// supervisor is one process with one ambient ladder, so that value could reach
// sessions but never the in-process client; the controller's value is used in
// the sessions it runs on its own host instead. A session whose box runs
// elsewhere (runtime.RemoteSessionEnv: the k8s and ssh providers, and exec
// runtimes that do not declare their boxes local) gets the operator's value,
// since the controller's file does not exist there.
func warnPerCityLibraryBackendCredentialsFile(stderr io.Writer, cityPath string, rigs []config.Rig, operatorLayers ...map[string]string) {
	if stderr == nil {
		return
	}
	set := false
	for _, layer := range operatorLayers {
		if strings.TrimSpace(layer[beadsCredentialsFileEnv]) != "" {
			set = true
			break
		}
	}
	if !set || !cityHasLibraryExtensionScope(cityPath, rigs) {
		return
	}
	if _, warned := libraryBackendCredentialsFileWarned.LoadOrStore(cityPath, true); warned {
		return
	}
	fmt.Fprintf(stderr, "gc: warning: city %s sets BEADS_CREDENTIALS_FILE in [workspace.env], a provider or an agent env, "+ //nolint:errcheck // best-effort warning
		"but its http store is opened in process from the controller's own credential ladder, "+
		"so the controller and the sessions it runs on this host use the controller's BEADS_CREDENTIALS_FILE: "+
		"set it in the environment `gc start` runs in. Only sessions whose boxes run elsewhere "+
		"(k8s and ssh sessions, and exec runtimes that do not declare their boxes local) use the value you set, "+
		"which must name a file on that box.\n", cityPath)
}

// scopeNamesLibraryExtensionBackend reports whether scopeRoot's own
// .beads/metadata.json names a backend the linked beads library registered as
// an extension. Unreadable or malformed metadata answers false; the store
// paths report those errors themselves.
func scopeNamesLibraryExtensionBackend(scopeRoot string) bool {
	if strings.TrimSpace(scopeRoot) == "" {
		return false
	}
	meta, ok, err := contract.LoadMetadataState(fsys.OSFS{}, scopeMetadataJSONPath(scopeRoot))
	if err != nil || !ok {
		return false
	}
	return contract.IsLibraryExtensionBackend(strings.TrimSpace(meta.Backend))
}

// cityHasLibraryExtensionScope reports whether the city or any of its bound
// rigs is a library-extension scope by its own metadata.
func cityHasLibraryExtensionScope(cityPath string, rigs []config.Rig) bool {
	if scopeNamesLibraryExtensionBackend(cityPath) {
		return true
	}
	for _, rig := range rigs {
		if strings.TrimSpace(rig.Path) == "" {
			continue
		}
		if scopeNamesLibraryExtensionBackend(resolveStoreScopeRoot(cityPath, rig.Path)) {
			return true
		}
	}
	return false
}

// applyLibraryBackendCredentialEnv runs project on env when the city has a
// library-extension scope. A process whose own scope is not http can still
// reach an http rig of the same city (gc bd --rig, gc hook), so the city as a
// whole decides. A city that selects the hosted Beads credential provider
// keeps its rule that no ambient BEADS_* value reaches its processes.
func applyLibraryBackendCredentialEnv(env map[string]string, cityPath string, rigs []config.Rig, project func(map[string]string)) error {
	if env == nil || !cityHasLibraryExtensionScope(cityPath, rigs) {
		return nil
	}
	hosted, err := citySelectsHostedBeadsCredentialProvider(cityPath)
	if err != nil || hosted {
		return err
	}
	project(env)
	return nil
}
