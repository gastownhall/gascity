package k8s

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
)

const (
	credentialAccessSentinel  = "SYNTHETIC_ACCESS_SYNC_12_a91"
	credentialRefreshSentinel = "SYNTHETIC_REFRESH_SYNC_12_r92"
)

func credentialSource12(refresh bool) string {
	oauth := map[string]any{
		"accessToken": credentialAccessSentinel, "expiresAt": 4102444800000,
		"scopes": []string{"user:profile", "user:inference"}, "subscriptionType": "fixture-plan",
	}
	if refresh {
		oauth["refreshToken"] = credentialRefreshSentinel
	}
	body, err := json.Marshal(map[string]any{"claudeAiOauth": oauth})
	if err != nil {
		panic(err) // a fixed, JSON-encodable test literal
	}
	return string(body) + "\n"
}

type credentialRequest12 struct {
	Args     []string        `json:"args"`
	Input    string          `json:"input"`
	Prepared json.RawMessage `json:"prepared"`
}

type credentialFixture12 struct {
	root, source, bin, repo string
	env                     []string
	original                map[string]string
	git                     corev1.Secret
}

func newCredentialFixture12(t *testing.T) *credentialFixture12 {
	t.Helper()
	f := &credentialFixture12{root: t.TempDir(), original: map[string]string{}}
	f.source, f.bin = filepath.Join(f.root, "source"), filepath.Join(f.root, "bin")
	f.repo = filepath.Dir(filepath.Dir(filepath.Dir(controllerScriptPath(t))))
	for _, dir := range []string{f.source, f.bin, filepath.Join(f.root, "home"), filepath.Join(f.root, "tmp"), filepath.Join(f.root, "city")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f.setSource(t, ".credentials.json", credentialSource12(true))
	f.setSource(t, "settings.json", "{\"permissions\":{\"allow\":[\"Read\"]},\"env\":{\"OTHER_PROVIDER_API_KEY\":\"SYNTHETIC_OTHER_PROVIDER_12\"}}\n")
	f.setSource(t, ".claude.json", "{\"hasCompletedOnboarding\":true,\"oauthAccount\":{\"accountUuid\":\"fixture-account-12\"}}\n")
	f.git.Name, f.git.Namespace, f.git.ResourceVersion = "git-credentials", "fixture-credentials", "original-git"
	f.git.Data = map[string][]byte{"token": []byte("SYNTHETIC_INDEPENDENT_GIT_12")}
	old := corev1.Secret{}
	old.Name, old.Namespace, old.ResourceVersion = "claude-credentials", "fixture-credentials", "original-claude"
	old.Data = map[string][]byte{".credentials.json": []byte(strings.ReplaceAll(credentialSource12(false), credentialAccessSentinel, "SYNTHETIC_OLD_ACCESS_12"))}
	f.writeState(t, map[string]corev1.Secret{old.Name: old, f.git.Name: f.git})
	writeCredentialFile12(t, filepath.Join(f.root, "city", "city.toml"), "[workspace]\nname = \"credential-fixture\"\nprefix = \"cf\"\n", 0o600)
	writeCredentialFile12(t, filepath.Join(f.bin, "gc"), `#!/usr/bin/env bash
set -eu
if [ "$1" = config ] && [ "$2" = show ]; then cat "$CREDENTIAL_TEST_ROOT/city/city.toml"; exit 0; fi
echo 'unexpected fixture gc operation' >&2
exit 1
`, 0o755)
	writeCredentialFile12(t, filepath.Join(f.bin, "sleep"), "#!/bin/sh\nexit 0\n", 0o755)
	writeCredentialFile12(t, filepath.Join(f.bin, "kubectl"), credentialKubectl12, 0o755)
	f.env = append(
		os.Environ(),
		"PATH="+f.bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"HOME="+filepath.Join(f.root, "home"), "TMPDIR="+filepath.Join(f.root, "tmp"),
		"KUBECONFIG="+filepath.Join(f.root, "no-live-kubeconfig"),
		"CLAUDE_DIR="+f.source, "CLAUDE_CONFIG_SRC="+f.source,
		"GC_HOME="+filepath.Join(f.root, "home", "gc"), "GC_BIN="+filepath.Join(f.bin, "gc"),
		"GC_K8S_NAMESPACE=fixture-credentials", "GC_K8S_CONTEXT=fixture-context",
		"GC_DOLT_HOST=", "GC_DOLT_PORT=", "GC_K8S_DOLT_HOST=", "GC_K8S_DOLT_PORT=",
		"CREDENTIAL_TEST_ROOT="+f.root,
	)
	return f
}

func writeCredentialFile12(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func (f *credentialFixture12) setSource(t *testing.T, name, body string) {
	t.Helper()
	writeCredentialFile12(t, filepath.Join(f.source, name), body, 0o600)
	f.original[name] = body
}

func (f *credentialFixture12) removeSource(t *testing.T, name string) {
	t.Helper()
	if err := os.Remove(filepath.Join(f.source, name)); err != nil {
		t.Fatal(err)
	}
	delete(f.original, name)
}

func (f *credentialFixture12) state(t *testing.T) map[string]corev1.Secret {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(f.root, "secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]corev1.Secret
	if err := json.Unmarshal(body, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

func (f *credentialFixture12) writeState(t *testing.T, state map[string]corev1.Secret) {
	t.Helper()
	body, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	writeCredentialFile12(t, filepath.Join(f.root, "secrets.json"), string(body), 0o600)
}

func (f *credentialFixture12) existingFromSource(t *testing.T, refresh bool) {
	t.Helper()
	state := f.state(t)
	secret := state["claude-credentials"]
	secret.Data = map[string][]byte{}
	for name, body := range f.original {
		secret.Data[name] = []byte(body)
	}
	secret.Data[".credentials.json"] = []byte(credentialSource12(refresh))
	state[secret.Name] = secret
	f.writeState(t, state)
}

func (f *credentialFixture12) run(t *testing.T, path string) (string, error) {
	t.Helper()
	var out []byte
	var err error
	switch path {
	case "make":
		out, err = runScriptCommand(f.env, nil, "bash", "-c", `cd "$1" && exec make --no-print-directory k8s-secret`, "credential-make", f.repo)
	case "sync":
		out, err = runScriptCommand(f.env, nil, controllerScriptPath(t), "sync-creds")
	case "deploy":
		out, err = runScriptCommand(f.env, nil, controllerScriptPath(t), "deploy", filepath.Join(f.root, "city"))
	default:
		t.Fatalf("unknown credential test path %q", path)
	}
	return string(out), err
}

func (f *credentialFixture12) requests(t *testing.T) []credentialRequest12 {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(f.root, "requests.jsonl"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var requests []credentialRequest12
	for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		var request credentialRequest12
		if err := json.Unmarshal([]byte(line), &request); err != nil {
			t.Fatal(err)
		}
		if string(request.Prepared) == "null" {
			request.Prepared = nil
		}
		requests = append(requests, request)
	}
	return requests
}

func credentialContains12(body, value string) bool {
	views := []string{body}
	word := regexp.MustCompile(`[A-Za-z0-9+/]{12,}={0,2}`)
	for depth, start := 0, 0; depth < 3; depth++ {
		end := len(views)
		for _, view := range views[start:end] {
			if strings.Contains(view, value) {
				return true
			}
			for _, token := range word.FindAllString(view, -1) {
				decoded, err := base64.StdEncoding.DecodeString(token)
				if err == nil && utf8.Valid(decoded) && !slices.Contains(views, string(decoded)) {
					views = append(views, string(decoded))
				}
			}
		}
		start = end
	}
	return false
}

func (f *credentialFixture12) assertSourceAndBoundaries(t *testing.T, output string) {
	t.Helper()
	entries, err := os.ReadDir(f.source)
	if err != nil || len(entries) != len(f.original) {
		t.Error("credential producer changed the host source directory")
	}
	for name, before := range f.original {
		after, err := os.ReadFile(filepath.Join(f.source, name))
		if err != nil || string(after) != before {
			t.Errorf("credential producer modified host source %s", name)
		}
	}
	if !reflect.DeepEqual(f.state(t)[f.git.Name], f.git) {
		t.Error("credential producer changed the independent git Secret")
	}
	for _, value := range []string{credentialAccessSentinel, credentialRefreshSentinel} {
		if credentialContains12(output, value) {
			t.Error("credential producer exposed authentication material in its output")
		}
	}
	for _, request := range f.requests(t) {
		for _, value := range []string{credentialAccessSentinel, credentialRefreshSentinel} {
			if credentialContains12(strings.Join(request.Args, "\n"), value) {
				t.Error("credential producer exposed authentication material in kubectl argv")
			}
		}
		if credentialContains12(request.Input+string(request.Prepared), credentialRefreshSentinel) {
			t.Error("credential producer sent refresh material in a kubectl update")
		}
		var object struct{ Kind string }
		if len(request.Prepared) > 0 && json.Unmarshal(request.Prepared, &object) == nil && object.Kind == "Pod" && credentialContains12(string(request.Prepared), credentialAccessSentinel) {
			t.Error("credential producer placed access material literally in the Pod manifest")
		}
	}
	if err := filepath.WalkDir(f.root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == f.source {
			return filepath.SkipDir // the immutable operator input is the source
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if credentialContains12(string(body), credentialRefreshSentinel) {
			t.Errorf("refresh material remains in a generated artifact %s", strings.TrimPrefix(path, f.root+string(os.PathSeparator)))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func (f *credentialFixture12) assertSynced(t *testing.T) {
	t.Helper()
	secret, ok := f.state(t)["claude-credentials"]
	if !ok {
		t.Fatal("credential producer left no Claude Secret")
	}
	if len(secret.Data) != len(f.original) {
		t.Error("credential producer lost supported configuration files")
	}
	for name, source := range f.original {
		if name != ".credentials.json" {
			if string(secret.Data[name]) != source {
				t.Errorf("credential producer changed supported %s content", name)
			}
			continue
		}
		var want, got map[string]any
		if err := json.Unmarshal([]byte(source), &want); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(secret.Data[name], &got); err != nil {
			t.Fatal("credential producer wrote invalid authentication JSON")
		}
		delete(want["claudeAiOauth"].(map[string]any), "refreshToken")
		if !reflect.DeepEqual(got, want) {
			t.Error("Secret must preserve supported access/expiry/scope fields while excluding refresh material")
		}
	}
}

func TestK8sCredentialProducersExcludeRefreshMaterial(t *testing.T) {
	for _, path := range []string{"make", "sync", "deploy"} {
		t.Run(path, func(t *testing.T) {
			f := newCredentialFixture12(t)
			for name := range f.original {
				if err := os.Chmod(filepath.Join(f.source, name), 0o400); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(f.source, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Chmod(f.source, 0o700); err != nil {
					t.Error(err)
				}
			})
			output, err := f.run(t, path)
			if err != nil {
				t.Fatalf("valid credential update failed: %v\n%s", err, output)
			}
			f.assertSynced(t)
			f.assertSourceAndBoundaries(t, output)
		})
	}
}

func TestK8sCredentialProducersPreserveRefreshFreeShapes(t *testing.T) {
	for _, path := range []string{"make", "sync"} {
		for _, optional := range []string{"both", "neither", "settings", "onboarding"} {
			t.Run(path+"/"+optional, func(t *testing.T) {
				f := newCredentialFixture12(t)
				f.setSource(t, ".credentials.json", credentialSource12(false))
				if optional == "neither" || optional == "settings" {
					f.removeSource(t, ".claude.json")
				}
				if optional == "neither" || optional == "onboarding" {
					f.removeSource(t, "settings.json")
				}
				output, err := f.run(t, path)
				if err != nil {
					t.Fatalf("refresh-free input failed: %v\n%s", err, output)
				}
				f.assertSynced(t)
				f.assertSourceAndBoundaries(t, output)
			})
		}
	}
}

func TestK8sCredentialProducersCreateAccessOnlySecretWhenAbsent(t *testing.T) {
	for _, path := range []string{"make", "sync"} {
		t.Run(path, func(t *testing.T) {
			f := newCredentialFixture12(t)
			f.setSource(t, ".credentials.json", credentialSource12(false))
			state := f.state(t)
			delete(state, "claude-credentials")
			f.writeState(t, state)
			output, err := f.run(t, path)
			if err != nil {
				t.Fatalf("new access-only Secret creation failed: %v\n%s", err, output)
			}
			f.assertSynced(t)
			f.assertSourceAndBoundaries(t, output)
		})
	}
}

func TestK8sCredentialSyncRepairsTaintedMatchingAccessToken(t *testing.T) {
	f := newCredentialFixture12(t)
	f.existingFromSource(t, true)
	output, err := f.run(t, "sync")
	if err != nil {
		t.Fatalf("tainted Secret update failed: %v\n%s", err, output)
	}
	f.assertSynced(t)
	f.assertSourceAndBoundaries(t, output)
}

func TestK8sCredentialSyncCleanMatchingTokenIsIdempotent(t *testing.T) {
	f := newCredentialFixture12(t)
	f.existingFromSource(t, false)
	before := f.state(t)
	output, err := f.run(t, "sync")
	if err != nil || !reflect.DeepEqual(before, f.state(t)) {
		t.Error("clean matching access-only Secret should remain in sync")
	}
	for _, request := range f.requests(t) {
		if len(request.Prepared) > 0 {
			t.Error("clean matching Secret was needlessly updated")
		}
	}
	f.assertSourceAndBoundaries(t, output)
}

func TestK8sCredentialProducersRejectInvalidInputWithoutReplacingSecret(t *testing.T) {
	for _, path := range []string{"make", "sync"} {
		for _, tc := range []struct{ name, body string }{
			{"missing", ""},
			{"empty", ""},
			{"malformed", "{"},
			{"wrong-root", "[]"},
			{"empty-object", "{}"},
			{"refresh-only", fmt.Sprintf(`{"claudeAiOauth":{"refreshToken":%q}}`, credentialRefreshSentinel)},
			{"empty-access", `{"claudeAiOauth":{"accessToken":""}}`},
			{"numeric-access", `{"claudeAiOauth":{"accessToken":123}}`},
			{"two-documents", `{"claudeAiOauth":{"accessToken":"a1"}}{"claudeAiOauth":{"accessToken":"a2"}}`},
			{"trailing-object", `{"claudeAiOauth":{"accessToken":"a1"}}{}`},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				f := newCredentialFixture12(t)
				if tc.name == "missing" {
					f.removeSource(t, ".credentials.json")
				} else {
					f.setSource(t, ".credentials.json", tc.body)
				}
				before := f.state(t)
				output, err := f.run(t, path)
				if (tc.name != "missing" || path != "sync") && err == nil {
					t.Error("invalid requested authentication must fail visibly")
				}
				if !reflect.DeepEqual(before, f.state(t)) {
					t.Error("invalid/missing input deleted or replaced a good Secret")
				}
				f.assertSourceAndBoundaries(t, output)
			})
		}
	}
}

func TestK8sCredentialPreparationFailurePreservesGoodSecret(t *testing.T) {
	for _, path := range []string{"make", "sync"} {
		t.Run(path, func(t *testing.T) {
			f := newCredentialFixture12(t)
			writeCredentialFile12(t, filepath.Join(f.root, "fail-prepare"), "", 0o600)
			before := f.state(t)
			output, err := f.run(t, path)
			if err == nil || !reflect.DeepEqual(before, f.state(t)) {
				t.Error("failed Secret preparation must fail without deleting the good Secret")
			}
			f.assertSourceAndBoundaries(t, output)
		})
	}
}

func TestK8sCredentialInspectionDetectsRefreshNegativeControl(t *testing.T) {
	f := newCredentialFixture12(t)
	_, err := runScriptCommand(f.env, nil, filepath.Join(f.bin, "kubectl"), "-n", "fixture-credentials", "create", "secret", "generic", "claude-credentials", "--from-file=.credentials.json="+filepath.Join(f.source, ".credentials.json"))
	if err != nil {
		t.Fatal("negative-control Secret construction failed")
	}
	requests := f.requests(t)
	if len(requests) != 1 || !credentialContains12(string(requests[0].Prepared), credentialRefreshSentinel) {
		t.Fatal("inspector failed to detect refresh material in an actual prepared Secret")
	}
}

// The spy accepts arbitrary credential bytes like the real Secret API. It must
// not validate OAuth on the producer's behalf or make invalid-input tests pass.
const credentialKubectl12 = `#!/usr/bin/env python3
import base64, json, os, pathlib, sys
root = pathlib.Path(os.environ['CREDENTIAL_TEST_ROOT'])
args = sys.argv[1:]
verbs = {'get','create','apply','replace','delete','wait','cp','exec','logs'}
at = next((i for i,a in enumerate(args) if a in verbs), None)
if at is None: sys.exit('unexpected fixture kubectl operation')
cmd = args[at:]
verb = cmd[0]
body = sys.stdin.buffer.read().decode('utf-8', errors='replace') if verb in {'apply','replace','exec'} else ''
state_path = root/'secrets.json'
state = json.loads(state_path.read_text())
def record(obj=None):
    with (root/'requests.jsonl').open('a') as f:
        f.write(json.dumps({'args':args,'input':body,'prepared':obj})+'\n')
def save(): state_path.write_text(json.dumps(state))
def read_object():
    if '-f' in cmd and cmd[cmd.index('-f')+1] != '-':
        return json.loads(pathlib.Path(cmd[cmd.index('-f')+1]).read_text())
    return json.loads(body)
if verb == 'get' and len(cmd)>2 and cmd[1] == 'secret':
    record()
    if cmd[2] not in state: sys.exit(1)
    if any('jsonpath' in a for a in cmd): print(state[cmd[2]]['data'].get('.credentials.json',''), end='')
    else: print(json.dumps(state[cmd[2]]))
elif verb == 'delete' and len(cmd)>2 and cmd[1] == 'secret':
    record()
    state.pop(cmd[2], None); save()
elif verb == 'create' and len(cmd)>3 and cmd[1:3] == ['secret','generic']:
    data = {}
    specs = []
    for i,a in enumerate(cmd):
        if a.startswith('--from-file='): specs.append(a.split('=',1)[1])
        elif a == '--from-file': specs.append(cmd[i+1])
        elif a.startswith('--from-literal='):
            k,v=a.split('=',1)[1].split('=',1); data[k]=base64.b64encode(v.encode()).decode()
    for spec in specs:
        if '=' in spec: key,path=spec.split('=',1)
        else: path=spec; key=pathlib.Path(path).name
        p=pathlib.Path(path)
        if p.is_dir():
            for file in p.iterdir():
                if file.is_file(): data[file.name]=base64.b64encode(file.read_bytes()).decode()
        else: data[key]=base64.b64encode(p.read_bytes()).decode()
    obj={'apiVersion':'v1','kind':'Secret','metadata':{'name':cmd[3],'namespace':'fixture-credentials'},'data':data}
    record(obj)
    if (root/'fail-prepare').exists(): sys.exit('fixture Secret preparation failed')
    if any(a.startswith('--dry-run') for a in cmd): print(json.dumps(obj))
    else: state[cmd[3]]=obj; save(); print('fixture Secret created')
elif verb in {'apply','replace'} or (verb=='create' and '-f' in cmd):
    try: obj=read_object()
    except (ValueError, IndexError): record(); sys.exit('no valid object to apply')
    record(obj)
    if obj.get('kind')=='Secret': state[obj['metadata']['name']]=obj; save()
elif verb == 'get' and len(cmd)>1 and cmd[1] in {'pvc','persistentvolumeclaim'}:
    record(); sys.exit(1)
elif verb == 'get' and len(cmd)>1 and cmd[1]=='pod':
    record(); print('true',end='')
elif verb == 'exec':
    record()
    if 'test -d /city/.gc' in ' '.join(cmd): sys.exit(1)
elif verb == 'logs': record(); print('City started.')
elif verb in {'delete','wait','cp'}: record()
else: record(); sys.exit('unexpected fixture kubectl operation')
`
