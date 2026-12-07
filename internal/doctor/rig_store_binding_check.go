package doctor

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	mysql "github.com/go-sql-driver/mysql"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doltauth"
	"github.com/gastownhall/gascity/internal/fsys"
)

// rigStoreBindingMinRetentionPct is the minimum percentage of the most
// recent accepted JSONL export's issue count that the live store must
// retain before RigStoreBindingCheck fails it as collapsed. It mirrors the
// core pack's jsonl-export.sh GC_JSONL_SPIKE_THRESHOLD default (a 20%
// record-count delta is a spike).
const rigStoreBindingMinRetentionPct = 80

// rigStoreBindingMinBaselineIssues is the smallest export baseline the
// percentage retention test applies to; below it, small-N percentages are
// noise (a 4-issue rig losing one is not a collapse). It mirrors
// jsonl-export.sh's GC_JSONL_MIN_PREV_FOR_SPIKE default. An empty live
// store under any non-empty baseline still fails.
const rigStoreBindingMinBaselineIssues = 100

// rigStoreBindingQueryTimeout bounds each SQL round-trip the check makes.
const rigStoreBindingQueryTimeout = 5 * time.Second

// mysqlUnknownDatabaseErrno is the standard MySQL wire-protocol error
// number for ER_BAD_DB_ERROR ("Unknown database").
const mysqlUnknownDatabaseErrno = 1049

// RigStoreBindingCheck verifies that a rig's configured Dolt database
// actually exists on its resolved endpoint and holds data consistent with
// the rig's own most recent accepted JSONL export.
//
// This closes a gap RigDoltServerCheck cannot: RigDoltServerCheck only
// TCP-dials the endpoint, and it deliberately skips rigs that inherit the
// city's endpoint, since reachability of a shared server says nothing
// about whether one particular rig's database exists on it. During the
// 2026-08-10 incident, the shared managed Dolt server stayed reachable for
// 16h44m while several inherited-endpoint rigs' databases were missing or
// empty, and nothing in `gc doctor` caught it. RigStoreBindingCheck always
// queries the resolved database directly, regardless of endpoint origin.
type RigStoreBindingCheck struct {
	cityPath    string
	rig         config.Rig
	skip        bool
	archiveRepo string
}

// NewRigStoreBindingCheck creates a per-rig store-binding check. skip
// mirrors the same managed-bd-store-contract gate used by
// NewRigDoltServerCheck: callers pass true for rigs that don't use a
// managed/contract-governed bd store, or when dolt checks are globally
// disabled.
func NewRigStoreBindingCheck(cityPath string, rig config.Rig, skip bool) *RigStoreBindingCheck {
	return &RigStoreBindingCheck{cityPath: cityPath, rig: rig, skip: skip}
}

// WithArchiveRepo sets the JSONL archive repository the core exporter
// writes to (<archiveRepo>/<database>/issues.jsonl). When set and the
// rig's archive file exists, it is preferred over the legacy
// .beads-jsonl-export/<rig>/ baseline.
func (c *RigStoreBindingCheck) WithArchiveRepo(p string) *RigStoreBindingCheck {
	c.archiveRepo = p
	return c
}

// Name returns the check identifier ("rig:<name>:store-binding").
func (c *RigStoreBindingCheck) Name() string { return "rig:" + c.rig.Name + ":store-binding" }

// Run executes the check.
func (c *RigStoreBindingCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	if c.skip {
		r.Status = StatusOK
		r.Message = "skipped (file backend or GC_DOLT=skip)"
		return r
	}

	rigPath := normalizedRigPath(c.cityPath, c.rig)
	if scopeUsesBDDoltliteStore(c.cityPath, rigPath) {
		r.Status = StatusOK
		r.Message = "not required (bd backend=doltlite)"
		return r
	}

	if backend, ok := scopeNonDoltBackend(rigPath); ok {
		return nonDoltScopeResult(c.Name(), backend)
	}
	if pending := pendingScopeInitResult(c.Name(), c.cityPath, rigPath); pending != nil {
		return pending
	}

	target, done := c.resolveTarget(r, rigPath)
	if done {
		return r
	}
	return c.probe(r, rigPath, target)
}

