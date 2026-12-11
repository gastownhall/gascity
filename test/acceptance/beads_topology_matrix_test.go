//go:build acceptance_a

// The init topology matrix.
//
// AC-M of the beads-proxied-local-default design: every supported way to
// initialise a Gas City beads scope runs the same list of ordinary commands —
// init, doctor, bd create/list/show, rig add, start, status, stop, start, stop
// — through the real gc and bd front doors, and each one is measured against
// the shape it is supposed to produce.
//
// The point is the shapes nobody exercises. Proving the proxied-local default
// works says nothing about whether a city bound to somebody else's Dolt server
// still reads as healthy, whether a doltlite city quietly acquired a proxied
// binding, or whether the pre-journal cities that exist in the field survive an
// upgrade. Each shape's expected topology lives in
// test/acceptance/helpers/beads_topology.go, so a new shape is a table entry
// rather than a new test.
package acceptance_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/fsys"
	helpers "github.com/gastownhall/gascity/test/acceptance/helpers"
	"github.com/go-sql-driver/mysql"
)

func TestBeadsInitTopologyMatrix(t *testing.T) {
	helpers.RequireTopologyMatrix(t)
	helpers.ForEachTopology(t, testEnv, func(t *testing.T, run *helpers.TopologyRun) {
		topo := run.Topology
		t.Logf("%s — %s", topo.Name, topo.Doc)

		cityRoot := run.City.Dir
		rigName := "matrixrig"

		if topo.NoStore {
			runStorelessShape(t, run)
			return
		}

		rigDir := run.RigWorkspace(t, rigName)

		if !topo.Deferred {
			t.Run("init-shape", func(t *testing.T) {
				helpers.AssertScopeShape(t, cityRoot, cityRoot, topo.City, topo.Name+" city")
				helpers.AssertJournalState(t, cityRoot, "city", topo.City, topo.Name+" city")
				if topo.Name == "M1-proxied-local" {
					assertProjectIdentityConverged(t, run, cityRoot)
				}
			})
		} else {
			// A deferred shape has no store until `gc start` makes one, so
			// start is part of its init step rather than a later one: doctor
			// and the bd front door have nothing to talk to before it.
			t.Run("init-defers-the-store", func(t *testing.T) {
				assertDeferredInit(t, run)
				run.Start(t)
				helpers.AssertScopeShape(t, cityRoot, cityRoot, topo.City, topo.Name+" city after the deferred start")
				helpers.AssertJournalState(t, cityRoot, "city", topo.City, topo.Name+" city after the deferred start")
			})
		}

		t.Run("doctor", func(t *testing.T) {
			assertTopologyDoctor(t, run, topo.PreStartDoctorGaps, "after init")
		})

		var createdBead string
		t.Run("bd-front-door", func(t *testing.T) {
			createdBead = assertBeadRoundTrip(t, run, topo.Name)
		})

		t.Run("rig-inherits", func(t *testing.T) {
			out, err := run.RigAdd(t, rigDir)
			if err != nil {
				t.Fatalf("gc rig add on a %s city: %v\n%s", topo.Name, err, out)
			}
			if topo.Deferred {
				// A rig added to a deferred city settles on the next `gc start`:
				// the add succeeds, but the ownership record it writes is only
				// marked ready once that start runs. Asserted there.
				return
			}
			helpers.AssertScopeShape(t, cityRoot, rigDir, topo.Rig, topo.Name+" rig")
			helpers.AssertJournalState(t, cityRoot, "rig:"+rigName, topo.Rig, topo.Name+" rig")
		})

		t.Run("start-default-pack", func(t *testing.T) {
			run.Start(t)

			if topo.Deferred {
				helpers.AssertScopeShape(t, cityRoot, rigDir, topo.Rig, topo.Name+" rig after the deferred start")
				helpers.AssertJournalState(t, cityRoot, "rig:"+rigName, topo.Rig, topo.Name+" rig after the deferred start")
			}

			// The bd pack imports the dolt pack, whose orders fire on every
			// city. Driving mol-dog-stale-db's own front door is the same proof
			// as waiting for the cron tick, without the wait: on a shape gc
			// does not own it has to be a typed no-op, and on one it does own
			// it has to do the real thing.
			assertDoltCleanupOutcome(t, run)

			// Whatever the shape, gc must publish managed-Dolt runtime state
			// only for a scope whose Dolt process it actually started.
			helpers.AssertScopeShape(t, cityRoot, cityRoot, topo.City, topo.Name+" city under supervisor")

			if out, err := run.GC("status"); err != nil {
				t.Fatalf("gc status: %v\n%s", err, out)
			}
		})

		t.Run("doctor-after-start", func(t *testing.T) {
			assertTopologyDoctor(t, run, nil, "after start")
		})

		// The flag-on lane, for the shapes that opt in. Registered only when the
		// shape declares an expectation, so the matrix reports no skips: a skip
		// in a lane whose whole job is "this shape is unchanged" is
		// indistinguishable from a pass in a job summary.
		if run.Topology.CityStoreNativeLane != nil {
			t.Run("native-lane", func(t *testing.T) {
				assertTopologyNativeLane(t, run)
			})
		}

		t.Run("stop-quiescent", func(t *testing.T) {
			assertStopRetiresTheScope(t, run, rigDir)

			// Re-runnable: "there was nothing to stop" is success.
			if out, err := run.Stop(); err != nil {
				t.Fatalf("second gc stop on a %s city: %v\n%s", topo.Name, err, out)
			}
		})

		t.Run("restart", func(t *testing.T) {
			run.Start(t)
			helpers.AssertScopeShape(t, cityRoot, cityRoot, topo.City, topo.Name+" restarted city")
			helpers.AssertScopeShape(t, cityRoot, rigDir, topo.Rig, topo.Name+" restarted rig")

			// The store has to be the same one, not a fresh empty binding: the
			// bead created before the stop must still be there.
			if createdBead != "" {
				list, err := run.City.GCStdout("bd", "list", "--json")
				if err != nil {
					t.Fatalf("gc bd list after restart: %v\n%s", err, list)
				}
				if !strings.Contains(list, createdBead) {
					t.Fatalf("%s lost %s across a restart; it came back over a different store:\n%s",
						topo.Name, createdBead, list)
				}
			}

			assertStopRetiresTheScope(t, run, rigDir)
		})
	})
}

