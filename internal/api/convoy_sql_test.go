package api

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	mysql "github.com/go-sql-driver/mysql"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
)

func TestResolveDoltConnectionUsesCanonicalExternalEndpoint(t *testing.T) {
	clearDoltAuthEnv(t)
	fs := fsys.OSFS{}
	city := t.TempDir()
	rig := filepath.Join(t.TempDir(), "frontend")

	mustWriteCanonicalConfig(t, fs, city, contract.ConfigState{
		IssuePrefix:    "gc",
		EndpointOrigin: contract.EndpointOriginCityCanonical,
		EndpointStatus: contract.EndpointStatusUnverified,
		DoltHost:       "db.example.com",
		DoltPort:       "3307",
		DoltUser:       "agent",
	})
	mustWriteCanonicalMetadata(t, fs, city, "hq")

	targetHost, targetPort, database, user, password, err := resolveDoltConnection(city, city)
	if err != nil {
		t.Fatalf("resolveDoltConnection(city) error = %v", err)
	}
	if targetHost != "db.example.com" || targetPort != 3307 || database != "hq" || user != "agent" || password != "" {
		t.Fatalf("city target = (%q, %d, %q, %q, %q)", targetHost, targetPort, database, user, password)
	}

	mustWriteCanonicalConfig(t, fs, rig, contract.ConfigState{
		IssuePrefix:    "fe",
		EndpointOrigin: contract.EndpointOriginExplicit,
		EndpointStatus: contract.EndpointStatusUnverified,
		DoltHost:       "rig-db.example.com",
		DoltPort:       "4406",
		DoltUser:       "rig-agent",
	})
	mustWriteCanonicalMetadata(t, fs, rig, "fe")

	targetHost, targetPort, database, user, password, err = resolveDoltConnection(city, rig)
	if err != nil {
		t.Fatalf("resolveDoltConnection(rig) error = %v", err)
	}
	if targetHost != "rig-db.example.com" || targetPort != 4406 || database != "fe" || user != "rig-agent" || password != "" {
		t.Fatalf("rig target = (%q, %d, %q, %q, %q)", targetHost, targetPort, database, user, password)
	}
}

func TestResolveDoltConnectionUsesInheritedCityEndpoint(t *testing.T) {
	clearDoltAuthEnv(t)
	fs := fsys.OSFS{}
	city := t.TempDir()
	rig := filepath.Join(t.TempDir(), "frontend")

	mustWriteCanonicalConfig(t, fs, city, contract.ConfigState{
		IssuePrefix:    "gc",
		EndpointOrigin: contract.EndpointOriginCityCanonical,
		EndpointStatus: contract.EndpointStatusVerified,
		DoltHost:       "db.example.com",
		DoltPort:       "3307",
		DoltUser:       "agent",
	})
	mustWriteCanonicalMetadata(t, fs, city, "hq")
	mustWriteCanonicalConfig(t, fs, rig, contract.ConfigState{
		IssuePrefix:    "fe",
		EndpointOrigin: contract.EndpointOriginInheritedCity,
		EndpointStatus: contract.EndpointStatusUnverified,
		DoltHost:       "db.example.com",
		DoltPort:       "3307",
		DoltUser:       "agent",
	})
	mustWriteCanonicalMetadata(t, fs, rig, "fe")

	targetHost, targetPort, database, user, password, err := resolveDoltConnection(city, rig)
	if err != nil {
		t.Fatalf("resolveDoltConnection(rig) error = %v", err)
	}
	if targetHost != "db.example.com" || targetPort != 3307 || database != "fe" || user != "agent" || password != "" {
		t.Fatalf("inherited rig target = (%q, %d, %q, %q, %q)", targetHost, targetPort, database, user, password)
	}
}

