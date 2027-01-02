package k8s

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	kuberuntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes/scheme"

	"github.com/gastownhall/gascity/internal/bazeltest"
)

// TestChannelRBACAddsOnlyLaunchSecretWrites owns the provider's RBAC delta.
// The fixture is the complete manifest at the accepted core source b7e6746c.
func TestChannelRBACAddsOnlyLaunchSecretWrites(t *testing.T) {
	root := bazeltest.RepoRoot(t)
	before := channelRBACObjects(t, filepath.Join(root, "internal/runtime/k8s/testdata/channel-rbac-base.yaml"))
	after := channelRBACObjects(t, filepath.Join(root, "contrib/k8s/controller-rbac.yaml"))
	roles := 0
	for _, object := range before {
		if role, ok := object.(*rbacv1.Role); ok {
			roles++
			role.Rules = append(role.Rules, rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"create", "update", "delete"}})
		}
	}
	if roles != 1 {
		t.Fatalf("accepted baseline has %d namespaced Roles, want one", roles)
	}
	for _, objects := range [][]kuberuntime.Object{before, after} {
		for _, object := range objects {
			if role, ok := object.(*rbacv1.Role); ok {
				for i := range role.Rules {
					slices.Sort(role.Rules[i].Verbs)
				}
				slices.SortFunc(role.Rules, func(a, b rbacv1.PolicyRule) int {
					return strings.Compare(strings.Join(a.Resources, ","), strings.Join(b.Resources, ","))
				})
			}
		}
	}
	if !reflect.DeepEqual(after, before) {
		t.Fatal("controller RBAC must differ from accepted core only by namespaced secrets create/update/delete; retain pods/exec and every existing binding")
	}
}

func channelRBACObjects(t *testing.T, path string) []kuberuntime.Object {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reader := yaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(data)))
	var objects []kuberuntime.Object
	for {
		document, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		jsonData, err := yaml.ToJSON(document)
		if err != nil {
			t.Fatalf("decoding %s: %v", path, err)
		}
		if bytes.Equal(bytes.TrimSpace(jsonData), []byte("null")) {
			continue
		}
		object, _, err := scheme.Codecs.UniversalDeserializer().Decode(jsonData, nil, nil)
		if err != nil {
			t.Fatalf("decoding typed RBAC in %s: %v", path, err)
		}
		objects = append(objects, object)
	}
	return objects
}