// assertProjectIdentityConverged proves the real provider-owned M1 init wrote
// one project identity to the canonical file, bd metadata, and its live Dolt
// database. The proxy root and generation come from the same contract gc uses.
//
// A proxy whose data port only bd can use (beads v1.4.0 on: the BDPROXY1
// hello, beads#7885, proved by proxiedDataPortBdOnly) is one gc's reconcile
// never dials (#9957): init leaves every identity layer to bd and reports
// "database layer not reconciled". There the row holds that contract instead:
// bd's metadata carries the id, a canonical file, if any, agrees with it, and
// the database id, read through bd (`gc bd sql`) rather than a plain MySQL
// session the port would not answer, is the same id.
func assertProjectIdentityConverged(t *testing.T, run *helpers.TopologyRun, scopeRoot string) {
	t.Helper()
	env := run.Env
	// ProviderRoot follows bd's process-environment contract. Match the
	// environment that initialized this topology so host BEADS_* overrides
	// cannot redirect the assertion to a different proxy root.
	for _, key := range []string{
		proxyendpoint.RootPathEnv,
		proxyendpoint.DoltDataDirEnv,
		proxyendpoint.SharedServerModeEnv,
		proxyendpoint.SharedServerDirEnv,
	} {
		t.Setenv(key, env.Get(key))
	}
	if root, err := proxyendpoint.ProviderRoot(scopeRoot); err == nil && proxiedDataPortBdOnly(t, root, "M1 city") {
		assertProjectIdentityLeftToBd(t, run, scopeRoot)
		return
	}
	identityPath := contract.ProjectIdentityPath(scopeRoot)
	if _, err := os.Stat(identityPath); err != nil {
		t.Fatalf("canonical project identity file %s: %v", identityPath, err)
	}
	identityID, identityOK, err := contract.ReadProjectIdentity(fsys.OSFS{}, scopeRoot)
	if err != nil || !identityOK {
		t.Fatalf("read canonical project identity: present=%v err=%v", identityOK, err)
	}
	metadataID := readScopeProjectID(t, scopeRoot)
	if metadataID == "" || metadataID != identityID {
		t.Fatalf("project identity metadata=%q canonical=%q, want one non-empty id", metadataID, identityID)
	}

	databaseName := readScopeDoltDatabase(t, scopeRoot)
	if databaseName == "" {
		t.Fatal("provider-owned metadata has no Dolt database name")
	}
	root, err := proxyendpoint.ProviderRoot(scopeRoot)
	if err != nil {
		t.Fatalf("resolve M1 proxy root: %v", err)
	}
	endpoint := proxyendpoint.Inspect(root, proxyendpoint.DefaultProcessTable())
	if !endpoint.Verdict.Live() {
		t.Fatalf("M1 proxy endpoint %s is not live: %s (%v)", root, endpoint.Verdict, endpoint.Err)
	}
	dsnConfig := mysql.Config{
		User:                 "root",
		Net:                  "tcp",
		Addr:                 net.JoinHostPort(proxyendpoint.Host, strconv.Itoa(endpoint.Record.Port)),
		DBName:               databaseName,
		AllowNativePasswords: true,
		Timeout:              10 * time.Second,
		ReadTimeout:          10 * time.Second,
	}
	dsn := dsnConfig.FormatDSN()
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatalf("open M1 Dolt identity reader: %v", err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var databaseID string
	if err := db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE `key` = '_project_id'").Scan(&databaseID); err != nil {
		t.Fatalf("read M1 database project identity: %v", err)
	}
	if databaseID != identityID {
		t.Fatalf("project identity database=%q metadata=%q canonical=%q, want all three to agree", databaseID, metadataID, identityID)
	}
}