func TestResolveDoltConnectionInheritedRigUsesCityStorePassword(t *testing.T) {
	clearDoltAuthEnv(t)
	fs := fsys.OSFS{}
	city := t.TempDir()
	rig := filepath.Join(t.TempDir(), "frontend")

	mustWriteCanonicalConfig(t, fs, city, contract.ConfigState{
		IssuePrefix:    "gc",
		EndpointOrigin: contract.EndpointOriginCityCanonical,
		EndpointStatus: contract.EndpointStatusVerified,
		DoltHost:       "db.example.com",
		DoltPort:       "3307",
		DoltUser:       "agent",
	})
	mustWriteCanonicalMetadata(t, fs, city, "hq")
	mustWriteStorePassword(t, city, "city-secret")

	mustWriteCanonicalConfig(t, fs, rig, contract.ConfigState{
		IssuePrefix:    "fe",
		EndpointOrigin: contract.EndpointOriginInheritedCity,
		EndpointStatus: contract.EndpointStatusVerified,
		DoltHost:       "db.example.com",
		DoltPort:       "3307",
		DoltUser:       "agent",
	})
	mustWriteCanonicalMetadata(t, fs, rig, "fe")
	mustWriteStorePassword(t, rig, "rig-secret")

	host, port, database, user, password, err := resolveDoltConnection(city, rig)
	if err != nil {
		t.Fatalf("resolveDoltConnection(rig) error = %v", err)
	}
	if host != "db.example.com" || port != 3307 || database != "fe" || user != "agent" || password != "city-secret" {
		t.Fatalf("inherited rig target = (%q, %d, %q, %q, %q)", host, port, database, user, password)
	}
}

func TestResolveDoltConnectionExplicitRigUsesRigStorePassword(t *testing.T) {
	clearDoltAuthEnv(t)
	fs := fsys.OSFS{}
	city := t.TempDir()
	rig := filepath.Join(t.TempDir(), "frontend")

	mustWriteCanonicalConfig(t, fs, city, contract.ConfigState{
		IssuePrefix:    "gc",
		EndpointOrigin: contract.EndpointOriginCityCanonical,
		EndpointStatus: contract.EndpointStatusVerified,
		DoltHost:       "db.example.com",
		DoltPort:       "3307",
		DoltUser:       "city-agent",
	})
	mustWriteCanonicalMetadata(t, fs, city, "hq")
	mustWriteStorePassword(t, city, "city-secret")

	mustWriteCanonicalConfig(t, fs, rig, contract.ConfigState{
		IssuePrefix:    "fe",
		EndpointOrigin: contract.EndpointOriginExplicit,
		EndpointStatus: contract.EndpointStatusVerified,
		DoltHost:       "rig-db.example.com",
		DoltPort:       "4406",
		DoltUser:       "rig-agent",
	})
	mustWriteCanonicalMetadata(t, fs, rig, "fe")
	mustWriteStorePassword(t, rig, "rig-secret")

	host, port, database, user, password, err := resolveDoltConnection(city, rig)
	if err != nil {
		t.Fatalf("resolveDoltConnection(rig) error = %v", err)
	}
	if host != "rig-db.example.com" || port != 4406 || database != "fe" || user != "rig-agent" || password != "rig-secret" {
		t.Fatalf("explicit rig target = (%q, %d, %q, %q, %q)", host, port, database, user, password)
	}
}

func TestResolveDoltConnectionUsesCredentialsFileFallback(t *testing.T) {
	clearDoltAuthEnv(t)
	fs := fsys.OSFS{}
	city := t.TempDir()
	rig := filepath.Join(t.TempDir(), "frontend")

	mustWriteCanonicalConfig(t, fs, city, contract.ConfigState{
		IssuePrefix:    "gc",
		EndpointOrigin: contract.EndpointOriginCityCanonical,
		EndpointStatus: contract.EndpointStatusVerified,
		DoltHost:       "db.example.com",
		DoltPort:       "3307",
		DoltUser:       "agent",
	})
	mustWriteCanonicalMetadata(t, fs, city, "hq")
	mustWriteCanonicalConfig(t, fs, rig, contract.ConfigState{
		IssuePrefix:    "fe",
		EndpointOrigin: contract.EndpointOriginInheritedCity,
		EndpointStatus: contract.EndpointStatusVerified,
		DoltHost:       "db.example.com",
		DoltPort:       "3307",
		DoltUser:       "agent",
	})
	mustWriteCanonicalMetadata(t, fs, rig, "fe")
	credentialsPath := mustWriteCredentialsFile(t, "db.example.com", 3307, "credentials-secret")
	t.Setenv("BEADS_CREDENTIALS_FILE", credentialsPath)

	host, port, database, user, password, err := resolveDoltConnection(city, rig)
	if err != nil {
		t.Fatalf("resolveDoltConnection(rig) error = %v", err)
	}
	if host != "db.example.com" || port != 3307 || database != "fe" || user != "agent" || password != "credentials-secret" {
		t.Fatalf("credentials target = (%q, %d, %q, %q, %q)", host, port, database, user, password)
	}
}

