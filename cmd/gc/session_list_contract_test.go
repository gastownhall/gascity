package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/session"
)

// These tests pin the `gc session list --json` contract: every route prints
// one shape (schemas/session/list/result.schema.json). A read the API served
// adds the optional _cache_age_s and the per-row running, reason, last_output
// and program_status fields; a local read omits them.

// sessionListRendering classifies a decoded `gc session list --json` payload.
// Both renderings carry filters and summary; the API one is identified by
// _cache_age_s. A payload missing filters or summary is a contract violation.
func sessionListRendering(t *testing.T, payload map[string]any) string {
	t.Helper()
	_, hasAge := payload["_cache_age_s"]
	_, hasFilters := payload["filters"]
	_, hasSummary := payload["summary"]
	if !hasFilters || !hasSummary {
		t.Fatalf("payload lacks filters or summary (filters=%v summary=%v): %v", hasFilters, hasSummary, payload)
	}
	if hasAge {
		return "api"
	}
	return "local"
}

// sessionListRows returns the decoded rows of payload, failing when sessions is
// absent, null, or not an array (an empty list must render as []).
func sessionListRows(t *testing.T, payload map[string]any) []map[string]any {
	t.Helper()
	raw, ok := payload["sessions"].([]any)
	if !ok {
		t.Fatalf("sessions = %#v, want an array ([] when empty)", payload["sessions"])
	}
	rows := make([]map[string]any, len(raw))
	for i, r := range raw {
		row, ok := r.(map[string]any)
		if !ok {
			t.Fatalf("sessions[%d] = %#v, want an object", i, r)
		}
		rows[i] = row
	}
	return rows
}

// assertSessionListRendering checks the per-rendering invariants of a
// validated payload.
func assertSessionListRendering(t *testing.T, payload map[string]any, want string, wantEmpty bool) {
	t.Helper()
	if got := sessionListRendering(t, payload); got != want {
		t.Fatalf("rendering = %s, want %s: %v", got, want, payload)
	}
	rows := sessionListRows(t, payload)
	if wantEmpty && len(rows) != 0 {
		t.Fatalf("sessions = %v, want empty", rows)
	}
	if !wantEmpty && len(rows) == 0 {
		t.Fatalf("sessions is empty, want the seeded session")
	}
	if payload["schema_version"] != "1" {
		t.Fatalf("schema_version = %#v, want \"1\"", payload["schema_version"])
	}
	if payload["ok"] != true {
		t.Fatalf("ok = %#v, want true", payload["ok"])
	}
	summary, _ := payload["summary"].(map[string]any)
	if total, _ := summary["total"].(float64); int(total) != len(rows) {
		t.Fatalf("summary.total = %v, want len(sessions) = %d", summary["total"], len(rows))
	}
	for i, row := range rows {
		if _, ok := row["pool_managed"].(bool); !ok {
			t.Fatalf("sessions[%d].pool_managed = %#v, want an explicit boolean from a current local/API source", i, row["pool_managed"])
		}
		if _, ok := row["closed"].(bool); !ok {
			t.Fatalf("sessions[%d].closed = %#v, want a boolean", i, row["closed"])
		}
		if _, ok := row["last_active"].(string); !ok {
			t.Fatalf("sessions[%d].last_active = %#v, want a string", i, row["last_active"])
		}
	}
	switch want {
	case "api":
		if _, ok := payload["_cache_age_s"].(float64); !ok {
			t.Fatalf("_cache_age_s = %#v, want a number", payload["_cache_age_s"])
		}
		for i, row := range rows {
			if _, ok := row["running"].(bool); !ok {
				t.Fatalf("sessions[%d].running = %#v, want a boolean", i, row["running"])
			}
		}
	case "local":
		for i, row := range rows {
			for _, key := range []string{"running", "reason", "program_status"} {
				if _, ok := row[key]; ok {
					t.Fatalf("sessions[%d] carries API-only %s on a local read: %v", i, key, row)
				}
			}
		}
	}
}