// assertProjectIdentityLeftToBd is assertProjectIdentityConverged's row for a
// proxy only bd can use (see there).
func assertProjectIdentityLeftToBd(t *testing.T, run *helpers.TopologyRun, scopeRoot string) {
	t.Helper()
	metadataID := readScopeProjectID(t, scopeRoot)
	if metadataID == "" {
		t.Fatal("bd's metadata.json carries no project id after a provider-owned M1 init")
	}
	identityID, identityOK, err := contract.ReadProjectIdentity(fsys.OSFS{}, scopeRoot)
	if err != nil {
		t.Fatalf("read canonical project identity: %v", err)
	}
	if identityOK && identityID != metadataID {
		t.Fatalf("project identity canonical=%q metadata=%q, want them to agree when the file exists", identityID, metadataID)
	}
	out, err := run.City.GCStdout("bd", "sql", "--json", "SELECT value FROM metadata WHERE `key` = '_project_id'")
	if err != nil {
		t.Fatalf("gc bd sql (database project identity): %v\n%s", err, out)
	}
	var rows []map[string]any
	start := strings.Index(out, "[")
	if start < 0 || json.Unmarshal([]byte(out[start:]), &rows) != nil || len(rows) != 1 {
		t.Fatalf("gc bd sql returned no single metadata row:\n%s", out)
	}
	if databaseID, _ := rows[0]["value"].(string); databaseID != metadataID {
		t.Fatalf("project identity database=%q metadata=%q, want one id", databaseID, metadataID)
	}
	t.Logf("M1 city: identity left to bd behind a bd-only proxy port (canonical file present=%v); database and metadata agree on %q", identityOK, metadataID)
}

// runStorelessShape is the list a front door that creates no bead store can
// actually answer: the binding it wrote, the typed refusal every read gets, and
// the stop postcondition.
//
// It exists so the one property this feature owns for such a shape — that the
// proxied-local default never reaches it — is measured against a real `gc init`
// rather than only in unit fixtures. The steps it does not run are named in the
// shape's own comment, with the reason.
func runStorelessShape(t *testing.T, run *helpers.TopologyRun) {
	t.Helper()
	topo := run.Topology
	cityRoot := run.City.Dir

	t.Run("init-shape", func(t *testing.T) {
		helpers.AssertScopeShape(t, cityRoot, cityRoot, topo.City, topo.Name+" city")
		helpers.AssertJournalState(t, cityRoot, "city", topo.City, topo.Name+" city")
	})

	t.Run("bd-front-door-refuses", func(t *testing.T) {
		assertBeadRoundTrip(t, run, topo.Name)
	})

	t.Run("stop-quiescent", func(t *testing.T) {
		if out, err := run.Stop(); err != nil {
			t.Fatalf("gc stop on a %s city: %v\n%s", topo.Name, err, out)
		}
		leaked := helpers.WaitForNoDoltProcesses(t, cityRoot, 20*time.Second)
		if len(leaked) == 0 {
			return
		}
		if reason := topo.KnownStopLeak; reason != "" {
			t.Logf("%s: %s\n%s", topo.Name, reason, strings.Join(leaked, "\n"))
			return
		}
		t.Errorf("%s: a city with no store left Dolt processes behind:\n%s",
			topo.Name, strings.Join(leaked, "\n"))
	})
}