func TestResolveDoltConnectionUsesManagedRuntimePort(t *testing.T) {
	clearDoltAuthEnv(t)
	fs := fsys.OSFS{}
	city := t.TempDir()
	mustWriteCanonicalConfig(t, fs, city, contract.ConfigState{
		IssuePrefix:    "gc",
		EndpointOrigin: contract.EndpointOriginManagedCity,
		EndpointStatus: contract.EndpointStatusVerified,
	})
	mustWriteCanonicalMetadata(t, fs, city, "hq")
	managedPort := mustWriteManagedRuntimeState(t, fs, city, 0)

	host, port, database, user, password, err := resolveDoltConnection(city, city)
	if err != nil {
		t.Fatalf("resolveDoltConnection() error = %v", err)
	}
	if host != "127.0.0.1" || port != managedPort || database != "hq" || user != "" || password != "" {
		t.Fatalf("managed target = (%q, %d, %q, %q, %q)", host, port, database, user, password)
	}
}

func TestResolveDoltConnectionRejectsInvalidCityExplicitOrigin(t *testing.T) {
	clearDoltAuthEnv(t)
	fs := fsys.OSFS{}
	city := t.TempDir()
	mustWriteCanonicalConfig(t, fs, city, contract.ConfigState{
		IssuePrefix:    "gc",
		EndpointOrigin: contract.EndpointOriginExplicit,
		EndpointStatus: contract.EndpointStatusVerified,
		DoltHost:       "db.example.com",
		DoltPort:       "3307",
	})
	mustWriteCanonicalMetadata(t, fs, city, "hq")

	if _, _, _, _, _, err := resolveDoltConnection(city, city); err == nil || !strings.Contains(err.Error(), "invalid for city scope") {
		t.Fatalf("resolveDoltConnection() error = %v, want city-scope origin rejection", err)
	}
}

func TestBuildDoltDSNUsesResolvedUserAndPassword(t *testing.T) {
	tests := []struct {
		name     string
		user     string
		password string
		want     string
	}{
		{name: "explicit user", user: "agent", want: "agent@tcp(db.example.com:3307)/hq?checkConnLiveness=false&parseTime=true&timeout=10s&maxAllowedPacket=0"},
		{name: "defaults to root", user: "", want: "root@tcp(db.example.com:3307)/hq?checkConnLiveness=false&parseTime=true&timeout=10s&maxAllowedPacket=0"},
		{name: "escapes password", user: "agent", password: "p@ss:word", want: "agent:p@ss:word@tcp(db.example.com:3307)/hq?checkConnLiveness=false&parseTime=true&timeout=10s&maxAllowedPacket=0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildDoltDSN(tt.user, tt.password, "db.example.com", 3307, "hq")
			if got != tt.want {
				t.Fatalf("buildDoltDSN() = %q, want %q", got, tt.want)
			}
			cfg, err := mysql.ParseDSN(got)
			if err != nil {
				t.Fatalf("ParseDSN(%q) error = %v", got, err)
			}
			if !cfg.AllowNativePasswords {
				t.Fatal("buildDoltDSN() disabled mysql native password authentication")
			}
		})
	}
}

func clearDoltAuthEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"GC_DOLT_USER", "GC_DOLT_PASSWORD", "BEADS_DOLT_PASSWORD", "BEADS_CREDENTIALS_FILE"} {
		t.Setenv(key, "")
	}
}

