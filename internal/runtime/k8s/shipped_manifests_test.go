package k8s

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/shellquote"
	"github.com/gastownhall/gascity/internal/testutil"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	yamlutil "k8s.io/apimachinery/pkg/util/yaml"
)

// This models only the namespace prerequisite of the documented -f sequence.
// Schema validation, admission, RBAC, image pulls and pod health still require
// the owned kind harness; a namespace-order pass cannot prove those boundaries.
func TestShippedK8sInstallCreatesNamespaceBeforeResources(t *testing.T) {
	example := readShippedK8sFile(t, "example-city.toml")
	for _, mode := range []struct{ name, start, end string }{
		{"local_controller", "# A)", "# B)"},
		{"in_cluster_controller", "# B)", "[workspace]"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			_, section, ok := strings.Cut(string(example), mode.start)
			if !ok {
				t.Fatalf("example lost deployment mode %q", mode.start)
			}
			section, _, _ = strings.Cut(section, mode.end)
			var objects []unstructured.Unstructured
			for _, line := range strings.Split(section, "\n") {
				idx := strings.Index(line, "kubectl apply ")
				if idx < 0 {
					continue
				}
				for _, command := range strings.Split(line[idx:], "&&") {
					argv := shellquote.Split(strings.TrimSpace(command))
					if len(argv) < 4 || argv[0] != "kubectl" || argv[1] != "apply" {
						t.Fatalf("unsupported documented apply command %q: extend the namespace-order oracle", command)
					}
					for i := 2; i < len(argv); i += 2 {
						if argv[i] != "-f" || i+1 >= len(argv) {
							t.Fatalf("unsupported documented apply arguments %q: extend the namespace-order oracle", command)
						}
						objects = append(objects, readShippedK8sApplyPath(t, argv[i+1])...)
					}
				}
			}
			if len(objects) == 0 {
				t.Fatal("no installation objects found in the documented command sequence")
			}
			for _, workload := range []string{"StatefulSet/dolt", "Deployment/mcp-mail", "CronJob/gc-event-cleanup"} {
				if !slices.ContainsFunc(objects, func(object unstructured.Unstructured) bool {
					return object.GetKind()+"/"+object.GetName() == workload && object.GetNamespace() != ""
				}) {
					t.Fatalf("documented install omits required namespaced workload %s", workload)
				}
			}
			namespaces := map[string]bool{}
			for _, pass := range []string{"empty_cluster", "repeat_apply"} {
				t.Run(pass, func(t *testing.T) {
					for _, object := range objects {
						if object.GetKind() == "Namespace" {
							namespaces[object.GetName()] = true
							continue
						}
						if ns := object.GetNamespace(); ns != "" && !namespaces[ns] {
							t.Errorf("documented apply reaches %s/%s before Namespace/%s; a clean install needs one successful pass", object.GetKind(), object.GetName(), ns)
						}
					}
				})
			}
		})
	}
}

func TestShippedMailHasVerifiableNumericNonRootIdentity(t *testing.T) {
	var deployment appsv1.Deployment
	decodeShippedK8sFile(t, "mcp-mail-deployment.yaml", &deployment)
	pod := deployment.Spec.Template.Spec
	container := shippedContainer(t, pod.Containers, "mcp-mail")
	var nonRoot *bool
	var uid *int64
	if pod.SecurityContext != nil {
		nonRoot, uid = pod.SecurityContext.RunAsNonRoot, pod.SecurityContext.RunAsUser
	}
	if container.SecurityContext != nil {
		if container.SecurityContext.RunAsNonRoot != nil {
			nonRoot = container.SecurityContext.RunAsNonRoot
		}
		if container.SecurityContext.RunAsUser != nil {
			uid = container.SecurityContext.RunAsUser
		}
	}
	if nonRoot == nil || !*nonRoot {
		t.Fatal("mail must retain effective runAsNonRoot enforcement")
	}
	if uid != nil {
		if *uid <= 0 {
			t.Fatalf("mail effective runAsUser = %d, want a positive numeric UID", *uid)
		}
		return
	}
	// Kubelet can verify a numeric image USER without a runAsUser override.
	// Named-user resolution and writable-volume ownership need the built image
	// in the live harness; guessing useradd's allocated UID here would hide it.
	var imageUser string
	for _, line := range strings.Split(string(readShippedK8sFile(t, "Dockerfile.mail")), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && strings.EqualFold(fields[0], "FROM") {
			imageUser = ""
		}
		if len(fields) == 2 && strings.EqualFold(fields[0], "USER") {
			imageUser = fields[1]
		}
	}
	numericUID, _, _ := strings.Cut(imageUser, ":")
	parsedUID, err := strconv.ParseInt(numericUID, 10, 64)
	if err != nil || parsedUID <= 0 {
		t.Fatalf("mail image USER %q has no verifiable positive numeric UID and the manifest supplies no runAsUser; kubelet rejects runAsNonRoot", imageUser)
	}
}