// topologyDoctorCheckTimeout is the per-check budget the matrix gives doctor.
//
// It is the counterpart of widenStartReadyTimeout, and it exists for the same
// reason: the matrix runs eight cities' worth of real Dolt back to back on one
// box, and on the direct-external shapes every bd command is a TCP round trip
// to a real server. doctor's 60s product default is a sensible default and a
// bad test assumption. Raising it is what makes counting an abandoned check as
// a failure honest — a check that cannot finish in three minutes here is a hang,
// not a slow machine, and the matrix's own 90m budget still bounds the run.
const topologyDoctorCheckTimeout = "180s"

// assertTopologyDoctor runs the real `gc doctor --json` front door and requires
// no failing check and no warning from a check whose subject is the bead store's
// topology.
//
// The verdict comes from the report, not the exit code: a timed-out check is
// advisory, so `gc doctor` exits 0 while reporting it failed. The exit code is
// logged alongside a failure for context only.
//
// allowedFailures names the checks a shape may legitimately fail at this point
// in its life. Only the legacy shape uses it, and only before its first start:
// a city initialised by an older gc carries that gc's bead vocabulary until the
// new one's lifecycle runs over it once.
func assertTopologyDoctor(t *testing.T, run *helpers.TopologyRun, allowedFailures []string, when string) {
	t.Helper()
	label := run.Topology.Name + " " + when
	out, err := run.City.GC("doctor", "--json", "--check-timeout", topologyDoctorCheckTimeout)
	var report doctorReport
	lastJSONLine(t, out, &report)

	// The store this shape opened, in the lane this run is in. It is read from
	// the SAME doctor output the check census below reads, so the flag-off lane
	// costs nothing extra, and it is asserted on payload FIELDS rather than on
	// the message — the message is the operator's line and is free to change,
	// these are the contract automation reads.
	assertTopologyBeadsStore(t, report, run.Topology.CityStore, label)

	allowed := make(map[string]bool, len(allowedFailures)+len(run.Topology.DoctorGaps))
	for _, name := range allowedFailures {
		allowed[name] = true
	}
	for _, name := range run.Topology.DoctorGaps {
		allowed[name] = true
	}
	failures, topologyWarnings := 0, 0
	for _, r := range report.Results {
		if r.Status == "ok" {
			continue
		}
		t.Logf("%s: %s — %s", r.Status, r.Name, r.Message)
		switch r.Status {
		case "error":
			if allowed[r.Name] {
				continue
			}
			// A timed-out check used to be waved through here as "a statement
			// about the box". It is not: doctor abandons a check at
			// --check-timeout and records the outcome as unknown, which is
			// exactly what a reintroduced per-scope `bd ping` fan-out or a proxy
			// cold-start hang looks like. Counting it as a failure is also what
			// the sibling assertDoctorGreen does (report.Failed includes every
			// StatusError), and the asymmetry between the two is what let three
			// real timeouts on this branch reach the matrix unseen. A shape that
			// genuinely cannot finish a check names it in DoctorGaps.
			failures++
		case "warning":
			if !beadsTopologyCheck(r.Name) {
				continue
			}
			if want, ok := run.Topology.ExpectedTopologyWarnings[r.Name]; ok && strings.Contains(r.Message, want) {
				continue
			}
			topologyWarnings++
		}
	}
	if failures == 0 && topologyWarnings == 0 {
		return
	}
	if err != nil {
		t.Logf("gc doctor exit: %v", err)
	}
	t.Fatalf("gc doctor on %s reported %d unexpected failure(s) and %d bead-topology warning(s), want none",
		label, failures, topologyWarnings)
}