// resolveTarget validates the rig's endpoint configuration and resolves its
// Dolt connection target. It reports done=true when r already holds the
// final result (an error, or a reason the store cannot be probed here).
func (c *RigStoreBindingCheck) resolveTarget(r *CheckResult, rigPath string) (contract.DoltConnectionTarget, bool) {
	if err := contract.ValidateInheritedCityEndpointMirror(fsys.OSFS{}, c.cityPath, rigPath); err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("inherited city endpoint drift: %v", err)
		r.FixHint = "reconcile the inherited city endpoint mirror"
		return contract.DoltConnectionTarget{}, true
	}
	explicit, err := contract.ScopeUsesExplicitEndpoint(fsys.OSFS{}, c.cityPath, rigPath)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("rig %q: resolve dolt target: %v", c.rig.Name, err)
		r.FixHint = "reconcile the canonical external Dolt endpoint"
		return contract.DoltConnectionTarget{}, true
	}
	target, err := contract.ResolveDoltConnectionTarget(fsys.OSFS{}, c.cityPath, rigPath)
	if err != nil {
		if !explicit && contract.IsManagedRuntimeUnavailable(err) {
			r.Status = StatusOK
			r.Message = "not checked (city dolt runtime not running)"
			return target, true
		}
		r.Status = StatusError
		r.Message = fmt.Sprintf("rig %q: resolve dolt target: %v", c.rig.Name, err)
		r.FixHint = "reconcile the canonical external Dolt endpoint"
		return target, true
	}
	// A bd-owned local proxied store has no gc-resolvable SQL endpoint: bd
	// starts the proxy and its Dolt child, and the target carries no port.
	// The rig's beads check reaches that store through the bd CLI instead.
	if targetIsProviderOwnedProxied(target) {
		r.Status = StatusOK
		r.Message = "not required (bd backend=dolt proxied-server)"
		return target, true
	}
	return target, false
}

// rigStoreBindingEndpoint returns the network, address and numeric port
// (0 for a Unix socket) used to reach target.
func rigStoreBindingEndpoint(target contract.DoltConnectionTarget) (network, addr string, port int, err error) {
	if socket := strings.TrimSpace(target.Socket); socket != "" {
		return "unix", socket, 0, nil
	}
	port, err = strconv.Atoi(strings.TrimSpace(target.Port))
	if err != nil {
		return "", "", 0, fmt.Errorf("invalid dolt port %q: %w", target.Port, err)
	}
	return "tcp", net.JoinHostPort(target.Host, target.Port), port, nil
}

// probe connects to the resolved target, reads the live store's issue
// count and freshness, and compares them to the export baseline.
func (c *RigStoreBindingCheck) probe(r *CheckResult, rigPath string, target contract.DoltConnectionTarget) *CheckResult {
	network, addr, portNum, err := rigStoreBindingEndpoint(target)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("rig %q: %v", c.rig.Name, err)
		return r
	}
	authScope := doltauth.AuthScopeRoot(c.cityPath, rigPath, target)
	auth := doltauth.Resolve(authScope, target.User, target.Host, portNum)

	db, err := openRigStoreBindingConn(network, addr, auth.User, auth.Password, target.Database)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("rig %q: open dolt connection to %s: %v", c.rig.Name, addr, err)
		return r
	}
	defer func() { _ = db.Close() }()

	if err := pingRigStoreBinding(db); err != nil {
		var mysqlErr *mysql.MySQLError
		if errors.As(err, &mysqlErr) && mysqlErr.Number == mysqlUnknownDatabaseErrno {
			r.Status = StatusError
			r.Message = fmt.Sprintf("rig %q: database %q missing from dolt endpoint %s", c.rig.Name, target.Database, addr)
			r.FixHint = fmt.Sprintf("create the %q database on %s or restore it from backup", target.Database, addr)
			return r
		}
		r.Status = StatusError
		r.Message = fmt.Sprintf("rig %q: cannot verify store binding at %s: %v", c.rig.Name, addr, err)
		return r
	}

	var liveCount int
	if err := queryRigStoreBindingRow(db, "SELECT COUNT(*) FROM issues", &liveCount); err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("rig %q: query issues count on %s/%s: %v", c.rig.Name, addr, target.Database, err)
		return r
	}
	var liveNewest sql.NullTime
	if err := queryRigStoreBindingRow(db, "SELECT MAX(created_at) FROM issues", &liveNewest); err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("rig %q: query issues freshness on %s/%s: %v", c.rig.Name, addr, target.Database, err)
		return r
	}

	return c.compareToBaseline(r, target.Database, addr, liveCount, liveNewest)
}

