package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/fsys"
)

// This file holds the one case in which a control-ready scan answers without
// reading the ledger (gastownhall/gascity#7159).
//
// The --follow loop cannot stop sweeping while it is idle: a worker that closes
// a step bead with a plain bd write publishes no city event, so the dispatcher
// learns of the control bead that close made ready only on its next sweep
// (workflowServeMaxIdleSleep). Every sweep, and every wake for a bead event
// anywhere in the city, therefore asks the same question of a ledger that on an
// idle scope has not changed since the last asking, and on a bd leg each asking
// is a `bd ready` process that reads the scope's whole ready frontier.
//
// A Dolt database can say that it has not changed far more cheaply than it can
// answer the question again: dolt_hashof_db() is the hash of its working set,
// read over the pooled connection with no process started. A scan that finds
// this dispatcher's queue empty remembers the hash it read beforehand and the
// database it read it from, and a later scan that reads the same hash there
// answers empty without opening the store. That one query is all such a scan
// asks: it loads no config and resolves no endpoint.
//
// What keeps that from being the stale snapshot ga-vnycm2.9 removed:
//
//   - The hash moves with every write the database has taken: rows in
//     dolt_ignore'd (ephemeral) tables too, and whether or not the write was
//     committed to Dolt history. A worker's close moves it, so the very next
//     scan reads.
//   - The hash is read BEFORE the ledger. A write that lands while the ledger
//     is being read moves the hash the next scan compares against.
//   - Only an empty queue is remembered. A queue with work in it is read on
//     every scan, so the drain loop is never handed an id from an earlier read,
//     and the worst a wrong match can do is delay a pickup.
//   - Only a whole read is remembered. A ready set at controlReadyFallbackLimit
//     may be a truncated one, and which rows a truncated read leaves out is the
//     store's order to decide, which the hash does not cover.
//   - That delay is bounded. Readiness can also change with nothing written
//     here (a deferral runs out, a dependency in another database closes), and
//     a scope's beads can be moved to another database while the one they were
//     in still answers, so a remembered answer is good for less than
//     controlReadyUnchangedCeiling. Where the scope's ledger lives is resolved
//     again by every scan that reads it.
//   - It applies only where the hash covers everything the scan reads: a scan
//     that reads the graph-class binding, or a scope whose beads are not in a
//     Dolt database behind a SQL server gc can ask, has no token and reads
//     every time.

// controlReadyUnchangedCeiling bounds how long an empty queue is reused while
// the ledger's token holds. It is the longest a control bead can wait for
// pickup when it became ready by something the token does not see, and so also
// how often an idle dispatcher still reads its ledger. A scope with no token is
// asked for one again after the same interval.
const controlReadyUnchangedCeiling = time.Minute

// controlReadyLedgerTokenQuery reads the hash of the working set of the
// connection's database: what a read in a new transaction sees, committed to
// Dolt history or not. It is the working set of the branch a session on the
// database opens on, which is the branch `bd ready`, a new session of its own,
// reads; gc checks out no other branch on its connections.
const controlReadyLedgerTokenQuery = "SELECT dolt_hashof_db()"

var (
	// controlReadyScopeLedgerFn and controlReadyLedgerTokenFn are the test
	// seams for where a scope's ledger token is read and for reading it,
	// following the package's var-seam idiom (cf. controlReadyLegSourcesFn).
	controlReadyScopeLedgerFn = controlReadyScopeLedger
	controlReadyLedgerTokenFn = controlReadyLedgerToken
	// controlReadyNow is the clock the ceiling is measured on.
	controlReadyNow = time.Now
	// controlReadyIdle is what this process's serve loop remembers between
	// scans.
	controlReadyIdle = &controlReadyIdleMemo{}
)

// errControlReadyScanReadsGraphBinding is why a relocated scope has no token:
// its scan reads the graph-class binding, alone or ahead of the scope's own
// store, and the scope database's hash says nothing about that ledger.
var errControlReadyScanReadsGraphBinding = errors.New("the scan reads the graph-class binding, which the scope database's hash does not cover")

// controlReadyLedgerReading is one reading of a scope ledger's token: the
// database it was read from, the token, and when.
type controlReadyLedgerReading struct {
	ledger contract.DoltConnectionTarget
	token  string
	at     time.Time
}