// assertTopologyNativeLane re-runs the real `gc doctor --json` front door with
// GC_BEADS_PROXIED_NATIVE on and asserts the shape's flag-on expectation.
//
// One variable different, same city, same bd, same PATH. That is what makes the
// two payloads comparable at all: a lane built on a second city would be
// measuring two cities.
//
// It also re-asserts the flag-OFF payload immediately afterwards, on the same
// city and in the same run. On a proxied shape that pair is the whole claim —
// BdStore and NativeDoltStore out of one city, seconds apart, one variable
// different — and it is what rules out the reading that the flag-off expectation
// only held because the city had not been touched yet. On the non-proxied
// regression shape the two expectations are deliberately identical, so the pair
// says less there: what that shape contributes is that turning the flag on
// changes nothing off its own lane, which is a claim about the first assertion
// and not about the second.
//
// A shape whose city proxy serves its data port to bd's BDPROXY1 handshake
// alone (a bd from beads v1.4.0 on, proved by proxiedDataPortBdOnly from the
// record and the port) is held to the same expectation: the lane opens it
// through the linked library's proxied arm (PHASE3 P3-20), and a served store
// over that port is the proof the open spoke the handshake.
func assertTopologyNativeLane(t *testing.T, run *helpers.TopologyRun) {
	t.Helper()
	topo := run.Topology
	lane := run.NativeLaneEnv()

	want := *topo.CityStoreNativeLane
	if topo.City.DoltMode == "proxied-server" &&
		proxiedDataPortBdOnly(t, proxiedScopeProxyRoot(t, run.City.Dir), topo.Name+" city") {
		t.Logf("%s city: the flag-on lane must serve a BDPROXY1-only data port through the linked library", topo.Name)
	}

	out, _ := helpers.RunGC(lane, run.City.Dir, "doctor", "--json", "--check-timeout", topologyDoctorCheckTimeout)
	var report doctorReport
	lastJSONLine(t, out, &report)
	assertTopologyBeadsStore(t, report, want, topo.Name+" city, flag on")

	out, _ = run.City.GC("doctor", "--json", "--check-timeout", topologyDoctorCheckTimeout)
	var offReport doctorReport
	lastJSONLine(t, out, &offReport)
	assertTopologyBeadsStore(t, offReport, topo.CityStore, topo.Name+" city, flag off (re-checked)")
}