// compareToBaseline compares the live store's issue count and newest
// created_at against the rig's export baseline, if one exists.
func (c *RigStoreBindingCheck) compareToBaseline(r *CheckResult, database, addr string, liveCount int, liveNewest sql.NullTime) *CheckResult {
	exportPath, err := c.resolveExportBaseline(database)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("rig %q: read export baseline: %v", c.rig.Name, err)
		return r
	}
	if exportPath == "" {
		r.Status = StatusOK
		r.Message = fmt.Sprintf("rig %q: database %q on %s has %d issues (no export baseline to compare)", c.rig.Name, database, addr, liveCount)
		return r
	}

	legacy, err := rigExportIsLegacyRows(exportPath)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("rig %q: read export baseline %s: %v", c.rig.Name, exportPath, err)
		return r
	}
	if legacy {
		r.Status = StatusOK
		r.Message = fmt.Sprintf("rig %q: database %q on %s has %d issues", c.rig.Name, database, addr, liveCount)
		r.Details = append(r.Details, fmt.Sprintf("export baseline %s uses the legacy {\"rows\":[...]} format; comparison skipped", exportPath))
		return r
	}

	stats, err := readRigExportStats(exportPath)
	if err != nil {
		r.Status = StatusError
		r.Message = fmt.Sprintf("rig %q: read export baseline %s: %v", c.rig.Name, exportPath, err)
		return r
	}
	r.Details = append(r.Details, fmt.Sprintf("export baseline: %s (%d issues)", exportPath, stats.lines))

	if rigStoreCollapsed(liveCount, stats.lines) {
		r.Status = StatusError
		if liveCount == 0 {
			r.Message = fmt.Sprintf("rig %q: database %q on %s has an empty issues table but the last accepted export (%s) has %d issues", c.rig.Name, database, addr, filepath.Base(exportPath), stats.lines)
		} else {
			r.Message = fmt.Sprintf("rig %q: database %q on %s has %d issues, below %d%% of the last accepted export's %d (%s)", c.rig.Name, database, addr, liveCount, rigStoreBindingMinRetentionPct, stats.lines, filepath.Base(exportPath))
		}
		r.FixHint = "restore the database from backup or investigate the store collapse before trusting doctor OK"
		return r
	}

	if rigStoreFrozen(liveNewest, stats.newest) {
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("rig %q: database %q on %s has fallen behind the last accepted export (%s, newest %s); live store looks frozen", c.rig.Name, database, addr, filepath.Base(exportPath), stats.newest.Format(time.RFC3339))
		r.FixHint = "confirm writes are actually reaching this rig's live store, not silently landing elsewhere"
		return r
	}

	r.Status = StatusOK
	r.Message = fmt.Sprintf("rig %q: database %q on %s has %d issues (export baseline %d)", c.rig.Name, database, addr, liveCount, stats.lines)
	return r
}

// rigStoreFrozen reports whether the live store's newest created_at is
// older than the export baseline's newest, compared at second precision
// (Dolt DATETIME has no sub-second part). Equal times are healthy: a quiet
// rig just after an export has exactly the export's newest row.
func rigStoreFrozen(liveNewest sql.NullTime, exportNewest time.Time) bool {
	if exportNewest.IsZero() {
		return false
	}
	if !liveNewest.Valid {
		return true
	}
	return liveNewest.Time.Truncate(time.Second).Before(exportNewest.Truncate(time.Second))
}

// resolveExportBaseline returns the export file to compare the live store
// against: the core exporter's <archiveRepo>/<database>/issues.jsonl when
// it exists, else the legacy .beads-jsonl-export/<rig>/ lookup.
func (c *RigStoreBindingCheck) resolveExportBaseline(database string) (string, error) {
	if c.archiveRepo != "" && strings.TrimSpace(database) != "" {
		p := filepath.Join(c.archiveRepo, database, "issues.jsonl")
		info, err := os.Stat(p)
		switch {
		case err == nil && !info.IsDir():
			return p, nil
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return "", err
		}
	}
	return latestAcceptedRigExport(c.cityPath, c.rig.Name)
}

// rigExportIsLegacyRows reports whether path holds the legacy
// {"rows":[...]} export format, whose first non-blank line starts with
// {"rows". That format carries no per-issue lines to count.
func rigExportIsLegacyRows(path string) (bool, error) {
	f, err := os.Open(path) //nolint:gosec // path is derived from the city's own export directory
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		return bytes.HasPrefix(line, []byte(`{"rows"`)), nil
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, bufio.ErrTooLong) {
		return false, err
	}
	return false, nil
}