// TestSessionListJSONRouteConformance runs the real `gc session list --json`
// command through each route the ladder can take and checks that every route
// prints the one shape, plus the API-only fields exactly when the API served
// the read, that each payload validates against the schema, and that the
// route audit line names the route taken. The decision
// table itself is TestSessionListAPIClientRouting's; this test pins what each
// decision prints.
func TestSessionListJSONRouteConformance(t *testing.T) {
	h := newContractHarness(t)
	h.createAgentSession(t, "route conformance")

	// A second city with an [api] port and an empty store: the [api]-port rows
	// read their API data from the harness and their local data from here.
	apiCity := t.TempDir()
	if err := bootstrapScopedFileProviderCityFS(fsys.OSFS{}, apiCity); err != nil {
		t.Fatal(err)
	}
	writeSchema2RigCity(t, apiCity, contractCityName,
		"[workspace]\n\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"fake\"\n\n[api]\nport = 9443\n", "")

	// The supervisor-managed client reaches the harness's real SupervisorMux
	// over the in-process transport.
	supervisorClient := api.NewCityScopedClientWithHTTPClient("http://contract.invalid", contractCityName,
		&http.Client{Transport: h.transport})
	// The standalone client is built from the [api] port and carries no
	// transport seam, so point the default transport at the same mux.
	origTransport := http.DefaultTransport
	http.DefaultTransport = h.transport
	origIdentity, origSup, origGrants := apiRouteControllerIdentityHook, apiRouteSupervisorClientHook, apiRouteSupervisorGrantsHook
	t.Cleanup(func() {
		http.DefaultTransport = origTransport
		apiRouteControllerIdentityHook = origIdentity
		apiRouteSupervisorClientHook = origSup
		apiRouteSupervisorGrantsHook = origGrants
	})

	const (
		toAPI   = "route=api"
		noMatch = "--template=no-such-template"
	)
	cases := []struct {
		name        string
		city        string
		escapeHatch bool
		pid         int
		mode        controllerHostingMode
		supervisor  bool // the supervisor client resolves to supervisorClient; on the escape-hatch rows it proves the route, not a nil client, kept the read off the API
		grants      bool
		args        []string
		rendering   string
		empty       bool
		route       string
	}{
		{name: "supervisor-hosted", city: h.cityPath, supervisor: true, pid: 4242, mode: controllerHostingSupervisor, rendering: "api", route: toAPI},
		{name: "supervisor-hosted-requiring-grants", city: h.cityPath, pid: 4242, mode: controllerHostingSupervisor, grants: true, rendering: "local", route: "route=fallback reason=grant-required"},
		{name: "supervisor-hosted-with-api-port", city: apiCity, supervisor: true, pid: 4242, mode: controllerHostingSupervisor, rendering: "api", route: toAPI},
		{name: "supervisor-hosted-supervisor-unavailable", city: h.cityPath, pid: 4242, mode: controllerHostingSupervisor, rendering: "local", route: "route=fallback reason=controller-down"},
		{name: "standalone-with-api-port", city: apiCity, pid: 4242, mode: controllerHostingStandalone, rendering: "api", route: toAPI},
		{name: "unknown-hosting-with-api-port", city: apiCity, pid: 4242, mode: controllerHostingUnknown, rendering: "api", route: toAPI},
		{name: "no-controller-supervisor-reachable", city: h.cityPath, supervisor: true, rendering: "api", route: toAPI},
		{name: "no-controller-supervisor-unreachable", city: h.cityPath, rendering: "local", route: "route=fallback reason=controller-down"},
		{name: "escape-hatch", city: h.cityPath, escapeHatch: true, supervisor: true, pid: 4242, mode: controllerHostingSupervisor, rendering: "local", route: "route=fallback reason=escape-hatch"},
		{name: "api-empty-list", city: h.cityPath, supervisor: true, args: []string{noMatch}, rendering: "api", empty: true, route: toAPI},
		{name: "local-empty-list", city: h.cityPath, escapeHatch: true, supervisor: true, pid: 4242, mode: controllerHostingSupervisor, args: []string{noMatch}, rendering: "local", empty: true, route: "route=fallback reason=escape-hatch"},
		{name: "supervisor-hosted-closed-history", city: h.cityPath, supervisor: true, pid: 4242, mode: controllerHostingSupervisor, args: []string{"--state=all"}, rendering: "local", route: "route=fallback reason=" + sessionListClosedHistoryReason},
		{name: "standalone-with-api-port-closed-history", city: apiCity, pid: 4242, mode: controllerHostingStandalone, args: []string{"--state=closed"}, rendering: "local", empty: true, route: "route=fallback reason=" + sessionListClosedHistoryReason},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_DEBUG", "1")
			t.Setenv("GC_NO_API", "")
			if tc.escapeHatch {
				t.Setenv("GC_NO_API", "1")
			}
			apiRouteControllerIdentityHook = func(string) controllerIdentityReply {
				if tc.escapeHatch {
					t.Errorf("controller identity probed under the GC_NO_API escape hatch")
				}
				return controllerIdentityReply{PID: tc.pid, HostingMode: tc.mode}
			}
			apiRouteSupervisorClientHook = func(string) *api.Client {
				if tc.supervisor {
					return supervisorClient
				}
				return nil
			}
			apiRouteSupervisorGrantsHook = func() bool { return tc.grants }

			args := append([]string{"--city", tc.city, "session", "list", "--json"}, tc.args...)
			var stdout, stderr bytes.Buffer
			if code := run(args, &stdout, &stderr); code != 0 {
				t.Fatalf("run(%v) = %d, stderr:\n%s", args, code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.route) {
				t.Fatalf("stderr = %q, want the route audit line to contain %q", stderr.String(), tc.route)
			}
			// Every route prints one single-line JSON document validated against
			// the one schema.
			validateJSONAgainstBuiltinSchema(t, []string{"session", "list"}, stdout.Bytes())
			var payload map[string]any
			if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
				t.Fatalf("stdout is not one JSON document: %v\n%s", err, stdout.String())
			}
			assertSessionListRendering(t, payload, tc.rendering, tc.empty)
		})
	}
}