// assertTopologyBeadsStore checks one `beads-store` payload against a shape's
// expectation for one lane.
//
// Every field is optional: a shape states only what its topology determines, and
// an empty field is not asserted. The one exception is deliberate —
// RequireNoVerdict, because "there is no verdict" is itself a real expectation
// for a served native open and an empty Verdict string cannot express it.
func assertTopologyBeadsStore(t *testing.T, report doctorReport, want helpers.BeadsStoreExpectation, label string) {
	t.Helper()
	if want == (helpers.BeadsStoreExpectation{}) {
		return
	}
	var result *doctorCheckResult
	for i := range report.Results {
		if report.Results[i].Name == "beads-store" {
			result = &report.Results[i]
			break
		}
	}
	if result == nil {
		// A shape whose store check did not run at all has nothing to compare.
		// That is a finding when the shape expects a store and noise when it does
		// not, so it is reported rather than silently skipped.
		t.Errorf("%s: gc doctor reported no beads-store check, so %+v could not be checked", label, want)
		return
	}
	if len(result.Payload) == 0 {
		t.Errorf("%s: beads-store carries no payload (message %q)", label, result.Message)
		return
	}
	var payload beadsStorePayloadDoc
	if err := json.Unmarshal(result.Payload, &payload); err != nil {
		t.Fatalf("%s: parse beads-store payload: %v\n%s", label, err, result.Payload)
	}

	if want.Store != "" && payload.Store != want.Store {
		t.Errorf("%s: beads-store payload store = %q, want %q (%s)", label, payload.Store, want.Store, describeProxiedAccount(payload))
	}
	if want.PreflightGate != "" && payload.PreflightGate != want.PreflightGate {
		t.Errorf("%s: preflight_gate = %q, want %q — doctor's own matcher and this matrix both key on it, so it must not move when the proxied lane declines",
			label, payload.PreflightGate, want.PreflightGate)
	}
	if want.RefuseProxiedAccount && payload.Proxied != nil {
		t.Errorf("%s: the payload carries a proxied account it must not have: %s", label, describeProxiedAccount(payload))
	}
	if want.RequireProxiedAccount && payload.Proxied == nil {
		t.Errorf("%s: the payload carries no proxied account (message %q)", label, result.Message)
		return
	}
	if payload.Proxied == nil {
		return
	}
	if want.RequireNoVerdict && payload.Proxied.Verdict != "" {
		t.Errorf("%s: the lane reported verdict %q; a verdict means it declined", label, payload.Proxied.Verdict)
	}
	if want.Verdict != "" && payload.Proxied.Verdict != want.Verdict {
		t.Errorf("%s: verdict = %q, want %q", label, payload.Proxied.Verdict, want.Verdict)
	}
	if want.Evidence != "" && payload.Proxied.Evidence != want.Evidence {
		t.Errorf("%s: evidence = %q, want %q — a pin on weaker evidence is a pin that a pid reuse can defeat",
			label, payload.Proxied.Evidence, want.Evidence)
	}
	if want.IdlePolicyPrefix != "" && !strings.HasPrefix(payload.Proxied.IdlePolicy, want.IdlePolicyPrefix) {
		t.Errorf("%s: idle_policy = %q, want one starting %q", label, payload.Proxied.IdlePolicy, want.IdlePolicyPrefix)
	}
}

// assertDeferredInit pins the one thing GC_DOLT=skip promises: init records
// what the scope is going to be and creates nothing.
func assertDeferredInit(t *testing.T, run *helpers.TopologyRun) {
	t.Helper()
	assertDeferredScope(t, run, run.City.Dir, "city")
}

// assertDeferredScope is the deferred contract for one scope: nothing on disk,
// nothing running, and a pending ownership record carrying the intent that says
// what the next `gc start` has to finish.
//
// failure messages naming the scope they are about.
//
//nolint:unparam // the key is the journal key; keeping it explicit keeps the
func assertDeferredScope(t *testing.T, run *helpers.TopologyRun, scopeRoot, key string) {
	t.Helper()
	got := helpers.ReadScopeArtifacts(t, run.City.Dir, scopeRoot)
	if got.HasMetadata {
		t.Errorf("a deferred %s wrote a beads binding: %+v", key, got.Metadata)
	}
	if len(got.Processes) != 0 {
		t.Errorf("a deferred %s started Dolt processes:\n%s", key, strings.Join(got.Processes, "\n"))
	}
	journal, present := helpers.ReadOwnershipJournal(t, run.City.Dir)
	if !present {
		t.Fatalf("a deferred %s left no ownership record, so nothing knows what to finish", key)
	}
	entry, ok := journal.Scopes[key]
	if !ok {
		t.Fatalf("deferred %s missing from the ownership journal: %+v", key, journal.Scopes)
	}
	if entry.State != "provider_initializing" {
		t.Errorf("deferred %s state = %q, want provider_initializing", key, entry.State)
	}
	if entry.Intent.Transport == "" || entry.Intent.Target == "" {
		t.Errorf("deferred %s carries no intent to finish: %+v", key, entry.Intent)
	}
}

