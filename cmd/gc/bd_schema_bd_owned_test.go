package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/doctor"
	beadslib "github.com/steveyegge/beads"
)

// fakeBdOwnedServer answers the read-only statements gc's cursor read and
// remote check issue (HEAD, SHOW TABLES, the main cursor, dolt_remotes) for a
// bd-owned database, with no listener and no Dolt: a database/sql connector
// handed to readBdOwnedSchemaGap through bdOwnedSchemaOpen.
type fakeBdOwnedServer struct {
	main       int64
	remotes    int64
	connectErr error
}

func (s *fakeBdOwnedServer) Connect(context.Context) (driver.Conn, error) {
	if s.connectErr != nil {
		return nil, s.connectErr
	}
	return &fakeBdOwnedConn{server: s}, nil
}

func (s *fakeBdOwnedServer) Driver() driver.Driver { return fakeBdOwnedDriver{} }

type fakeBdOwnedDriver struct{}

func (fakeBdOwnedDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("the bd-owned fixture has no DSN driver")
}

type fakeBdOwnedConn struct{ server *fakeBdOwnedServer }

func (c *fakeBdOwnedConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("the bd-owned fixture answers queries directly")
}
func (c *fakeBdOwnedConn) Close() error              { return nil }
func (c *fakeBdOwnedConn) Begin() (driver.Tx, error) { return nil, errors.New("read-only fixture") }
func (c *fakeBdOwnedConn) Ping(context.Context) error {
	return nil
}

func (c *fakeBdOwnedConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.Contains(query, "DOLT_HASHOF"):
		return &fakeBdOwnedRows{column: "head", values: []driver.Value{"abc123"}}, nil
	case query == "SHOW TABLES":
		// No ignored cursor table: the ignored lane reads 0, which keeps the
		// fixture to the main lane.
		return &fakeBdOwnedRows{column: "Tables_in_db", values: []driver.Value{"schema_migrations", "issues"}}, nil
	case strings.Contains(query, "FROM schema_migrations"):
		return &fakeBdOwnedRows{column: "v", values: []driver.Value{c.server.main}}, nil
	case strings.Contains(query, "dolt_remotes"):
		return &fakeBdOwnedRows{column: "n", values: []driver.Value{c.server.remotes}}, nil
	}
	return nil, errors.New("the bd-owned fixture does not answer: " + query)
}

type fakeBdOwnedRows struct {
	column string
	values []driver.Value
	at     int
}

func (r *fakeBdOwnedRows) Columns() []string { return []string{r.column} }
func (r *fakeBdOwnedRows) Close() error      { return nil }
func (r *fakeBdOwnedRows) Next(dest []driver.Value) error {
	if r.at >= len(r.values) {
		return io.EOF
	}
	dest[0] = r.values[r.at]
	r.at++
	return nil
}