// TestSessionListJSONPoolMembership pins per-session membership rather than
// the template's capacity or an alias/name suffix. The canonical singleton
// has no slot; older session rows may carry only one of the other markers.
func TestSessionListJSONPoolMembership(t *testing.T) {
	for _, tc := range []struct {
		name string
		info session.Info
		want bool
	}{
		{name: "pool flag without slot", info: session.Info{PoolManaged: true}, want: true},
		{name: "legacy slot only", info: session.Info{PoolSlot: "1"}, want: true},
		{name: "ephemeral origin only", info: session.Info{SessionOrigin: "ephemeral"}, want: true},
		{name: "named same template", info: session.Info{SessionOrigin: "named", ConfiguredNamedSession: true}},
		{name: "manual same template", info: session.Info{SessionOrigin: "manual"}},
		{name: "unmarked same template", info: session.Info{}},
		{name: "closed pool history", info: session.Info{PoolManaged: true, Closed: true}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.info.ID, tc.info.Template, tc.info.SessionName = "gc-member", "worker", "worker"
			data, err := json.Marshal(sessionListJSONRows([]session.Info{tc.info})[0])
			if err != nil {
				t.Fatal(err)
			}
			var row map[string]any
			if err := json.Unmarshal(data, &row); err != nil {
				t.Fatal(err)
			}
			got, known := row["pool_managed"].(bool)
			if !known || got != tc.want {
				t.Errorf("pool_managed = %#v, want explicit %v for %s", row["pool_managed"], tc.want, tc.name)
			}
		})
	}
}