// rigStoreCollapsed reports whether a live issue count has collapsed
// relative to an export baseline: an empty store under any non-empty
// baseline, or (for baselines of at least rigStoreBindingMinBaselineIssues)
// fewer than rigStoreBindingMinRetentionPct percent of the baseline.
func rigStoreCollapsed(liveCount, baseline int) bool {
	if baseline <= 0 {
		return false
	}
	if liveCount == 0 {
		return true
	}
	if baseline < rigStoreBindingMinBaselineIssues {
		return false
	}
	return liveCount*100 < baseline*rigStoreBindingMinRetentionPct
}

// pingRigStoreBinding forces a connection, bounded by its own
// rigStoreBindingQueryTimeout.
func pingRigStoreBinding(db *sql.DB) error {
	ctx, cancel := context.WithTimeout(context.Background(), rigStoreBindingQueryTimeout)
	defer cancel()
	return db.PingContext(ctx)
}

// queryRigStoreBindingRow runs a single-row query, bounded by its own
// rigStoreBindingQueryTimeout, and scans the result into dest.
func queryRigStoreBindingRow(db *sql.DB, query string, dest any) error {
	ctx, cancel := context.WithTimeout(context.Background(), rigStoreBindingQueryTimeout)
	defer cancel()
	return db.QueryRowContext(ctx, query).Scan(dest)
}

// CanFix returns false. Restoring a collapsed or missing database is an
// operator decision (from backup, from the JSONL export, or investigating
// why writes stopped reaching it) — gc must not guess.
func (c *RigStoreBindingCheck) CanFix() bool { return false }

// Fix is a no-op. See CanFix.
func (c *RigStoreBindingCheck) Fix(_ *CheckContext) error { return nil }

// openRigStoreBindingConn opens a lazy (unconnected) *sql.DB against a
// Dolt sql-server endpoint; network is "tcp" or "unix". The caller must
// Ping to force connection.
func openRigStoreBindingConn(network, addr, user, password, database string) (*sql.DB, error) {
	cfg := mysql.NewConfig()
	cfg.User = strings.TrimSpace(user)
	if cfg.User == "" {
		cfg.User = "root"
	}
	cfg.Passwd = password
	cfg.Net = network
	cfg.Addr = addr
	cfg.DBName = database
	cfg.Timeout = rigStoreBindingQueryTimeout
	cfg.ReadTimeout = rigStoreBindingQueryTimeout
	cfg.WriteTimeout = rigStoreBindingQueryTimeout
	cfg.AllowNativePasswords = true
	cfg.ParseTime = true
	return sql.Open("mysql", cfg.FormatDSN())
}

// rigExportStats summarizes a rig's accepted JSONL export for comparison
// against the live store.
type rigExportStats struct {
	lines  int
	newest time.Time
}

// latestAcceptedRigExport returns the path to the most recently named
// accepted JSONL export for rigName under cityPath's
// .beads-jsonl-export/<rigName>/ directory, or "" if none exists. Export
// filenames are <rigName>-<date>.jsonl, which sort lexically by recency.
func latestAcceptedRigExport(cityPath, rigName string) (string, error) {
	dir := filepath.Join(cityPath, ".beads-jsonl-export", rigName)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	prefix := rigName + "-"
	best := ""
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		if name > best {
			best = name
		}
	}
	if best == "" {
		return "", nil
	}
	return filepath.Join(dir, best), nil
}

// readRigExportStats counts issue lines and finds the newest created_at in
// a JSONL export. Records whose _type is set to anything other than
// "issue" (for example memory records) are skipped, matching the
// exporter's own (._type // "issue") == "issue" count.
func readRigExportStats(path string) (rigExportStats, error) {
	f, err := os.Open(path) //nolint:gosec // path is derived from the city's own export directory
	if err != nil {
		return rigExportStats{}, err
	}
	defer func() { _ = f.Close() }()

	var stats rigExportStats
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var rec struct {
			Type      string `json:"_type"`
			CreatedAt string `json:"created_at"`
		}
		decodeErr := json.Unmarshal(line, &rec)
		if decodeErr == nil && rec.Type != "" && rec.Type != "issue" {
			continue
		}
		stats.lines++
		if decodeErr == nil && rec.CreatedAt != "" {
			if t, err := time.Parse(time.RFC3339, rec.CreatedAt); err == nil && t.After(stats.newest) {
				stats.newest = t
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return stats, err
	}
	return stats, nil
}