//nolint:unparam // helper keeps FS explicit in tests
func mustWriteCanonicalConfig(t *testing.T, fs fsys.FS, dir string, state contract.ConfigState) {
	t.Helper()
	if err := fs.MkdirAll(filepath.Join(dir, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := contract.EnsureCanonicalConfig(fs, filepath.Join(dir, ".beads", "config.yaml"), state); err != nil {
		t.Fatal(err)
	}
}

//nolint:unparam // helper keeps FS explicit in tests
func mustWriteCanonicalMetadata(t *testing.T, fs fsys.FS, dir, db string) {
	t.Helper()
	if _, err := contract.EnsureCanonicalMetadata(fs, filepath.Join(dir, ".beads", "metadata.json"), contract.MetadataState{
		Database:     "dolt",
		Backend:      "dolt",
		DoltMode:     "server",
		DoltDatabase: db,
	}); err != nil {
		t.Fatal(err)
	}
}

func mustWriteStorePassword(t *testing.T, dir, password string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".beads", ".env"), []byte("BEADS_DOLT_PASSWORD="+password+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func mustWriteCredentialsFile(t *testing.T, host string, port int, password string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "credentials")
	contents := "[" + host + ":" + strconv.Itoa(port) + "]\npassword=" + password + "\n"
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func mustWriteManagedRuntimeState(t *testing.T, fs fsys.FS, city string, port int) int {
	t.Helper()
	stateDir := filepath.Join(city, ".gc", "runtime", "packs", "dolt")
	if err := fs.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	addr := "127.0.0.1:0"
	if port > 0 {
		addr = net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	port = ln.Addr().(*net.TCPAddr).Port
	payload, err := json.Marshal(struct {
		Running bool   `json:"running"`
		PID     int    `json:"pid"`
		Port    int    `json:"port"`
		DataDir string `json:"data_dir"`
	}{
		Running: true,
		PID:     os.Getpid(),
		Port:    port,
		DataDir: filepath.Join(city, ".beads", "dolt"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "dolt-state.json"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	return port
}

// mustWriteProxiedLocalScope writes the files a bd-owned proxied-local scope
// carries after `gc init` / `gc rig add`: a config with no gc endpoint fields,
// metadata naming the proxied-server mode, and the provider sidecar with
// lifecycle fields only (no external upstream).
//
//nolint:unparam // helper keeps FS explicit in tests
func mustWriteProxiedLocalScope(t *testing.T, fs fsys.FS, dir, db string) {
	t.Helper()
	if err := fs.MkdirAll(filepath.Join(dir, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".beads", "config.yaml"), []byte("dolt:\n  shared-server: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := contract.EnsureCanonicalMetadata(fs, filepath.Join(dir, ".beads", "metadata.json"), contract.MetadataState{
		Database:     "dolt",
		Backend:      "dolt",
		DoltMode:     "proxied-server",
		DoltDatabase: db,
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".beads", "proxied_server_client_info.json"), []byte(`{"idle_timeout": 1800000000000}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// bd owns a proxied-local scope's proxy and Dolt, and gc does not dial it
// (engdocs/design/beads-proxied-local-default.md, "Native SQL over the
// proxy"), so the contract returns its target with no endpoint. That is "no
// SQL store here", not a probe failure.
func TestResolveDoltConnectionProxiedLocalScopeHasNoDirectEndpoint(t *testing.T) {
	t.Run("proxied-local", func(t *testing.T) {
		clearDoltAuthEnv(t)
		city := t.TempDir()
		mustWriteProxiedLocalScope(t, fsys.OSFS{}, city, "hq")

		_, _, _, _, _, err := resolveDoltConnection(city, city)
		if !errors.Is(err, errNoDirectSQLEndpoint) {
			t.Fatalf("resolveDoltConnection() error = %v, want errNoDirectSQLEndpoint", err)
		}
	})

	// A proxied scope with an external upstream carries its endpoint and is
	// dialed as before.
	t.Run("proxied-external-upstream", func(t *testing.T) {
		clearDoltAuthEnv(t)
		fs := fsys.OSFS{}
		city := t.TempDir()
		rig := filepath.Join(t.TempDir(), "frontend")
		mustWriteCanonicalConfig(t, fs, city, contract.ConfigState{
			IssuePrefix:    "gc",
			EndpointOrigin: contract.EndpointOriginCityCanonical,
			EndpointStatus: contract.EndpointStatusUnverified,
			DoltHost:       "db.example.com",
			DoltPort:       "3307",
			DoltUser:       "agent",
		})
		mustWriteProxiedMetadata(t, fs, city, "hq")
		mustWriteCanonicalConfig(t, fs, rig, contract.ConfigState{
			IssuePrefix:    "fe",
			EndpointOrigin: contract.EndpointOriginExplicit,
			EndpointStatus: contract.EndpointStatusUnverified,
			DoltHost:       "rig-db.example.com",
			DoltPort:       "4406",
			DoltUser:       "rig-agent",
		})
		mustWriteProxiedMetadata(t, fs, rig, "fe")

		host, port, _, _, _, err := resolveDoltConnection(city, city)
		if errors.Is(err, errNoDirectSQLEndpoint) || err != nil {
			t.Fatalf("resolveDoltConnection(city) error = %v, want the external upstream", err)
		}
		if host != "db.example.com" || port != 3307 {
			t.Fatalf("city target = (%q, %d), want (db.example.com, 3307)", host, port)
		}
		host, port, _, _, _, err = resolveDoltConnection(city, rig)
		if errors.Is(err, errNoDirectSQLEndpoint) || err != nil {
			t.Fatalf("resolveDoltConnection(rig) error = %v, want the external upstream", err)
		}
		if host != "rig-db.example.com" || port != 4406 {
			t.Fatalf("rig target = (%q, %d), want (rig-db.example.com, 4406)", host, port)
		}
	})
}

// mustWriteProxiedMetadata writes metadata naming the proxied-server mode.
func mustWriteProxiedMetadata(t *testing.T, fs fsys.FS, dir, db string) {
	t.Helper()
	if _, err := contract.EnsureCanonicalMetadata(fs, filepath.Join(dir, ".beads", "metadata.json"), contract.MetadataState{
		Database:     "dolt",
		Backend:      "dolt",
		DoltMode:     "proxied-server",
		DoltDatabase: db,
	}); err != nil {
		t.Fatal(err)
	}
}

// A city whose every scope is proxied-local has no SQL workflow store, so the
// fast path reports the quiet errNoSQLWorkflowStores and the store scan runs
// without logging a fallback on every fetch.
func TestTryFullWorkflowSQLTreatsProxiedLocalScopesAsNoSQLStores(t *testing.T) {
	clearDoltAuthEnv(t)
	state := newFakeState(t)
	rigDir := t.TempDir()
	state.cfg.Rigs = []config.Rig{{Name: "myrig", Path: rigDir, Prefix: "mr"}}
	mustWriteProxiedLocalScope(t, fsys.OSFS{}, state.cityPath, "hq")
	mustWriteProxiedLocalScope(t, fsys.OSFS{}, rigDir, "mr")
	srv := New(state)

	_, err := srv.tryFullWorkflowSQL("nodashid", "", "", 0)
	if !errors.Is(err, errNoSQLWorkflowStores) {
		t.Fatalf("tryFullWorkflowSQL() error = %v, want errNoSQLWorkflowStores", err)
	}
	_, err = srv.tryFullWorkflowSQL("mr-1", "rig", "myrig", 0)
	if !errors.Is(err, errNoSQLWorkflowStores) {
		t.Fatalf("scoped tryFullWorkflowSQL() error = %v, want errNoSQLWorkflowStores", err)
	}
}

// Skipping a proxied-local scope must not hide a real failure on a scope that
// does carry a direct endpoint: with one such scope failing to resolve, the
// fast path reports that failure, not errNoSQLWorkflowStores.
func TestTryFullWorkflowSQLSurfacesDirectEndpointFailureBesideProxiedLocal(t *testing.T) {
	clearDoltAuthEnv(t)
	fs := fsys.OSFS{}
	state := newFakeState(t)
	rigDir := t.TempDir()
	state.cfg.Rigs = []config.Rig{{Name: "myrig", Path: rigDir, Prefix: "mr"}}
	mustWriteProxiedLocalScope(t, fs, rigDir, "mr")
	mustWriteCanonicalConfig(t, fs, state.cityPath, contract.ConfigState{
		IssuePrefix:    "gc",
		EndpointOrigin: contract.EndpointOriginCityCanonical,
		EndpointStatus: contract.EndpointStatusUnverified,
		DoltHost:       "db.example.com",
		DoltPort:       "not-a-port",
		DoltUser:       "agent",
	})
	mustWriteCanonicalMetadata(t, fs, state.cityPath, "hq")
	srv := New(state)

	_, err := srv.tryFullWorkflowSQL("nodashid", "", "", 0)
	if err == nil || errors.Is(err, errNoSQLWorkflowStores) {
		t.Fatalf("tryFullWorkflowSQL() error = %v, want the city scope's resolve failure", err)
	}
	if !strings.Contains(err.Error(), "resolve dolt connection") {
		t.Fatalf("tryFullWorkflowSQL() error = %v, want a resolve dolt connection error", err)
	}
}

// The SQL fast path picks its root the way the store sweep does
// (selectWorkflowRootMatch), then finds the store that holds it by root id and
// store ref together. One workflow id can live in two stores, so the lookup
// must hand back the store of the match the selection chose, not the first
// store that holds that id.
func TestSelectWorkflowSQLMatchReturnsTheStoreOfTheSelectedRoot(t *testing.T) {
	alpha := workflowSQLStoreCandidate{
		info: workflowStoreInfo{ref: "rig:alpha", scopeKind: "rig", scopeRef: "alpha"},
		path: "/stores/alpha",
	}
	beta := workflowSQLStoreCandidate{
		info: workflowStoreInfo{ref: "rig:beta", scopeKind: "rig", scopeRef: "beta"},
		path: "/stores/beta",
	}
	matches := []workflowSQLRootMatch{
		{candidate: alpha, root: beads.Bead{ID: "wf-1"}},
		{candidate: beta, root: beads.Bead{ID: "wf-1"}},
	}

	root, chosen, err := selectWorkflowSQLMatch(matches, "", "", "hq")
	if err != nil {
		t.Fatalf("selectWorkflowSQLMatch(no requested scope) error = %v", err)
	}
	if root.ID != "wf-1" || chosen.info.ref != "rig:alpha" || chosen.path != "/stores/alpha" {
		t.Fatalf("no requested scope picked root %q in store %q (%s), want wf-1 in the first match rig:alpha", root.ID, chosen.info.ref, chosen.path)
	}

	root, chosen, err = selectWorkflowSQLMatch(matches, "rig", "beta", "hq")
	if err != nil {
		t.Fatalf("selectWorkflowSQLMatch(rig:beta) error = %v", err)
	}
	if root.ID != "wf-1" || chosen.info.ref != "rig:beta" || chosen.path != "/stores/beta" {
		t.Fatalf("requested rig:beta picked root %q in store %q (%s), want wf-1 in rig:beta at /stores/beta", root.ID, chosen.info.ref, chosen.path)
	}
}

// When selection cannot pick a root, the fast path refuses: a requested
// scope that matches none of the stores holding the root, or no matches at
// all. (With no requested scope, selection takes the first match; see the
// test above.) The caller then falls back to the store sweep rather than
// serving a guess.
func TestSelectWorkflowSQLMatchRefusesWhatSelectionCannotPick(t *testing.T) {
	alpha := workflowSQLStoreCandidate{info: workflowStoreInfo{ref: "rig:alpha", scopeKind: "rig", scopeRef: "alpha"}, path: "/stores/alpha"}
	beta := workflowSQLStoreCandidate{info: workflowStoreInfo{ref: "rig:beta", scopeKind: "rig", scopeRef: "beta"}, path: "/stores/beta"}
	twoStores := []workflowSQLRootMatch{
		{candidate: alpha, root: beads.Bead{ID: "wf-1"}},
		{candidate: beta, root: beads.Bead{ID: "wf-1"}},
	}

	for _, tc := range []struct {
		name    string
		matches []workflowSQLRootMatch
		kind    string
		ref     string
	}{
		{name: "requested scope matches neither store", matches: twoStores, kind: "rig", ref: "gamma"},
		{name: "no matches"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := selectWorkflowSQLMatch(tc.matches, tc.kind, tc.ref, "hq")
			if err == nil || !strings.Contains(err.Error(), "sql root match selection failed") {
				t.Fatalf("selectWorkflowSQLMatch() error = %v, want sql root match selection failed", err)
			}
		})
	}
}

// The SQL fast path's answer names the one store it read: root provenance,
// scope, the beads, and the physical dependency edges among them. A snapshot
// index is stamped as both the version and the event sequence.
func TestWorkflowSQLSnapshotResponseNamesTheStoreItReadAndTheSnapshotIndex(t *testing.T) {
	info := workflowStoreInfo{ref: "rig:alpha", scopeKind: "rig", scopeRef: "alpha"}
	root := beads.Bead{ID: "wf-1", Title: "root", Metadata: map[string]string{beadmeta.WorkflowIDMetadataKey: "wf-logical"}}
	child := beads.Bead{ID: "wf-1.1", Title: "child"}
	workflowBeads := []beads.Bead{root, child}
	beadIndex := map[string]beads.Bead{root.ID: root, child.ID: child}
	depMap := map[string][]beads.Dep{
		child.ID: {
			{IssueID: child.ID, DependsOnID: root.ID, Type: "blocks"},
			{IssueID: child.ID, DependsOnID: "elsewhere-1", Type: "blocks"},
		},
	}

	got := workflowSQLSnapshotResponse(root, workflowBeads, beadIndex, depMap, info, "", "", 0)
	if got.WorkflowID != "wf-logical" || got.RootBeadID != "wf-1" {
		t.Fatalf("workflow id = %q, root = %q, want the stamped workflow id wf-logical and root wf-1", got.WorkflowID, got.RootBeadID)
	}
	if got.RootStoreRef != "rig:alpha" || got.ResolvedRootStore != "rig:alpha" || len(got.StoresScanned) != 1 || got.StoresScanned[0] != "rig:alpha" {
		t.Fatalf("provenance = root %q, resolved %q, scanned %v, want the one store rig:alpha", got.RootStoreRef, got.ResolvedRootStore, got.StoresScanned)
	}
	if got.ScopeKind != "rig" || got.ScopeRef != "alpha" {
		t.Fatalf("scope = (%q, %q), want the store's scope (rig, alpha)", got.ScopeKind, got.ScopeRef)
	}
	if len(got.Beads) != 2 || got.Beads[0].ID != "wf-1" || got.Beads[1].ID != "wf-1.1" {
		t.Fatalf("beads = %+v, want wf-1 then wf-1.1 in the order read", got.Beads)
	}
	wantDep := workflowDepResponse{From: "wf-1", To: "wf-1.1", Kind: "blocks"}
	if len(got.Deps) != 1 || got.Deps[0] != wantDep {
		t.Fatalf("deps = %+v, want only the physical edge inside the workflow, %+v", got.Deps, wantDep)
	}
	if got.Partial {
		t.Fatal("partial = true, want false: every dep read came from the prefetched rows")
	}
	if got.LogicalNodes == nil || len(got.LogicalNodes) != 0 || got.LogicalEdges == nil || len(got.LogicalEdges) != 0 || got.ScopeGroups == nil || len(got.ScopeGroups) != 0 {
		t.Fatalf("logical nodes/edges/scope groups = %v / %v / %v, want empty non-nil slices", got.LogicalNodes, got.LogicalEdges, got.ScopeGroups)
	}
	if got.SnapshotVersion != 0 || got.SnapshotEventSeq != nil {
		t.Fatalf("snapshot version = %d, event seq set = %t, want 0 and unset without a snapshot index", got.SnapshotVersion, got.SnapshotEventSeq != nil)
	}

	got = workflowSQLSnapshotResponse(root, workflowBeads, beadIndex, depMap, info, "", "", 42)
	if got.SnapshotVersion != 42 || got.SnapshotEventSeq == nil || *got.SnapshotEventSeq != 42 {
		t.Fatalf("snapshot version = %d, event seq set = %t, want 42 for both", got.SnapshotVersion, got.SnapshotEventSeq != nil)
	}
}