// TestSessionListJSONCollapsedSingletonPoolMembership uses the persisted shape
// left by named-session takeover: origin=named and no raw pool flag, while the
// pool-born runtime identity remains. A genuinely named peer stays excluded.
func TestSessionListJSONCollapsedSingletonPoolMembership(t *testing.T) {
	clearGCEnv(t)
	clearInheritedCityRoutingEnv(t)
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_NO_API", "1")
	city := t.TempDir()
	if err := bootstrapScopedFileProviderCityFS(fsys.OSFS{}, city); err != nil {
		t.Fatal(err)
	}
	writeSchema2RigCity(t, city, "membership", `[workspace]

[beads]
provider = "file"

[session]
provider = "fake"

[[agent]]
name = "worker"
start_command = "true"
max_active_sessions = 1

[[named_session]]
template = "worker"
mode = "on_demand"
`, "")
	store, err := openCityStoreAt(city)
	if err != nil {
		t.Fatal(err)
	}
	front := session.NewStore(beads.SessionStore{Store: store})
	want := map[string]bool{}
	for _, pooled := range []bool{true, false} {
		info, err := front.CreateSessionInfo(session.CreateSpec{AgentName: "worker", Metadata: map[string]string{
			"template": "worker", "session_name": "worker", "state": "asleep", "session_origin": "named", "configured_named_session": "true", "configured_named_identity": "worker",
		}})
		if err != nil {
			t.Fatal(err)
		}
		if pooled {
			if err := front.SetMarker(info.ID, "session_name", PoolSessionName("worker", info.ID)); err != nil {
				t.Fatal(err)
			}
		}
		want[info.ID] = pooled
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"--city", city, "session", "list", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("session list = %d: %s", code, errOut.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	rows := sessionListRows(t, payload)
	if len(rows) != len(want) {
		t.Fatalf("sessions = %v, want both singleton records", rows)
	}
	for _, row := range rows {
		id, _ := row["id"].(string)
		member, exists := want[id]
		got, known := row["pool_managed"].(bool)
		if !exists || !known || got != member {
			t.Errorf("session %q pool_managed = %#v, want %v (known record=%v)", id, row["pool_managed"], member, exists)
		}
	}
}

// TestSessionListJSONPoolMembershipFromAPI drives the command through normal
// API routing and client decoding. Missing data from an older server stays
// unknown even when its config-derived grouping says "pool".
func TestSessionListJSONPoolMembershipFromAPI(t *testing.T) {
	clearGCEnv(t)
	clearInheritedCityRoutingEnv(t)
	t.Setenv("GC_NO_API", "")
	t.Setenv("GC_DEBUG", "1")
	city := writeCityTOMLForRoute(t, t.TempDir(), "[workspace]\nname = \"membership\"\n")
	origIdentity, origSup, origGrants := apiRouteControllerIdentityHook, apiRouteSupervisorClientHook, apiRouteSupervisorGrantsHook
	t.Cleanup(func() {
		apiRouteControllerIdentityHook, apiRouteSupervisorClientHook, apiRouteSupervisorGrantsHook = origIdentity, origSup, origGrants
	})
	apiRouteControllerIdentityHook = func(string) controllerIdentityReply {
		return controllerIdentityReply{PID: 4242, HostingMode: controllerHostingSupervisor}
	}
	apiRouteSupervisorGrantsHook = func() bool { return false }
	for _, tc := range []struct {
		name   string
		signal string
		want   *bool
	}{
		{name: "pool member", signal: `,"pool_managed":true`, want: boolPtr(true)},
		{name: "named member of pool template", signal: `,"pool_managed":false`, want: boolPtr(false)},
		{name: "older server unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			client := api.NewCityScopedClientWithHTTPClient("http://membership.invalid", "membership", &http.Client{
				Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					requests++
					if req.Method != http.MethodGet || req.URL.Path != "/v0/city/membership/sessions" {
						t.Errorf("unexpected API request: %s %s", req.Method, req.URL)
					}
					// A server fixture intentionally includes the old grouping
					// fields on all rows; neither establishes member origin.
					body := `{"items":[{"id":"gc-member","template":"worker","state":"asleep","title":"member","provider":"fake","agent_name":"worker","session_name":"worker","created_at":"2026-11-06T00:00:00Z","attached":false,"running":false,"pool":"worker","agent_kind":"pool"` + tc.signal + `}],"total":1}`
					return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
				}),
			})
			apiRouteSupervisorClientHook = func(string) *api.Client { return client }
			var out, errOut bytes.Buffer
			if code := run([]string{"--city", city, "session", "list", "--json"}, &out, &errOut); code != 0 {
				t.Fatalf("session list = %d: %s", code, errOut.String())
			}
			if requests != 1 || !strings.Contains(errOut.String(), "route=api") {
				t.Fatalf("API route was bypassed: requests=%d stderr=%s", requests, errOut.String())
			}
			var payload map[string]any
			if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			rows := sessionListRows(t, payload)
			if len(rows) != 1 {
				t.Fatalf("sessions = %v, want server's one row", rows)
			}
			if tc.want == nil {
				if got := rows[0]["pool_managed"]; got != nil {
					t.Errorf("older server's unknown pool_managed = %#v, want absent/null", got)
				}
			} else if got, known := rows[0]["pool_managed"].(bool); !known || got != *tc.want {
				t.Errorf("pool_managed = %#v, want server's explicit %v", rows[0]["pool_managed"], *tc.want)
			}
		})
	}
}

