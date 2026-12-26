package main

import (
	"strings"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doltauth"
	"github.com/gastownhall/gascity/internal/fsys"
)

// A scope whose own metadata names a backend the linked beads library
// registered as an extension (contract.IsLibraryExtensionBackend; "http" for a
// `bd connect` Beads Cloud store) opens in process through the library's
// ambient credential ladder: BEADS_HTTP_TOKEN, then BEADS_HTTP_TOKEN_COMMAND,
// then the credentials file, with BEADS_HTTP_CA_FILE naming the CA bundle. gc
// never resolves a bearer itself; it carries the controller's inputs to that
// ladder to every process that must reach the same store with the same
// credential: the supervisor unit (supervisorServiceEnvKeys), agent sessions
// (sessionBackendEnvWithError), exec orders (orderExecEnvWithError), and gates
// (convergence.ConditionEnv.Environ).
//
// The two paths are always absolute. bd keeps its client_credentials token
// cache beside the credentials file and disables it for a relative path, and
// the in-process client, gc-spawned bd, sessions and gates must all name the
// same file even when they run in other directories.
//
// The keys that contain execenv.IsSensitiveKey markers (TOKEN, CREDENTIAL)
// stay sensitive, so execenv.RedactText masks their values in captured output.
const (
	beadsHTTPTokenEnv       = "BEADS_HTTP_TOKEN"
	beadsHTTPCAFileEnv      = "BEADS_HTTP_CA_FILE"
	beadsCredentialsFileEnv = "BEADS_CREDENTIALS_FILE"
)

// libraryBackendCredentialFile returns the absolute credentials file the
// controller's own ladder reads: its BEADS_CREDENTIALS_FILE made absolute
// against its working directory, else bd's default path when that file exists,
// else "". The ambient read goes through the native-open guard because
// BEADS_CREDENTIALS_FILE is one of the keys a concurrent native Dolt open
// projects transiently into the process environment.
func libraryBackendCredentialFile() string {
	return doltauth.ResolveCredentialsFile(ambientNativeDoltOpenEnv(beadsCredentialsFileEnv))
}

// projectLibraryBackendCredentialEnv carries the controller's http credential
// inputs into env, the env of a process that may open a library-extension
// scope. A non-empty value already in env wins; a path already there is only
// made absolute. includeToken also carries BEADS_HTTP_TOKEN, and only when the
// controller's own environment holds one, so the process stays on the same
// rung of the ladder as the controller.
func projectLibraryBackendCredentialEnv(env map[string]string, includeToken bool) {
	if env == nil {
		return
	}
	if value := strings.TrimSpace(env[beadsCredentialsFileEnv]); value != "" {
		env[beadsCredentialsFileEnv] = doltauth.ResolveCredentialsFile(value)
	} else if path := libraryBackendCredentialFile(); path != "" {
		env[beadsCredentialsFileEnv] = path
	}
	if value := strings.TrimSpace(env[beadsHTTPCAFileEnv]); value != "" {
		env[beadsHTTPCAFileEnv] = doltauth.AbsoluteHostScopedPath(value)
	} else if ca := doltauth.AbsoluteHostScopedPath(ambientNativeDoltOpenEnv(beadsHTTPCAFileEnv)); ca != "" {
		env[beadsHTTPCAFileEnv] = ca
	}
	keys := []string{beadsHTTPTokenCommandEnv}
	if includeToken {
		keys = append(keys, beadsHTTPTokenEnv)
	}
	for _, key := range keys {
		if strings.TrimSpace(env[key]) != "" {
			continue
		}
		if ambient := strings.TrimSpace(ambientNativeDoltOpenEnv(key)); ambient != "" {
			env[key] = ambient
		}
	}
}

// libraryBackendSessionOnlyKeys are the projected keys no other session env
// layer sets, so an operator's own [workspace.env] or agent env value for one
// must win over the controller's (see withholdOperatorSetLibraryBackendEnv).
var libraryBackendSessionOnlyKeys = []string{
	beadsHTTPTokenEnv,
	beadsHTTPTokenCommandEnv,
	beadsHTTPCAFileEnv,
}

// withholdOperatorSetLibraryBackendEnv drops from backendEnv each http-only
// credential key an operator-authored session env layer sets to a non-empty
// value, so the backend env (merged last) does not override it.
func withholdOperatorSetLibraryBackendEnv(backendEnv map[string]string, operatorLayers ...map[string]string) {
	for _, key := range libraryBackendSessionOnlyKeys {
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

// applyLibraryBackendCredentialEnv projects the http credential inputs into
// env (a session's backend env, or an exec order's env) when the city has a
// library-extension scope. A process whose own scope is not http can still
// reach an http rig of the same city (gc bd --rig, gc hook), so the city as a
// whole decides. includeToken is passed to projectLibraryBackendCredentialEnv.
// A city that selects the hosted Beads credential provider keeps its rule that
// no ambient BEADS_* value reaches its processes.
func applyLibraryBackendCredentialEnv(env map[string]string, cityPath string, rigs []config.Rig, includeToken bool) error {
	if env == nil || !cityHasLibraryExtensionScope(cityPath, rigs) {
		return nil
	}
	hosted, err := citySelectsHostedBeadsCredentialProvider(cityPath)
	if err != nil || hosted {
		return err
	}
	projectLibraryBackendCredentialEnv(env, includeToken)
	return nil
}