// controlReadyIdleMemo remembers the reading taken before the last scan that
// found the queue empty. One slot is enough: a serve loop scans one scope with
// one query for its whole life, and a scan with any other key starts the slot
// over.
type controlReadyIdleMemo struct {
	// mu also serializes the readings, so two scans sharing the slot cannot
	// interleave theirs.
	mu sync.Mutex
	// key names the scan the slot belongs to (controlReadyScanKey).
	key string
	// empty is the reading taken before the last scan that found the queue
	// empty. Without a token it remembers nothing.
	empty controlReadyLedgerReading
	// noTokenAt is when the ledger last had no token to give, and zero once it
	// has given one.
	noTokenAt time.Time
}

// controlReadyScanKey names everything a scan's queue is computed from other
// than the ledger: the scope directory, the query (target, session name and
// route aliases) and the session identity the assignee candidates come from.
func controlReadyScanKey(dir, workQuery string, envList []string) string {
	return strings.Join([]string{
		dir,
		workQuery,
		envListValue(envList, "GC_SESSION_NAME"),
		envListValue(envList, "GC_ALIAS"),
		envListValue(envList, "GC_SESSION_ID"),
	}, "\x00")
}

// reading takes the reading the scan named key is about to read its ledger
// under, and reports whether that scan has nothing to read: the ledger still
// has the token the remembered empty queue was read under, inside the ceiling.
// The reading has no token when the ledger has none to give; it is then not
// asked again until the ceiling has passed, so a scope without a token, or one
// whose database cannot be reached, costs no more than one asking per ceiling
// on top of the scans it has always run.
func (m *controlReadyIdleMemo) reading(key, dir, cityPath string, now time.Time) (reading controlReadyLedgerReading, unchanged bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.key != key {
		m.key, m.empty, m.noTokenAt = key, controlReadyLedgerReading{}, time.Time{}
	}
	if !m.noTokenAt.IsZero() && withinControlReadyCeiling(now, m.noTokenAt) {
		return controlReadyLedgerReading{}, false
	}
	reading, unchanged, err := m.read(dir, cityPath, now)
	if err != nil {
		workflowTracef("control-ready scan ledger-token=none dir=%s reason=%v", dir, err)
		m.empty, m.noTokenAt = controlReadyLedgerReading{}, now
		return controlReadyLedgerReading{}, false
	}
	m.noTokenAt = time.Time{}
	return reading, unchanged
}

// read takes one reading of the ledger a scan of dir reads.
//
// While the remembered empty queue is inside the ceiling, the database it was
// read from is asked first, and alone: the same token there is the whole
// answer. Any other outcome (no remembered queue, another token, no answer)
// resolves where the scope's ledger is now, and reads the token there unless
// that is the database just asked.
func (m *controlReadyIdleMemo) read(dir, cityPath string, now time.Time) (reading controlReadyLedgerReading, unchanged bool, err error) {
	// controlReadyLegSources reads the scope's own store, and nothing else,
	// exactly when the graph class is not relocated.
	if controlGraphRelocated(cityPath, dir) {
		return controlReadyLedgerReading{}, false, errControlReadyScanReadsGraphBinding
	}
	var asked controlReadyLedgerReading
	if m.empty.token != "" && withinControlReadyCeiling(now, m.empty.at) {
		if token, err := controlReadyLedgerTokenFn(m.empty.ledger); err == nil {
			if token == m.empty.token {
				return m.empty, true, nil
			}
			asked = controlReadyLedgerReading{ledger: m.empty.ledger, token: token, at: now}
		}
	}
	ledger, err := controlReadyScopeLedgerFn(dir, cityPath)
	if err != nil {
		return controlReadyLedgerReading{}, false, err
	}
	if asked.token != "" && asked.ledger == ledger {
		return asked, false, nil
	}
	token, err := controlReadyLedgerTokenFn(ledger)
	if err != nil {
		return controlReadyLedgerReading{}, false, err
	}
	if token == "" {
		return controlReadyLedgerReading{}, false, errors.New("the scope's database returned an empty working-set hash")
	}
	return controlReadyLedgerReading{ledger: ledger, token: token, at: now}, false, nil
}

// settle records how the scan named key came out, having read the ledger under
// reading. emptyQueue says the scan found the queue empty in the legs' whole
// ready set, which is the one outcome that is remembered: any other, a failed
// or truncated read included, forgets what an earlier scan left.
func (m *controlReadyIdleMemo) settle(key string, reading controlReadyLedgerReading, emptyQueue bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.key != key {
		return
	}
	if reading.token == "" || !emptyQueue {
		m.empty = controlReadyLedgerReading{}
		return
	}
	m.empty = reading
}