// The client double owns no server, sockets or credentials. A real shell runs
// the shipped init command and reaches the double only through a private PATH.
// The live harness separately proves Dolt's actual authentication and storage.
func TestShippedDoltInitAuthenticatesAndPropagatesFailure(t *testing.T) {
	var statefulSet appsv1.StatefulSet
	decodeShippedK8sFile(t, "dolt-statefulset.yaml", &statefulSet)
	init := shippedContainer(t, statefulSet.Spec.Template.Spec.InitContainers, "init-user")
	if len(init.Command) < 3 || (init.Command[0] != "sh" && init.Command[0] != "/bin/sh") || init.Command[1] != "-c" {
		t.Fatalf("extend the shell fixture for init command %q", init.Command)
	}
	for _, mode := range []string{"ready", "invalid_credentials", "unavailable", "grant_denied"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			bin, home, data := filepath.Join(dir, "bin"), filepath.Join(dir, "home"), filepath.Join(dir, "data")
			for _, path := range []string{bin, home, data} {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			log := filepath.Join(dir, "calls")
			for name, body := range map[string]string{
				"dolt":  shippedDoltClientDouble,
				"sleep": "#!/bin/sh\nexit 0\n",
				"seq":   "#!/bin/sh\n[ \"$#\" -eq 2 ] && [ \"$1\" -eq 1 ] && [ \"$2\" -le 30 ] || exit 2\ni=1\nwhile [ \"$i\" -le \"$2\" ]; do printf '%s\\n' \"$i\"; i=$((i + 1)); done\n",
			} {
				if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			env := []string{"PATH=" + bin, "HOME=" + home, "TMPDIR=" + dir, "MANIFEST_TEST_MODE=" + mode, "MANIFEST_TEST_LOG=" + log}
			for _, item := range init.Env {
				if item.Name == "HOME" {
					continue // /tmp in the container is this fixture's owned HOME.
				}
				if item.Name == "PATH" || item.Name == "TMPDIR" || strings.HasPrefix(item.Name, "MANIFEST_TEST_") {
					t.Fatalf("manifest env %q conflicts with owned fixture controls; map it safely before execution", item.Name)
				}
				if item.ValueFrom != nil {
					t.Fatalf("extend fixture with a synthetic value for init env %q; never read a live Secret", item.Name)
				}
				env = append(env, item.Name+"="+item.Value)
			}
			if mode == "invalid_credentials" || mode == "unavailable" {
				// Failure scenarios supply a synthetic configured password. The
				// default success case uses only the shipped authentication env.
				env = append(env, "DOLT_CLI_PASSWORD=fixture-password-never-print")
			}
			argv := append(append([]string{}, init.Command[1:]...), init.Args...)
			for i := range argv {
				argv[i] = strings.ReplaceAll(argv[i], "/var/lib/dolt", data)
			}
			// The server double exits immediately. Shadow shell's kill builtin
			// so the shipped cleanup never signals a stale/reused background PID.
			// Authentication, query order and the shell's exit status stay real.
			argv[1] = "kill() { return 0; }\n" + argv[1]
			ctx, cancel := context.WithTimeout(t.Context(), testutil.ExecRaceTimeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/bin/sh", argv...)
			cmd.Env, cmd.Dir = env, dir
			out, runErr := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("init exceeded its bounded deadline: %v", ctx.Err())
			}
			calls, err := os.ReadFile(log)
			if err != nil {
				t.Fatalf("init never reached the owned Dolt client: %v", err)
			}
			trace := string(calls)
			if strings.Contains(trace, "interactive") || bytes.Contains(out, []byte("Enter password")) {
				t.Errorf("Dolt init attempted interactive authentication; trace:\n%s", trace)
			}
			if bytes.Contains(out, []byte("fixture-password-never-print")) {
				t.Error("Dolt init printed the synthetic password")
			}
			if strings.Contains(trace, "wrong-target") {
				t.Errorf("init client did not address the temporary server at 127.0.0.1:3307:\n%s", trace)
			}
			attempts := strings.Count(trace, "probe-")
			if attempts == 0 || attempts > 30 {
				t.Errorf("readiness attempts = %d, want 1..30", attempts)
			}
			switch mode {
			case "ready":
				if runErr != nil {
					t.Errorf("authenticated init failed: %v; output: %s", runErr, out)
				}
				ready, grant := strings.Index(trace, "probe-ready"), strings.Index(trace, "grant")
				if ready < 0 || grant <= ready {
					t.Errorf("init must authenticate readiness before granting remote access:\n%s", trace)
				}
			case "grant_denied":
				if runErr == nil || !strings.Contains(trace, "probe-ready") || !strings.Contains(trace, "grant-denied") {
					t.Errorf("init must propagate a grant failure after authenticated readiness: err=%v; trace:\n%s", runErr, trace)
				}
			default:
				if runErr == nil {
					t.Errorf("%s was suppressed as successful init; trace:\n%s", mode, trace)
				}
				if strings.Contains(trace, "grant") {
					t.Errorf("init granted access after readiness failed:\n%s", trace)
				}
			}
		})
	}
}