// fillAllFields sets every exported field of the struct v points to a non-zero
// value derived from its JSON name, and fails when a field type is not
// supported, so a new field cannot silently stay empty in the sync test.
func fillAllFields(t *testing.T, v any) {
	t.Helper()
	rv := reflect.ValueOf(v).Elem()
	stamp := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	for i := 0; i < rv.NumField(); i++ {
		f := rv.Field(i)
		name := rv.Type().Field(i).Name
		tag, _, _ := strings.Cut(rv.Type().Field(i).Tag.Get("json"), ",")
		switch {
		case f.Kind() == reflect.String:
			f.SetString("x-" + tag)
		case f.Kind() == reflect.Bool:
			f.SetBool(true)
		case f.Type() == reflect.TypeOf((*bool)(nil)):
			yes := true
			f.Set(reflect.ValueOf(&yes))
		case f.Type() == reflect.TypeOf(time.Time{}):
			f.Set(reflect.ValueOf(stamp))
		case f.Type() == reflect.TypeOf([]string(nil)):
			f.Set(reflect.ValueOf([]string{"x-" + tag}))
		case f.Type() == reflect.TypeOf((*time.Time)(nil)):
			f.Set(reflect.ValueOf(&stamp))
		case f.Type() == reflect.TypeOf((*api.SessionProgramStatus)(nil)):
			progress := 40
			f.Set(reflect.ValueOf(&api.SessionProgramStatus{
				State: "blocked", Kind: "permission", App: "x-app", Progress: &progress,
				Since: stamp, QuietSince: &stamp, WorkingChildren: 1,
			}))
		default:
			t.Fatalf("fillAllFields: %s.%s has unsupported type %s", rv.Type(), name, f.Type())
		}
		if f.IsZero() {
			t.Fatalf("fillAllFields: %s.%s is still zero", rv.Type(), name)
		}
	}
}