// withinControlReadyCeiling reports whether now is less than the ceiling after
// since. A clock that went backwards is outside it.
func withinControlReadyCeiling(now, since time.Time) bool {
	age := now.Sub(since)
	return age >= 0 && age < controlReadyUnchangedCeiling
}

// controlReadyScopeLedger resolves the database dir's scope keeps its beads
// in, the one a scan of dir runs `bd ready` against, as a SQL endpoint this
// process can ask for its token; or says why the scope has none.
func controlReadyScopeLedger(dir, cityPath string) (contract.DoltConnectionTarget, error) {
	scopeRoot := resolveStoreScopeRoot(cityPath, dir)
	if err := controlReadyLedgerHasNoSQLServer(cityPath, scopeRoot); err != nil {
		return contract.DoltConnectionTarget{}, err
	}
	return controlReadyLedgerTarget(cityPath, scopeRoot)
}

// controlReadyLedgerToken returns the working-set hash of ledger's database,
// read over gc's own pooled connection to it.
func controlReadyLedgerToken(ledger contract.DoltConnectionTarget) (string, error) {
	var token string
	if err := withDoltTargetConn(ledger, func(ctx context.Context, conn *sql.Conn, _ contract.DoltConnectionTarget) error {
		return conn.QueryRowContext(ctx, controlReadyLedgerTokenQuery).Scan(&token)
	}); err != nil {
		return "", fmt.Errorf("reading the working-set hash of database %q at %s: %w", ledger.Database, doltSQLEndpointLabel(ledger), err)
	}
	return token, nil
}

// controlReadyLedgerHasNoSQLServer says why scopeRoot's beads are not in a
// Dolt database behind a SQL server, or nil when they are. Each case is a
// store whose `bd ready` reads something this process cannot ask over SQL:
//
//   - a file or exec store runs no bd;
//   - a DoltLite or embedded store is a file bd opens itself;
//   - a storage binding names a backend only the linked beads library opens;
//   - a hosted credential provider holds a password this process does not.
func controlReadyLedgerHasNoSQLServer(cityPath, scopeRoot string) error {
	if !scopeUsesManagedBdStoreContract(cityPath, scopeRoot) {
		return errors.New("the scope's beads are not a bd store")
	}
	// As bdRuntimeEnvForRigReportingContext decides it: a rig's own backend,
	// else the city's unless the rig overrides it.
	if scopeBackendIsDoltlite(cityPath, scopeRoot) ||
		(scopeBackendIsDoltlite(cityPath, cityPath) && !scopeOverridesCityBackend(cityPath, scopeRoot)) {
		return errors.New("the scope's bd store is DoltLite")
	}
	if bound, err := scopeStoreIsExternallyBound(cityPath, scopeRoot); err != nil {
		return fmt.Errorf("reading the storage binding of %s: %w", scopeRoot, err)
	} else if bound {
		return errors.New("the scope's beads are behind a storage binding")
	}
	if embedded, err := scopeMetadataRecordsEmbeddedDolt(fsys.OSFS{}, scopeRoot); err != nil {
		return fmt.Errorf("reading the Dolt mode of %s: %w", scopeRoot, err)
	} else if embedded {
		return errors.New("the scope's Dolt is embedded in bd")
	}
	if hosted, err := citySelectsHostedBeadsCredentialProvider(cityPath); err != nil {
		return fmt.Errorf("reading the beads credential provider of %s: %w", cityPath, err)
	} else if hosted {
		return errors.New("the city reaches its beads through a hosted credential provider")
	}
	return nil
}