// bdOwnedExternalScopeForTest is a rig scope bd owns in direct mode, bound to
// an external server only bd's metadata names, in a city whose own process
// and root hold gc's Dolt credentials.
func bdOwnedExternalScopeForTest(t *testing.T) (cityPath, rigPath string) {
	t.Helper()
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	t.Setenv("GC_DOLT_PASSWORD", "gc-own-password")
	t.Setenv("GC_DOLT_USER", "gc-own-user")
	t.Setenv("BEADS_DOLT_PASSWORD", "ambient-password")
	t.Setenv("BEADS_DOLT_SERVER_USER", "ambient-user")
	t.Setenv("BEADS_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "no-credentials"))
	cityPath = t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, ".beads", ".env"), []byte("BEADS_DOLT_PASSWORD=city-root-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rigPath = filepath.Join(cityPath, "rigs", "mp")
	writeScopeMetadataForTest(t, rigPath, `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"mp","dolt_server_host":"dolt.other.example","dolt_server_port":3307}`)
	return cityPath, rigPath
}

// useBdOwnedSchemaOpenForTest routes the bd-owned read to server and records
// every dial it is asked for.
func useBdOwnedSchemaOpenForTest(t *testing.T, server *fakeBdOwnedServer) *[]bdOwnedDial {
	t.Helper()
	var mu sync.Mutex
	var dials []bdOwnedDial
	old := bdOwnedSchemaOpen
	bdOwnedSchemaOpen = func(d bdOwnedDial) (*sql.DB, error) {
		mu.Lock()
		dials = append(dials, d)
		mu.Unlock()
		return sql.OpenDB(server), nil
	}
	t.Cleanup(func() { bdOwnedSchemaOpen = old })
	return &dials
}

// TestReadBdOwnedSchemaGapReadsAtBdsBindingWithBdsCredentials pins the
// bd-owned direct lane end to end through its one seam: the target resolves
// from bd's metadata (an external server), gc dials it with the credentials
// bd itself would use, reads the cursors and the remote, and reports the
// gap. gc's own Dolt credentials (GC_DOLT_*, the city root's .beads/.env) and
// the process's ambient BEADS_DOLT_PASSWORD are never offered to a server
// bd's binding names.
func TestReadBdOwnedSchemaGapReadsAtBdsBindingWithBdsCredentials(t *testing.T) {
	linked := linkedCursorsForTest()
	scope := func(rigPath string) bdSchemaScope {
		return bdSchemaScope{label: `rig "mp"`, root: rigPath, rig: "mp", bdOwned: true}
	}

	t.Run("no credential bd would use", func(t *testing.T) {
		cityPath, rigPath := bdOwnedExternalScopeForTest(t)
		dials := useBdOwnedSchemaOpenForTest(t, &fakeBdOwnedServer{main: int64(linked.Main - 1), remotes: 1})
		gap, found, err := readBdOwnedSchemaGap(cityPath, scope(rigPath))
		if err != nil || !found {
			t.Fatalf("found = %v, err = %v, want the gap read at bd's server", found, err)
		}
		if gap.database != "mp" || gap.endpoint != "dolt.other.example:3307" || gap.observed.Main != linked.Main-1 || !gap.hasRemote {
			t.Fatalf("gap = %+v, want mp on dolt.other.example:3307 at main %d with its remote", gap, linked.Main-1)
		}
		if len(*dials) != 1 {
			t.Fatalf("dials = %+v, want one", *dials)
		}
		d := (*dials)[0]
		if d.host != "dolt.other.example" || d.port != "3307" || d.database != "mp" || d.user != "root" || d.password != "" {
			t.Fatalf("dial = %+v, want bd's server and user with no password: gc's and the ambient ones must never be offered", d)
		}
	})

	t.Run("bd's own sources", func(t *testing.T) {
		cityPath, rigPath := bdOwnedExternalScopeForTest(t)
		writeScopeMetadataForTest(t, rigPath, `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"mp","dolt_server_host":"dolt.other.example","dolt_server_port":3307,"dolt_server_user":"alice"}`)
		creds := filepath.Join(t.TempDir(), "credentials")
		if err := os.WriteFile(creds, []byte("[dolt.other.example:3307]\npassword=from-credentials-file\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("BEADS_CREDENTIALS_FILE", creds)
		dials := useBdOwnedSchemaOpenForTest(t, &fakeBdOwnedServer{main: int64(linked.Main - 1)})
		if _, _, err := readBdOwnedSchemaGap(cityPath, scope(rigPath)); err != nil {
			t.Fatalf("read: %v", err)
		}
		if d := (*dials)[0]; d.user != "alice" || d.password != "from-credentials-file" {
			t.Fatalf("dial = %+v, want metadata's user and the credentials file's section for the server", d)
		}

		if err := os.WriteFile(filepath.Join(rigPath, ".beads", ".env"), []byte("BEADS_DOLT_PASSWORD=from-scope-env\nBEADS_DOLT_SERVER_USER=bob\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := readBdOwnedSchemaGap(cityPath, scope(rigPath)); err != nil {
			t.Fatal(err)
		}
		if d := (*dials)[1]; d.user != "bob" || d.password != "from-scope-env" {
			t.Fatalf("dial = %+v, want the scope's own .beads/.env first, as bd loads it", d)
		}
	})
}

// TestReadBdOwnedSchemaGapTellsDownFromRefused pins the not-checked reasons:
// a dial that fails is a server that is not running; a server that answers
// and refuses (credentials) or fails a read is not.
func TestReadBdOwnedSchemaGapTellsDownFromRefused(t *testing.T) {
	cityPath, rigPath := bdOwnedExternalScopeForTest(t)
	scope := bdSchemaScope{label: `rig "mp"`, root: rigPath, rig: "mp", bdOwned: true}
	for _, tc := range []struct {
		name    string
		err     error
		want    error
		notWant error
	}{
		{"dial refused", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}, errBdSchemaBdOwnedDown, errBdSchemaBdOwnedUnread},
		{"access denied", errors.New("Error 1045 (28000): Access denied for user 'root'"), errBdSchemaBdOwnedUnread, errBdSchemaBdOwnedDown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useBdOwnedSchemaOpenForTest(t, &fakeBdOwnedServer{connectErr: tc.err})
			_, found, err := readBdOwnedSchemaGap(cityPath, scope)
			if found || !errors.Is(err, tc.want) || errors.Is(err, tc.notWant) {
				t.Fatalf("err = %v, want %v and not %v", err, tc.want, tc.notWant)
			}
		})
	}
}

// bdDataBehindProxiedBodyRC2 and bdConsentBodyRC2 are bd's real bodies,
// rendered verbatim by beads v1.5.0-rc.2 (441f485f2fb, release/1.5.0):
// RemoteMigrateGateError{Pending: 1, FallbackReason: "data-behind", Shared,
// Proxied, UnrecognizedEnv: "yes"}.UserMessage() and
// MigrateConsentError{UnrecognizedEnv: "yes"}.UserMessage().
const bdDataBehindProxiedBodyRC2 = `refusing to auto-apply 1 pending schema migration to a remote-backed database (v74 -> v75): migrating clones independently forks the schema (#4259)

  This clone is BEHIND the remote: the remote has commits this clone has not
  pulled. On schema alone it looks like a first-mover, which is why the line
  above reads the way it does — but applying the pending migration here would
  put new schema commits on a history that is missing those commits. Once a
  migration moves a tracked table onto Dolt's ignore plane (0062's ` + "`" + `events` + "`" + `),
  every later ` + "`" + `bd dolt pull` + "`" + ` refuses to merge and this clone can no longer
  fetch the commits it was already behind on (#6575, #6368).

  Pull first — that is the whole remedy:
        bd dolt pull
  This clone has no commits of its own, so the pull is a pure fast-forward:
  nothing local is merged or discarded.

  That pull cannot be run from here: this workspace is in proxied-server mode,
  which refuses ` + "`" + `bd dolt pull` + "`" + ` at the front door (proxy.dolt_pull.unsupported),
  along with ` + "`" + `bd dolt push` + "`" + `, the bare ` + "`" + `bd migrate` + "`" + ` and ` + "`" + `bd conflicts` + "`" + `. Run
  it — and any conflict resolution it needs — where the database lives: on
  the server host, from a workspace with direct access to that database.

  Then re-run what you just ran.
  This database is served to co-resident bd clients, so the migration itself
  still needs explicit consent afterwards — it promotes the schema for EVERY
  client at once, and clients still on an older bd will refuse this database
  until they are upgraded (#5920). Once the pull above has completed:
        bd migrate schema --force
        (bd migrate schema --global --force for the shared global database)
  Unlike the pull, that consent step CAN be run from here: the proxied front
  door refuses the bare ` + "`" + `bd migrate` + "`" + ` verb, not ` + "`" + `bd migrate schema --force` + "`" + `,
  and the provider open applies the migration under it. That is exactly why
  it has to wait — run it only after the pull on the server host completes.
  Stop every library client connected to this proxy's backend before it,
  and restart them once it completes: the proxy does not track them, and
  the migration changes the schema underneath them.

  Do NOT use ` + "`" + `bd migrate schema --force` + "`" + ` (or ` + "`" + `bd migrate --force` + "`" + `) to get past
  this. It applies the migration while this clone is still behind — the
  exact state this stop exists to prevent — and the ` + "`" + `bd dolt push` + "`" + ` that would
  follow is rejected as a non-fast-forward, because the clone is still
  missing the remote's commits.
  The consent step above is that same command, so the same applies to it
  until the pull has finished: what makes it safe then is that there is
  nothing left to pull.
  Being in proxied-server mode does not put that out of reach: the front door
  refuses the bare ` + "`" + `bd migrate` + "`" + ` verb, not ` + "`" + `bd migrate schema --force` + "`" + `, and
  BD_ALLOW_REMOTE_MIGRATE=1 grants the same consent to ANY command, including
  the one you just ran. Both are honored before this stop is even reached, so
  do not reach for either to get past it.

  Smart gate (#4516): this clone is behind the remote in data commits it has not pulled, so it is not the first-mover it looks like on schema alone — migrating in place would diverge from those commits, and can leave every later ` + "`" + `bd dolt pull` + "`" + ` refusing to merge (#6575, #6368). Run ` + "`" + `bd dolt pull` + "`" + ` on the server host first (this workspace is in proxied-server mode, which refuses it — proxy.dolt_pull.unsupported), then retry here: this clone is then the true first-mover it looked like — but on this shared store the migrate still needs explicit consent (` + "`" + `bd migrate schema --force` + "`" + `), because it promotes the schema for every co-resident bd client at once and clients still on an older binary will refuse this database until they are upgraded (#5920).

  Note: BD_ALLOW_REMOTE_MIGRATE=yes is set but was not recognized —
  use BD_ALLOW_REMOTE_MIGRATE=1 to unlock.
`

const bdConsentBodyRC2 = `This database is at schema v74; this bd release uses schema v75.
bd no longer upgrades a database automatically (see the release notes).

  To upgrade this database (one-way; older bd releases cannot read it):
      bd migrate schema

  To keep the current schema, keep using the bd release that created it.

  Scripted/CI consent: BD_ALLOW_MIGRATE=1 bd <command>

Note: BD_ALLOW_MIGRATE="yes" was set but not understood (use a boolean value, e.g. "1" or "true"), so it did not consent.
`

// TestBdQuoteDropsOnlyConsentRecommendations pins the strip on bd's real
// bodies: the lines that recommend a BD_ALLOW_* variable go; bd's warning
// that names one to warn against it, and its "was not recognized"
// diagnostics, stay verbatim.
func TestBdQuoteDropsOnlyConsentRecommendations(t *testing.T) {
	r := parseBdSchemaRefusal("Warning: " + bdDataBehindProxiedBodyRC2)
	if r == nil || r.kind != bdRefusalStop {
		t.Fatalf("not classified as a stop: %+v", r)
	}
	for _, kept := range []string{
		"  Being in proxied-server mode does not put that out of reach: the front door\n" +
			"  refuses the bare `bd migrate` verb, not `bd migrate schema --force`, and\n" +
			"  BD_ALLOW_REMOTE_MIGRATE=1 grants the same consent to ANY command, including\n" +
			"  the one you just ran. Both are honored before this stop is even reached, so\n" +
			"  do not reach for either to get past it.",
		"Note: BD_ALLOW_REMOTE_MIGRATE=yes is set but was not recognized",
		"Smart gate (#4516): this clone is behind the remote in data commits it has not pulled",
	} {
		if !strings.Contains(r.text, kept) {
			t.Fatalf("the strip dropped bd's warning or diagnostic %q:\n%s", kept, r.text)
		}
	}
	if strings.Contains(r.text, "to unlock") {
		t.Fatalf("the strip kept bd's recommendation to set the variable:\n%s", r.text)
	}
	if strings.Contains(r.text, "was not recognized —") {
		t.Fatalf("the strip left the dash that led into the dropped recommendation:\n%s", r.text)
	}

	consent := strings.Join(withoutBdConsentRecommendations(strings.Split(bdConsentBodyRC2, "\n")), "\n")
	if strings.Contains(consent, "Scripted/CI consent") || !strings.Contains(consent, `Note: BD_ALLOW_MIGRATE="yes" was set but not understood`) {
		t.Fatalf("consent body after the strip:\n%s", consent)
	}
}

// TestBdStopAdoptLineOnlyForAnAlreadyMigratedRemote pins that gc's adopt
// line (here, for the linked library's bodies, which name the pull that
// adopts: the deferral to it) goes only where the remote already holds the
// migration (adopt, lossless adopt), never to a forked schema, where bd's
// body says a pull can no longer merge; that gets neither gc's pull route nor
// the deferral.
func TestBdStopAdoptLineOnlyForAnAlreadyMigratedRemote(t *testing.T) {
	scope := bdSchemaScope{label: "city", root: "/city"}
	for _, tc := range []struct {
		decision string
		adopt    bool
	}{
		{"adopt", true},
		{"adopt-ff", true},
		{"fork-skew", false},
	} {
		t.Run(tc.decision, func(t *testing.T) {
			gate := &beadslib.RemoteMigrateGateError{CurrentVersion: 74, LatestVersion: 75, Pending: 1, Decision: tc.decision, SkewVersions: []int{73}, Shared: true}
			r := parseBdSchemaRefusal(bdReadThroughWarningForTest(gate))
			if r == nil || !r.kind.isStop() {
				t.Fatalf("not classified as a stop: %+v", r)
			}
			line := r.notice(bdSchemaCity{path: "/city"}, scope, "")
			gcLine, _, found := strings.Cut(line, " The pinned bd reported")
			if !found {
				t.Fatalf("notice does not quote bd:\n%s", line)
			}
			if got := strings.Contains(gcLine, bdAdoptDeferral); got != tc.adopt {
				t.Fatalf("adopt deferral = %v, want %v:\n%s", got, tc.adopt, gcLine)
			}
			if strings.Contains(gcLine, bdAdoptPullRoute) {
				t.Fatalf("gc's own pull route on a body that names no `bd bootstrap`:\n%s", gcLine)
			}
			if strings.Contains(gcLine, "migrate schema") {
				t.Fatalf("a stop got a migrate command:\n%s", gcLine)
			}
		})
	}
}

// TestBdSchemaObservationIdentity pins how a record is tied to its bd: the
// identity follows a symlink to the binary it names, a new bd saying the same
// thing re-stamps the record (message and clean alike), and production ops
// record the bd they resolve rather than an empty identity.
func TestBdSchemaObservationIdentity(t *testing.T) {
	warning := bdReadThroughWarningForTest(bdGateForTest("shared-no-remote", ""))
	bin := t.TempDir()
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	writeBd := func(name string) string {
		path := filepath.Join(bin, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		return path
	}
	bdA, bdB := writeBd("bd-a"), writeBd("bd-b")

	t.Run("symlink", func(t *testing.T) {
		cityPath := bdSchemaObservedCityForTest(t)
		link := filepath.Join(t.TempDir(), "bd")
		if err := os.Symlink(bdA, link); err != nil {
			t.Fatal(err)
		}
		noteBdSchemaOutput(cityPath, cityPath, link, "start", warning)
		// Re-pointed at another binary of the same size and time: another bd.
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(bdB, link); err != nil {
			t.Fatal(err)
		}
		if r, _ := observedBdSchemaRefusal(cityPath, cityPath, link); r != nil {
			t.Fatal("a record the bd behind a symlink left was read as another bd's")
		}
	})

	t.Run("a new bd saying the same thing re-stamps", func(t *testing.T) {
		cityPath := bdSchemaObservedCityForTest(t)
		noteBdSchemaOutput(cityPath, cityPath, bdA, "start", warning)
		noteBdSchemaOutput(cityPath, cityPath, bdB, "start", warning)
		if r, _ := observedBdSchemaRefusal(cityPath, cityPath, bdB); r == nil {
			t.Fatal("the new bd's identical message was not recorded as its own")
		}
		noteBdSchemaOutput(cityPath, cityPath, bdA, "health", "")
		noteBdSchemaOutput(cityPath, cityPath, bdB, "health", "")
		if _, cleanAt := observedBdSchemaRefusal(cityPath, cityPath, bdB); cleanAt.IsZero() {
			t.Fatal("the new bd's clean read was not recorded as its own")
		}
	})

	t.Run("production ops record the resolved bd", func(t *testing.T) {
		city := bdSchemaObservedCityForTest(t)
		writeScopeMetadataForTest(t, city, `{"backend":"dolt","dolt_mode":"server"}`)
		script := filepath.Join(city, "provider.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\ncat \"$GC_TEST_STDERR_FILE\" >&2\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		stderrFile := filepath.Join(city, "stderr.txt")
		if err := os.WriteFile(stderrFile, []byte(warning), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"test\"\n[beads]\nprovider = \"exec:"+script+"\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := persistProviderScopeOwnership(city, city, providerScopeIntent{Transport: "direct", Target: "external"}); err != nil {
			t.Fatal(err)
		}
		if err := markProviderScopeOwnershipReady(city, city); err != nil {
			t.Fatal(err)
		}
		useBdSchemaRefusalCityConfigForTest(t, nil)
		liveBdSchemaDeps.binary = func(string, string) string { return bdA }
		t.Setenv("GC_TEST_STDERR_FILE", stderrFile)
		if err := runProviderOwnedScopeLifecycleOpContext(context.Background(), city, city, "start"); err != nil {
			t.Fatal(err)
		}
		if r, _ := observedBdSchemaRefusal(city, city, bdA); r == nil {
			t.Fatal("the op did not record the bd it resolved")
		}
		if r, _ := observedBdSchemaRefusal(city, city, ""); r != nil {
			t.Fatal("the op recorded an empty bd identity")
		}
	})
}

// TestBdSchemaDoctorCheckNamesWhyABdOwnedScopeWasNotChecked pins gc doctor's
// guidance for a bd-owned scope it could not read: a server that is down is
// started and checked again; a server that refused gc's read is told which
// credentials gc offered. Neither is OK.
func TestBdSchemaDoctorCheckNamesWhyABdOwnedScopeWasNotChecked(t *testing.T) {
	scope := bdSchemaScope{label: `rig "mp"`, root: "/mp", rig: "mp", bdOwned: true}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{errBdSchemaBdOwnedDown, "start the city with `gc start /city` and run `gc doctor --check bd-schema` again"},
		{errors.Join(errBdSchemaBdOwnedUnread, errors.New("Error 1045 (28000): Access denied")), "gc does not read BEADS_DOLT_PASSWORD or BEADS_DOLT_SERVER_USER from your shell"},
	} {
		c := newBdSchemaDoctorCheckForTest([]bdSchemaScope{scope}, map[string]bdSchemaReadForTest{`rig "mp"`: {err: tc.err}})
		r := c.Run(&doctor.CheckContext{CityPath: "/city"})
		if r.Status != doctor.StatusWarning || len(r.Details) != 1 || !strings.Contains(r.Details[0], tc.want) {
			t.Fatalf("got %+v, want a warning naming %q", r, tc.want)
		}
		if strings.Contains(r.Details[0], "is not running") && errors.Is(tc.err, errBdSchemaBdOwnedUnread) {
			t.Fatalf("a refused read is called a server that is not running: %q", r.Details[0])
		}
	}
}

// TestReadBdOwnedSchemaGapRefusesAProxiedTarget pins that the bd-owned
// direct read never dials a proxied scope's database: that database is the
// proxied lane's, read only through bd's proxy. (The connection contract
// already refuses to resolve such a target here; the read's own DoltMode
// check is the second fence.)
func TestReadBdOwnedSchemaGapRefusesAProxiedTarget(t *testing.T) {
	cityPath, rigPath := bdOwnedExternalScopeForTest(t)
	writeScopeMetadataForTest(t, rigPath, proxiedScopeMetadataForTest)
	dials := useBdOwnedSchemaOpenForTest(t, &fakeBdOwnedServer{})
	_, found, err := readBdOwnedSchemaGap(cityPath, bdSchemaScope{label: `rig "mp"`, root: rigPath, rig: "mp", bdOwned: true})
	if found || err == nil || len(*dials) != 0 {
		t.Fatalf("found = %v, err = %v, dials = %+v; want a proxied target refused before any dial", found, err, *dials)
	}
}

// TestBdQuoteKeepsBdsDataBehindWarningWhole and
// TestBdForkSkewStopGetsNoPullRoute are the delta reviewer's probes, kept as
// regression tests.
func TestBdQuoteKeepsBdsDataBehindWarningWhole(t *testing.T) {
	gate := &beadslib.RemoteMigrateGateError{CurrentVersion: 74, LatestVersion: 75, Pending: 1, FallbackReason: "data-behind", Shared: true, Proxied: true}
	r := parseBdSchemaRefusal(bdReadThroughWarningForTest(gate))
	if r == nil || r.kind != bdRefusalStop {
		t.Fatalf("not classified as a stop: %+v", r)
	}
	if !strings.Contains(r.text, "Being in proxied-server mode") {
		t.Fatalf("paragraph missing entirely:\n%s", r.text)
	}
	if strings.Contains(r.text, "do not reach for either") && !strings.Contains(r.text, "grants the same consent") {
		t.Fatalf("the strip removed the subject of bd's 'do not reach for either' warning, leaving it garbled:\n%s", r.text)
	}
}

func TestBdForkSkewStopGetsNoPullRoute(t *testing.T) {
	gate := &beadslib.RemoteMigrateGateError{CurrentVersion: 74, LatestVersion: 75, Pending: 1, Decision: "fork-skew", SkewVersions: []int{73}, Shared: true}
	text := bdReadThroughWarningForTest(gate)
	if !strings.Contains(text, "can no longer merge") {
		t.Fatalf("fixture is not bd's fork-skew body:\n%s", text)
	}
	line := parseBdSchemaRefusal(text).notice(bdSchemaCity{path: "/city"}, bdSchemaScope{label: "city", root: "/city"}, "")
	if strings.Contains(line, "take that migration with `bd dolt pull`") {
		t.Fatalf("gc tells a forked clone to pull, which bd's quoted body says can no longer merge:\n%s", line)
	}
}

// TestBdOwnedProductionOpenerHandsThePoolOnlyBdsCredentials pins the
// production opener's hand-off to the shared pool, past the seam the other
// tests swap: for a bd-owned scope bound to another host it hands over root
// with no password, though the process holds GC_DOLT_PASSWORD, GC_DOLT_USER,
// an ambient BEADS_DOLT_PASSWORD and BEADS_DOLT_SERVER_USER and the city root
// has a .beads/.env; and the scope's own .beads/.env password once it has one.
func TestBdOwnedProductionOpenerHandsThePoolOnlyBdsCredentials(t *testing.T) {
	cityPath, rigPath := bdOwnedExternalScopeForTest(t)
	type handoff struct{ host, port, user, password, database string }
	var got []handoff
	oldOpen, oldSocket := bdOwnedPoolOpen, bdOwnedPoolOpenSocket
	bdOwnedPoolOpen = func(host, port, user, password, database string) (*sql.DB, error) {
		got = append(got, handoff{host, port, user, password, database})
		return sql.OpenDB(&fakeBdOwnedServer{main: int64(linkedCursorsForTest().Main)}), nil
	}
	bdOwnedPoolOpenSocket = func(string, string, string, string) (*sql.DB, error) {
		t.Fatal("a TCP binding was handed to the socket pool")
		return nil, nil
	}
	t.Cleanup(func() { bdOwnedPoolOpen, bdOwnedPoolOpenSocket = oldOpen, oldSocket })
	if bdOwnedSchemaOpen == nil {
		t.Fatal("no production opener")
	}
	scope := bdSchemaScope{label: `rig "mp"`, root: rigPath, rig: "mp", bdOwned: true}

	if _, _, err := readBdOwnedSchemaGap(cityPath, scope); err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(got) != 1 || got[0] != (handoff{"dolt.other.example", "3307", "root", "", "mp"}) {
		t.Fatalf("pool hand-off = %+v, want root with no password at dolt.other.example:3307/mp", got)
	}

	if err := os.WriteFile(filepath.Join(rigPath, ".beads", ".env"), []byte("BEADS_DOLT_PASSWORD=from-scope-env\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readBdOwnedSchemaGap(cityPath, scope); err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(got) != 2 || got[1].user != "root" || got[1].password != "from-scope-env" {
		t.Fatalf("pool hand-off = %+v, want the scope's own .beads/.env password", got)
	}
}

// TestBdOwnedProductionOpenerHandsTheSocketPoolOnlyBdsCredentials is the
// socket binding's twin (`bd init --server --external --server-socket`
// writes dolt_server_socket): the real opener hands the socket pool root
// with no password, gc's and the ambient credentials all set, and the scope's
// own .beads/.env password once that file has one.
func TestBdOwnedProductionOpenerHandsTheSocketPoolOnlyBdsCredentials(t *testing.T) {
	cityPath, rigPath := bdOwnedExternalScopeForTest(t)
	writeScopeMetadataForTest(t, rigPath, `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"mp","dolt_server_socket":"/run/other/dolt.sock"}`)
	type handoff struct{ socket, user, password, database string }
	var got []handoff
	oldOpen, oldSocket := bdOwnedPoolOpen, bdOwnedPoolOpenSocket
	bdOwnedPoolOpen = func(string, string, string, string, string) (*sql.DB, error) {
		t.Fatal("a socket binding was handed to the TCP pool")
		return nil, nil
	}
	bdOwnedPoolOpenSocket = func(socket, user, password, database string) (*sql.DB, error) {
		got = append(got, handoff{socket, user, password, database})
		return sql.OpenDB(&fakeBdOwnedServer{main: int64(linkedCursorsForTest().Main)}), nil
	}
	t.Cleanup(func() { bdOwnedPoolOpen, bdOwnedPoolOpenSocket = oldOpen, oldSocket })
	scope := bdSchemaScope{label: `rig "mp"`, root: rigPath, rig: "mp", bdOwned: true}

	if _, _, err := readBdOwnedSchemaGap(cityPath, scope); err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(got) != 1 || got[0] != (handoff{"/run/other/dolt.sock", "root", "", "mp"}) {
		t.Fatalf("socket pool hand-off = %+v, want root with no password on /run/other/dolt.sock/mp", got)
	}

	if err := os.WriteFile(filepath.Join(rigPath, ".beads", ".env"), []byte("BEADS_DOLT_PASSWORD=from-scope-env\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readBdOwnedSchemaGap(cityPath, scope); err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(got) != 2 || got[1].user != "root" || got[1].password != "from-scope-env" {
		t.Fatalf("socket pool hand-off = %+v, want the scope's own .beads/.env password", got)
	}
}

// bdRC2Renderings are bd's gate and consent messages rendered verbatim by
// beads v1.5.0-rc.2 (441f485f2fb, release/1.5.0), the series gc ships with,
// each with the kind gc must read it as.
var bdRC2Renderings = []struct {
	name string
	text string
	want bdSchemaRefusalKind
}{
	{"DATABEHIND", `refusing to auto-apply 1 pending schema migration to a remote-backed database (v74 -> v75): migrating clones independently forks the schema (#4259)

  This clone is BEHIND the remote: the remote has commits this clone has not
  pulled. On schema alone it looks like a first-mover, which is why the line
  above reads the way it does — but applying the pending migration here would
  put new schema commits on a history that is missing those commits. Once a
  migration moves a tracked table onto Dolt's ignore plane (0062's ` + "`" + `events` + "`" + `),
  every later ` + "`" + `bd dolt pull` + "`" + ` refuses to merge and this clone can no longer
  fetch the commits it was already behind on (#6575, #6368).

  Pull first — that is the whole remedy:
        bd dolt pull
  This clone has no commits of its own, so the pull is a pure fast-forward:
  nothing local is merged or discarded.

  That pull cannot be run from here: this workspace is in proxied-server mode,
  which refuses ` + "`" + `bd dolt pull` + "`" + ` at the front door (proxy.dolt_pull.unsupported),
  along with ` + "`" + `bd dolt push` + "`" + `, the bare ` + "`" + `bd migrate` + "`" + ` and ` + "`" + `bd conflicts` + "`" + `. Run
  it — and any conflict resolution it needs — where the database lives: on
  the server host, from a workspace with direct access to that database.

  Then re-run what you just ran.
  This database is served to co-resident bd clients, so the migration itself
  still needs explicit consent afterwards — it promotes the schema for EVERY
  client at once, and clients still on an older bd will refuse this database
  until they are upgraded (#5920). Once the pull above has completed:
        bd migrate schema --force
        (bd migrate schema --global --force for the shared global database)
  Unlike the pull, that consent step CAN be run from here: the proxied front
  door refuses the bare ` + "`" + `bd migrate` + "`" + ` verb, not ` + "`" + `bd migrate schema --force` + "`" + `,
  and the provider open applies the migration under it. That is exactly why
  it has to wait — run it only after the pull on the server host completes.
  Stop every library client connected to this proxy's backend before it,
  and restart them once it completes: the proxy does not track them, and
  the migration changes the schema underneath them.

  Do NOT use ` + "`" + `bd migrate schema --force` + "`" + ` (or ` + "`" + `bd migrate --force` + "`" + `) to get past
  this. It applies the migration while this clone is still behind — the
  exact state this stop exists to prevent — and the ` + "`" + `bd dolt push` + "`" + ` that would
  follow is rejected as a non-fast-forward, because the clone is still
  missing the remote's commits.
  The consent step above is that same command, so the same applies to it
  until the pull has finished: what makes it safe then is that there is
  nothing left to pull.
  Being in proxied-server mode does not put that out of reach: the front door
  refuses the bare ` + "`" + `bd migrate` + "`" + ` verb, not ` + "`" + `bd migrate schema --force` + "`" + `, and
  BD_ALLOW_REMOTE_MIGRATE=1 grants the same consent to ANY command, including
  the one you just ran. Both are honored before this stop is even reached, so
  do not reach for either to get past it.

  Smart gate (#4516): this clone is behind the remote in data commits it has not pulled, so it is not the first-mover it looks like on schema alone — migrating in place would diverge from those commits, and can leave every later ` + "`" + `bd dolt pull` + "`" + ` refusing to merge (#6575, #6368). Run ` + "`" + `bd dolt pull` + "`" + ` on the server host first (this workspace is in proxied-server mode, which refuses it — proxy.dolt_pull.unsupported), then retry here: this clone is then the true first-mover it looked like — but on this shared store the migrate still needs explicit consent (` + "`" + `bd migrate schema --force` + "`" + `), because it promotes the schema for every co-resident bd client at once and clients still on an older binary will refuse this database until they are upgraded (#5920).

  Note: BD_ALLOW_REMOTE_MIGRATE=yes is set but was not recognized —
  use BD_ALLOW_REMOTE_MIGRATE=1 to unlock.
`, bdRefusalStop},
	{"CONSENT", `This database is at schema v74; this bd release uses schema v75.
bd no longer upgrades a database automatically (see the release notes).

  To upgrade this database (one-way; older bd releases cannot read it):
      bd migrate schema

  To keep the current schema, keep using the bd release that created it.

  Scripted/CI consent: BD_ALLOW_MIGRATE=1 bd <command>

Note: BD_ALLOW_MIGRATE="yes" was set but not understood (use a boolean value, e.g. "1" or "true"), so it did not consent.
`, bdRefusalMigrate},
	{"adopt", `refusing to migrate a remote-backed database (v74 -> v75): the remote is already migrated — adopt it instead of migrating here (#4259)

  The remote has already been migrated by another clone. Do NOT migrate here —
  adopt the remote's migrated database instead:
        bd bootstrap
  Re-cloning replaces your local database: any local issues you have not pushed
  are LOST. Push first (` + "`" + `bd dolt push` + "`" + `) or save a copy
  (` + "`" + `bd export --all -o backup.jsonl` + "`" + `) before re-cloning.
`, bdRefusalAdopt},
	{"adopt-proxied", `refusing to migrate a remote-backed database (v74 -> v75): the remote is already migrated — adopt it instead of migrating here (#4259)

  The remote has already been migrated by another clone. Do NOT migrate here —
  adopt the remote's migrated database instead:
        bd bootstrap
  Re-cloning replaces your local database: any local issues you have not pushed
  are LOST. Push first (` + "`" + `bd dolt push` + "`" + `) or save a copy
  (` + "`" + `bd export --all -o backup.jsonl` + "`" + `) before re-cloning.
`, bdRefusalAdopt},
	{"adopt-ff", `refusing to migrate a remote-backed database (v74 -> v75): the remote is already migrated and this clone can fast-forward to it losslessly — adopt instead of migrating here (#4259)

  The remote has already been migrated by another clone, and this clone's local
  history is a strict ancestor of the remote's with a clean working set — nothing
  local would be lost by adopting it (unlike a typical adopt):
        bd bootstrap
  Unlike the usual re-clone, this clone has no unpushed commits and no
  uncommitted local changes to discard.
`, bdRefusalAdopt},
	{"adopt-ff-proxied", `refusing to migrate a remote-backed database (v74 -> v75): the remote is already migrated and this clone can fast-forward to it losslessly — adopt instead of migrating here (#4259)

  The remote has already been migrated by another clone, and this clone's local
  history is a strict ancestor of the remote's with a clean working set — nothing
  local would be lost by adopting it (unlike a typical adopt):
        bd bootstrap
  Unlike the usual re-clone, this clone has no unpushed commits and no
  uncommitted local changes to discard.
`, bdRefusalAdopt},
	{"FORK", `refusing to migrate a remote-backed database (v74 -> v75): this clone and the remote applied different content for migration(s) 0073 — the schema has already forked (#4259)

  This clone and the remote already applied DIFFERENT content for migration(s) 0073.
  The schema has forked (#4259); ` + "`" + `bd dolt pull` + "`" + ` can no longer merge. Migrating
  cannot un-fork it. This is a data-loss decision, not an auto-fix:
    • Pick ONE clone as canonical, then re-bootstrap every other clone from it —
      unpushed work on the discarded clones is LOST. Export it first
      (` + "`" + `bd export --all -o backup.jsonl` + "`" + `) if you need it.
        bd bootstrap
`, bdRefusalStop},
	{"BLUNT", `refusing to auto-apply 1 pending schema migration to a remote-backed database (v74 -> v75): migrating clones independently forks the schema (#4259)

  This database syncs with a remote. Applying schema migrations on more than
  one clone independently forks the schema so ` + "`" + `bd dolt pull` + "`" + ` can no longer
  merge — the break is silent and unrecoverable.

  Choose one:
    • You are the designated migrator (only ONE machine should be): migrate,
      then publish the migrated database to the remote:
        bd migrate schema --force
        (or BD_ALLOW_REMOTE_MIGRATE=1 bd migrate schema in scripted/CI use)
        bd dolt push
    • Another machine has already migrated and pushed: adopt its database
      instead of migrating here, by pulling it:
        bd dolt pull
      When this clone has no unpushed commits and no uncommitted changes, the
      pull fast-forwards it to the migrated database and nothing local is lost;
      otherwise it stops without merging and says why.

  Several machines on one remote? Only ONE migrates. Get every other clone
  fully in sync on its current binary, then after the migrator pushes run
  ` + "`" + `bd dolt pull` + "`" + ` on each before upgrading it — its upgrade then has nothing
  to migrate and needs no re-clone.
`, bdRefusalRemote},
	{"BLUNT-PROXIED", `refusing to auto-apply 1 pending schema migration to a remote-backed database (v74 -> v75): migrating clones independently forks the schema (#4259)

  This database syncs with a remote. Applying schema migrations on more than
  one clone independently forks the schema so ` + "`" + `bd dolt pull` + "`" + ` can no longer
  merge — the break is silent and unrecoverable.

  This workspace is in proxied-server mode. Its front door refuses
  ` + "`" + `bd dolt pull` + "`" + `, ` + "`" + `bd dolt push` + "`" + ` and the bare ` + "`" + `bd migrate` + "`" + `, and ` + "`" + `bd bootstrap` + "`" + `
  does not adopt the served database from here, so do not use them here.

  Choose one:
    • You are the designated migrator (migrate on ONE clone of that remote
      only): stop every library client connected to this proxy's backend,
      then run, once, from this workspace:
        bd migrate schema --force
      Restart those clients once it completes, then publish the migrated
      database with ` + "`" + `bd dolt push` + "`" + ` where the database lives: on the server
      host, from a workspace with direct access to it.
    • Another clone has already migrated: do NOT migrate here. Adopt its
      database where this one lives, on the server host, from a workspace
      with direct access to it.

  Several machines on one remote? Only ONE migrates; every other clone
  adopts its result instead of migrating too.
`, bdRefusalRemote},
	{"SHARED", `refusing to auto-apply 1 pending schema migration to a shared server database (v74 -> v75): migrating would lock out every co-resident bd client still on the old schema (#5920)

  This database is served to multiple clients (dolt sql-server /
  proxied-server mode). Applying schema migrations promotes the schema
  version for EVERY client at once: bd clients still running an older
  version will refuse this database until they are upgraded.

  To migrate (explicit consent):
    1. Upgrade bd on every client of this server first (or accept that
       older clients refuse until they are upgraded).
    2. Then run, once, from a workspace already set up against this
       server:
        bd migrate schema
        (bd migrate schema --global for the shared global database;
        BD_ALLOW_REMOTE_MIGRATE=1 bd <cmd> in scripted/CI use)

  Writes stay refused until the schema is migrated, and so are reads that
  need a column the pending migrations add; they fail with
  "schema version mismatch". Coming from bd 1.3.x that is every read,
  export and backup included.

  If the migration then reports dirty tables, that working set has to be
  committed first — see the recovery the dirty-table error names; do not
  re-run this command in a loop.
`, bdRefusalShared},
}

// TestClassifyBdSchemaOutputReadsBdsRC2Messages pins gc's marker table to the
// bd gc ships with, in both forms bd prints a message: a refusal
// ("Error: ...") and a read-only open's warning ("Warning: ...").
func TestClassifyBdSchemaOutputReadsBdsRC2Messages(t *testing.T) {
	for _, r := range bdRC2Renderings {
		for _, prefix := range []string{"Error: ", "Warning: "} {
			if got, _ := classifyBdSchemaOutput(prefix + r.text); got != r.want {
				t.Errorf("%s (%s): classifyBdSchemaOutput = %v, want %v", r.name, prefix, got, r.want)
			}
		}
	}
}