// jsonKeys marshals v and returns the sorted top-level keys of the object.
func jsonKeys(t *testing.T, v any) []string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// structJSONNames returns the sorted JSON names of every field of the struct
// type of v.
func structJSONNames(v any) []string {
	rt := reflect.TypeOf(v)
	names := make([]string, 0, rt.NumField())
	for i := 0; i < rt.NumField(); i++ {
		name, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// sessionListSchema loads the built-in result schema, fails when it is not
// one closed shape, and returns the row item schema and the envelope schema.
func sessionListSchema(t *testing.T) (items, envelope map[string]any) {
	t.Helper()
	raw, err := readBuiltinSchema([]string{"session", "list"}, jsonSchemaResultRole)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["oneOf"]; ok {
		t.Fatalf("schema has a oneOf; every route must print one shape")
	}
	if doc["additionalProperties"] != false {
		t.Fatalf("schema envelope must be closed (additionalProperties false)")
	}
	props, _ := doc["properties"].(map[string]any)
	sessions, _ := props["sessions"].(map[string]any)
	items, _ = sessions["items"].(map[string]any)
	if items == nil {
		t.Fatalf("schema has no sessions.items")
	}
	return items, doc
}

func schemaRowProperties(row map[string]any) []string {
	props, _ := row["properties"].(map[string]any)
	names := make([]string, 0, len(props))
	for k := range props {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// TestSessionListRowStructsMatchSchema keeps the one envelope and row struct
// in step with the one schema shape: a document with every field populated
// validates, the schema declares exactly the fields the structs can emit, a
// minimal row carries every required property, and each route's row builder
// fills only its own fields.
func TestSessionListRowStructsMatchSchema(t *testing.T) {
	items, envelope := sessionListSchema(t)

	t.Run("envelope", func(t *testing.T) {
		want := append(structJSONNames(sessionListJSON{}), "ok")
		sort.Strings(want)
		if got := schemaRowProperties(envelope); !reflect.DeepEqual(got, want) {
			t.Fatalf("schema envelope properties = %v, want %v", got, want)
		}
		var required []string
		for _, r := range envelope["required"].([]any) {
			required = append(required, r.(string))
		}
		sort.Strings(required)
		if want := []string{"filters", "ok", "schema_version", "sessions", "summary"}; !reflect.DeepEqual(required, want) {
			t.Fatalf("schema envelope required = %v, want %v", required, want)
		}
	})

	t.Run("row", func(t *testing.T) {
		var row sessionListJSONRow
		fillAllFields(t, &row)
		row.LastActive = "2026-10-28T12:00:00Z"
		var out, errOut bytes.Buffer
		age := 1.5
		if code := writeSessionListJSON([]sessionListJSONRow{row}, "all", "x", &age, &out, &errOut); code != 0 {
			t.Fatalf("writeSessionListJSON = %d: %s", code, errOut.String())
		}
		validateJSONAgainstBuiltinSchema(t, []string{"session", "list"}, out.Bytes())
		assertRowSchemaSync(t, items, row, sessionListJSONRow{})
		var minimal bytes.Buffer
		if code := writeSessionListJSON([]sessionListJSONRow{{}}, "", "", nil, &minimal, &errOut); code != 0 {
			t.Fatalf("writeSessionListJSON(minimal) = %d", code)
		}
		if !strings.Contains(minimal.String(), `"last_active":""`) {
			t.Fatalf("a zero row must print last_active \"\": %s", minimal.String())
		}
	})

	t.Run("api-row", func(t *testing.T) {
		var view api.SessionListView
		fillAllFields(t, &view)
		rows := sessionListJSONRowsFromAPI([]api.SessionListView{view})
		if len(rows) != 1 {
			t.Fatalf("rows = %v", rows)
		}
		r := rows[0]
		if r.Command != "" || r.SessionKey != "" || r.ResumeFlag != "" || r.ResumeStyle != "" || r.ResumeCommand != "" {
			t.Fatalf("an API row carries a redacted field: %+v", r)
		}
		if r.Running == nil || !*r.Running || r.Reason == "" || r.LastOutput == "" || r.ProgramStatus == nil {
			t.Fatalf("an API row must carry the server's running, reason, last_output and program_status: %+v", r)
		}
		if empty := sessionListJSONRowsFromAPI(nil); empty == nil {
			t.Fatalf("sessionListJSONRowsFromAPI(nil) must be non-nil")
		}
	})

	t.Run("local-row", func(t *testing.T) {
		info := session.Info{
			ID: "gc-1", Template: "worker", State: session.StateActive, Command: "x", SessionKey: "k",
			CreatedAt: time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC),
		}
		r := sessionListJSONRows([]session.Info{info})[0]
		if r.Running != nil || r.Reason != "" || r.LastOutput != "" || r.ProgramStatus != nil {
			t.Fatalf("a local row carries an API-only field: %+v", r)
		}
		if r.Command != "x" || r.SessionKey != "k" {
			t.Fatalf("a local row must carry command and session_key: %+v", r)
		}
	})
}

// assertRowSchemaSync checks one row struct against its schema variant: the
// populated row emits every struct field, the schema declares exactly the
// struct's fields, and the zero row emits every required property.
func assertRowSchemaSync(t *testing.T, items map[string]any, full, minimal any) {
	t.Helper()
	if got, want := jsonKeys(t, full), structJSONNames(full); !reflect.DeepEqual(got, want) {
		t.Fatalf("populated row emits %v, struct declares %v", got, want)
	}
	if got, want := schemaRowProperties(items), structJSONNames(full); !reflect.DeepEqual(got, want) {
		t.Fatalf("schema row properties = %v, struct fields = %v", got, want)
	}
	emitted := map[string]bool{}
	for _, k := range jsonKeys(t, minimal) {
		emitted[k] = true
	}
	required, _ := items["required"].([]any)
	if len(required) == 0 {
		t.Fatalf("schema row declares no required properties")
	}
	for _, r := range required {
		if !emitted[r.(string)] {
			t.Errorf("schema requires %q but a minimal %T row does not emit it", r, minimal)
		}
	}
}