const shippedDoltClientDouble = `#!/bin/sh
if [ "$1" = sql-server ]; then
  printf 'server\n' >> "$MANIFEST_TEST_LOG"
  # Real dolthub/dolt 2.6.0 reads DOLT_CLI_PASSWORD (even when empty) as a
  # client credential and refuses to start the server without a --user, so no
  # server ever listens. Clients then see connection-refused.
  if [ -n "${DOLT_CLI_PASSWORD+x}" ]; then
    printf 'server-rejected\n' >> "$MANIFEST_TEST_LOG"
    printf 'Failed to parse credentials: When a password is provided, a user must also be provided. Use the --user flag to provide a username\n' >&2
    : > "$MANIFEST_TEST_LOG.rejected"
    : > "$MANIFEST_TEST_LOG.started"
    exit 1
  fi
  : > "$MANIFEST_TEST_LOG.started"
  exit 0
fi
host= port= user=root query=
authenticated=${DOLT_CLI_PASSWORD+x}
password=${DOLT_CLI_PASSWORD-}
while [ "$#" -gt 0 ]; do
  case "$1" in
    --host=*) host=${1#*=} ;;
    --host) shift; host=$1 ;;
    --port=*) port=${1#*=} ;;
    --port) shift; port=$1 ;;
    --user=*) user=${1#*=} ;;
    --user|-u) shift; user=$1 ;;
    --password=*) authenticated=x; password=${1#*=} ;;
    --password|-p)
      if [ "$#" -lt 2 ]; then authenticated=;
      else shift; authenticated=x; password=$1; fi ;;
    -q|--query) shift; query=$1 ;;
  esac
  shift
done
if [ "$host:$port" != 127.0.0.1:3307 ]; then
  printf 'wrong-target\n' >> "$MANIFEST_TEST_LOG"
  exit 2
fi
case "$query" in
  *SELECT*1*) phase=probe ;;
  *CREATE*USER*|*GRANT*) phase=grant ;;
  *) printf 'unexpected-query\n' >> "$MANIFEST_TEST_LOG"; exit 3 ;;
esac
# The server double runs in the background: wait (bounded, builtins only) until
# it has decided whether it starts, then refuse every client of a rejected one.
n=0
while [ ! -e "$MANIFEST_TEST_LOG.started" ] && [ "$n" -lt 200000 ]; do n=$((n + 1)); done
if [ -e "$MANIFEST_TEST_LOG.rejected" ] || [ ! -e "$MANIFEST_TEST_LOG.started" ]; then
  printf '%s-refused\n' "$phase" >> "$MANIFEST_TEST_LOG"
  exit 1
fi
if [ -z "$authenticated" ]; then
  printf '%s-interactive\n' "$phase" >> "$MANIFEST_TEST_LOG"
  printf 'Enter password: ' >&2
  exit 4
fi
if [ "$MANIFEST_TEST_MODE" = unavailable ]; then
  printf '%s-unavailable\n' "$phase" >> "$MANIFEST_TEST_LOG"
  exit 5
fi
# The temporary server's authorized account is root with an empty password.
# Check what the client presents, so discarding a configured bad password
# cannot satisfy the negative case by substituting the valid empty password.
if [ "$user" != root ] || [ -n "$password" ]; then
  printf '%s-denied\n' "$phase" >> "$MANIFEST_TEST_LOG"
  exit 5
fi
if [ "$MANIFEST_TEST_MODE" = grant_denied ] && [ "$phase" = grant ]; then
  printf 'grant-denied\n' >> "$MANIFEST_TEST_LOG"
  exit 5
fi
printf '%s-ready\n' "$phase" >> "$MANIFEST_TEST_LOG"
`