// controlReadyLedgerTarget resolves the SQL endpoint of the database
// scopeRoot's `bd ready` reads.
//
// A scope with an authoritative canonical config reads where gc tells its bd
// to: the canonical target is what gc projects into the environment of the bd
// it starts (applyCanonicalScopeBackendEnv). Any other scope's store is bd's
// own, and bd reads the server it recorded for the scope: the one it started,
// the upstream it was pointed at, or its proxy. That record is what gc already
// resolves to stamp such a scope's project identity
// (resolveProviderOwnedProjectIdentityTarget).
//
// One thing outranks the record of a server-mode scope bd owns: an endpoint gc
// puts into its bd's environment all the same (controlReadyProjectedTarget). A
// scope whose record names another server than that one has no token, because
// the hash would be of a database its bd does not read. A proxied scope's bd is
// given no such endpoint (applyProxiedScopeRuntimeEnv), so its record stands.
func controlReadyLedgerTarget(cityPath, scopeRoot string) (contract.DoltConnectionTarget, error) {
	target, canonical, err := canonicalScopeDoltTarget(cityPath, scopeRoot)
	if err != nil {
		return contract.DoltConnectionTarget{}, err
	}
	if !canonical {
		if target, err = contract.ResolveDoltConnectionTarget(fsys.OSFS{}, cityPath, scopeRoot); err != nil {
			return contract.DoltConnectionTarget{}, fmt.Errorf("resolving the server bd recorded for %s: %w", scopeRoot, err)
		}
	}
	proxied := strings.EqualFold(strings.TrimSpace(target.DoltMode), "proxied-server")
	if proxied && target.Socket == "" && target.Port == "" {
		// bd's own local proxy: its listener is in the proxy's record, and only
		// while the proxy lives.
		if target, err = resolveLocalProxiedProjectIdentityTarget(scopeRoot, target, proxyendpoint.DefaultProcessTable()); err != nil {
			return contract.DoltConnectionTarget{}, err
		}
	}
	if target.Socket == "" && target.Port == "" {
		return contract.DoltConnectionTarget{}, errBdSchemaNoEndpoint
	}
	if !canonical && !proxied {
		projected, ok, err := controlReadyProjectedTarget(cityPath, scopeRoot)
		if err != nil {
			return contract.DoltConnectionTarget{}, fmt.Errorf("resolving the server gc points the bd of %s at: %w", scopeRoot, err)
		}
		if ok && !sameDoltSQLEndpoint(projected, target) {
			return contract.DoltConnectionTarget{}, fmt.Errorf("gc points the bd of %s at %s, not at the %s bd recorded", scopeRoot, doltSQLEndpointLabel(projected), doltSQLEndpointLabel(target))
		}
	}
	return target, nil
}

// controlReadyProjectedTarget returns the endpoint gc puts into the
// environment of the bd it starts for scopeRoot, a server-mode scope with no
// canonical endpoint of its own, when gc has one to put there without probing
// or starting anything: the endpoint the city config names for a rig, else the
// one gc resolves for the city (applyResolvedRigDoltEnvContext). An endpoint
// that cannot be resolved is an error, not an absent one: the scan's own
// resolution may recover what this one does not.
func controlReadyProjectedTarget(cityPath, scopeRoot string) (contract.DoltConnectionTarget, bool, error) {
	if !samePath(scopeRoot, cityPath) {
		// As the scan loads it: a config that does not load names no rig.
		if cfg, _ := loadCityConfig(cityPath, io.Discard); cfg != nil {
			if rig := rigConfigForScopeRoot(cityPath, scopeRoot, cfg.Rigs); rig != nil && (rig.DoltHost != "" || rig.DoltPort != "") {
				host, port := configuredExternalDoltTargetForRig(*rig)
				return contract.DoltConnectionTarget{Host: host, Port: port, External: true}, true, nil
			}
		}
	}
	return resolvedRuntimeCityDoltTarget(cityPath, false)
}

// sameDoltSQLEndpoint reports whether a and b name one SQL listener: the same
// socket, or the same port on the same host, every local spelling of a host
// being one host.
func sameDoltSQLEndpoint(a, b contract.DoltConnectionTarget) bool {
	if a.Socket != "" || b.Socket != "" {
		return strings.TrimSpace(a.Socket) == strings.TrimSpace(b.Socket)
	}
	if strings.TrimSpace(a.Port) != strings.TrimSpace(b.Port) {
		return false
	}
	if contract.DoltHostIsLocal(a.Host) || contract.DoltHostIsLocal(b.Host) {
		return contract.DoltHostIsLocal(a.Host) && contract.DoltHostIsLocal(b.Host)
	}
	return strings.EqualFold(strings.TrimSpace(a.Host), strings.TrimSpace(b.Host))
}

// doltSQLEndpointLabel names target's SQL listener for an error message.
func doltSQLEndpointLabel(target contract.DoltConnectionTarget) string {
	if target.Socket != "" {
		return target.Socket
	}
	return managedDoltConnectHost(target.Host) + ":" + strings.TrimSpace(target.Port)
}