// assertBeadRoundTrip drives create, list and show through gc's bd front door.
// A shape that cannot serve beads pins the refusal instead, so the limitation
// stays visible rather than being skipped past.
func assertBeadRoundTrip(t *testing.T, run *helpers.TopologyRun, label string) string {
	t.Helper()
	if want := run.Topology.BeadFrontDoorRefusal; want != "" {
		out, _, err := helpers.RunGCStreams(run.Env, run.City.Dir, "bd", "create", label+" matrix bead", "--json")
		combined, _ := run.City.GC("bd", "create", label+" matrix bead", "--json")
		if err == nil {
			t.Fatalf("gc bd create succeeded on %s, which is documented as unable to serve beads:\n%s", label, out)
		}
		if !strings.Contains(combined, want) {
			t.Fatalf("gc bd create on %s failed with something other than the known limitation %q:\n%s", label, want, combined)
		}
		return ""
	}
	out, err := run.City.GCStdout("bd", "create", label+" matrix bead", "--json")
	if err != nil {
		t.Fatalf("gc bd create on a %s city: %v\n%s", label, err, out)
	}
	var created struct {
		ID string `json:"id"`
	}
	lastJSONLine(t, out, &created)
	if strings.TrimSpace(created.ID) == "" {
		t.Fatalf("gc bd create returned no id:\n%s", out)
	}

	list, err := run.City.GCStdout("bd", "list", "--json")
	if err != nil {
		t.Fatalf("gc bd list on a %s city: %v\n%s", label, err, list)
	}
	if !strings.Contains(list, created.ID) {
		t.Fatalf("gc bd list does not contain %s:\n%s", created.ID, list)
	}
	if show, err := run.City.GCStdout("bd", "show", created.ID, "--json"); err != nil {
		t.Fatalf("gc bd show %s: %v\n%s", created.ID, err, show)
	}
	return created.ID
}

// assertDoltCleanupOutcome drives the dolt pack's stale-db front door and
// requires the answer the shape's ownership implies: a typed no-op naming the
// bd-owned scope, or a real probe of the server gc runs itself.
func assertDoltCleanupOutcome(t *testing.T, run *helpers.TopologyRun) {
	t.Helper()
	out, err := run.City.GCStdout("dolt-cleanup", "--json", "--probe")
	if err != nil {
		if run.Topology.City.Owner == helpers.OwnerNobody {
			// A shape with no Dolt process anywhere has nothing for the reaper
			// to probe. What matters is that it is not mistaken for a bd-owned
			// proxied scope, which is checked below on the output it did emit.
			t.Logf("gc dolt-cleanup on a %s city: %v\n%s", run.Topology.Name, err, out)
		} else {
			t.Fatalf("gc dolt-cleanup --json --probe on a %s city: %v\n%s", run.Topology.Name, err, out)
		}
	}
	var report struct {
		Skipped *struct {
			Reason string `json:"reason"`
		} `json:"skipped"`
	}
	lastJSONLine(t, out, &report)

	ownedByProvider := run.Topology.City.Owner == helpers.OwnerProvider &&
		strings.EqualFold(run.Topology.City.DoltMode, "proxied-server")
	if ownedByProvider {
		if report.Skipped == nil || report.Skipped.Reason != "bd-owned-proxied-scope" {
			t.Fatalf("dolt cleanup did not report the bd-owned no-op on a %s city:\n%s", run.Topology.Name, out)
		}
		return
	}
	if report.Skipped != nil && report.Skipped.Reason == "bd-owned-proxied-scope" {
		t.Fatalf("dolt cleanup called a %s city a bd-owned proxied scope:\n%s", run.Topology.Name, out)
	}
}

// assertStopRetiresTheScope stops the city and requires that nothing under it
// or its rig survives — except an upstream the fixture owns, which gc must
// leave running.
func assertStopRetiresTheScope(t *testing.T, run *helpers.TopologyRun, rigDir string) {
	t.Helper()
	out, err := run.Stop()
	if err != nil {
		t.Fatalf("gc stop on a %s city: %v\n%s", run.Topology.Name, err, out)
	}
	for _, root := range []string{run.City.Dir, rigDir} {
		if leaked := helpers.WaitForNoDoltProcesses(t, root, 20*time.Second); len(leaked) > 0 {
			t.Errorf("%s: processes under %s survived gc stop:\n%s",
				run.Topology.Name, root, strings.Join(leaked, "\n"))
		}
	}
	if run.Upstream == nil {
		return
	}
	// gc stops what it owns. The data upstream belongs to whoever runs it, and
	// a stop that reaches across that line is the one failure this shape exists
	// to catch.
	if live := helpers.DoltProcessesUnder(t, run.Upstream.DataDir); len(live) == 0 {
		t.Errorf("%s: gc stop retired the external Dolt server it does not own (%s)",
			run.Topology.Name, run.Upstream.Addr())
	}
}