// Registry availability and the cleanup image's actual kubectl/jq/runtime are
// deliberately checked by a fresh registry probe and a completed owned Job,
// not inferred from the spelling of an image tag in this manifest test.
func TestShippedCleanupJobRetainsNamespaceLocalPermissions(t *testing.T) {
	var cron batchv1.CronJob
	decodeShippedK8sFile(t, "event-cleanup-cronjob.yaml", &cron)
	job := cron.Spec.JobTemplate.Spec
	pod := job.Template.Spec
	if job.ActiveDeadlineSeconds == nil || *job.ActiveDeadlineSeconds <= 0 || pod.RestartPolicy != corev1.RestartPolicyNever {
		t.Fatal("cleanup Job must have a bounded deadline and Never restart policy")
	}
	container := shippedContainer(t, pod.Containers, "cleanup")
	if container.Image == "" {
		t.Fatal("cleanup image is empty")
	}
	objects := readShippedK8sApplyPath(t, "contrib/k8s/controller-rbac.yaml")
	var role rbacv1.Role
	var binding rbacv1.RoleBinding
	var foundAccount bool
	for _, object := range objects {
		if object.GetNamespace() != cron.Namespace {
			continue
		}
		switch object.GetKind() {
		case "ServiceAccount":
			foundAccount = foundAccount || object.GetName() == pod.ServiceAccountName
		case "Role":
			if object.GetName() == "gc-controller" {
				decodeShippedObject(t, object, &role)
			}
		case "RoleBinding":
			if object.GetName() == "gc-controller" {
				decodeShippedObject(t, object, &binding)
			}
		}
	}
	if !foundAccount || binding.RoleRef.Kind != "Role" || binding.RoleRef.Name != role.Name || role.Name == "" {
		t.Fatal("cleanup service account must retain its shipped namespace-local Role binding")
	}
	if !slices.ContainsFunc(binding.Subjects, func(subject rbacv1.Subject) bool {
		return subject.Kind == "ServiceAccount" && subject.Name == pod.ServiceAccountName && subject.Namespace == cron.Namespace
	}) {
		t.Fatalf("RoleBinding does not bind cleanup account %q in namespace %q", pod.ServiceAccountName, cron.Namespace)
	}
	for _, verb := range []string{"get", "list", "delete"} {
		if !slices.ContainsFunc(role.Rules, func(rule rbacv1.PolicyRule) bool {
			return slices.Contains(rule.APIGroups, "") && slices.Contains(rule.Resources, "configmaps") && slices.Contains(rule.Verbs, verb) && len(rule.ResourceNames) == 0
		}) {
			t.Errorf("cleanup Role lost unrestricted-by-name %q permission for core ConfigMaps", verb)
		}
	}
}

func readShippedK8sFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(controllerScriptPath(t))), "k8s", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func decodeShippedK8sFile(t *testing.T, name string, target any) {
	t.Helper()
	if err := yamlutil.NewYAMLOrJSONDecoder(bytes.NewReader(readShippedK8sFile(t, name)), 4096).Decode(target); err != nil {
		t.Fatalf("decode shipped %s: %v", name, err)
	}
}

func shippedContainer(t *testing.T, containers []corev1.Container, name string) corev1.Container {
	t.Helper()
	for _, container := range containers {
		if container.Name == name {
			return container
		}
	}
	t.Fatalf("shipped manifest lost container %q", name)
	return corev1.Container{}
}

func readShippedK8sApplyPath(t *testing.T, path string) []unstructured.Unstructured {
	t.Helper()
	if !strings.HasPrefix(filepath.ToSlash(filepath.Clean(path)), "contrib/k8s/") && filepath.Clean(path) != "contrib/k8s" {
		t.Fatalf("apply fixture only reads shipped contrib/k8s paths, got %q", path)
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(controllerScriptPath(t))))
	path = filepath.Join(root, path)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{path}
	if info.IsDir() {
		entries, err := os.ReadDir(path) // sorted by filename, as kubectl -f DIR.
		if err != nil {
			t.Fatal(err)
		}
		paths = nil
		for _, entry := range entries {
			if !entry.IsDir() && slices.Contains([]string{".json", ".yaml", ".yml"}, filepath.Ext(entry.Name())) {
				paths = append(paths, filepath.Join(path, entry.Name()))
			}
		}
	}
	var objects []unstructured.Unstructured
	for _, filename := range paths {
		content, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		decoder := yamlutil.NewYAMLOrJSONDecoder(bytes.NewReader(content), 4096)
		for {
			var object unstructured.Unstructured
			if err := decoder.Decode(&object); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatalf("decode %s: %v", filename, err)
			}
			if len(object.Object) != 0 {
				objects = append(objects, object)
			}
		}
	}
	return objects
}

func decodeShippedObject(t *testing.T, object unstructured.Unstructured, target any) {
	t.Helper()
	content, err := object.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(content, target); err != nil {
		t.Fatalf("decode %s/%s: %v", object.GetKind(), object.GetName(), err)
	}
}
