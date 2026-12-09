package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/fsys"
)

// schemaCursorReadTimeout bounds one read of a scope's two schema cursors.
const schemaCursorReadTimeout = 5 * time.Second

func newBeadsPreflightChecker(cityPath, provider string) contract.PreflightChecker {
	ceilingMain, ceilingIgnored := beads.PinnedSchemaCursors()
	return contract.PreflightChecker{
		FS:                        fsys.OSFS{},
		Provider:                  provider,
		BDContext:                 preflightBDContextReader(cityPath),
		DatabaseProjectID:         preflightDatabaseProjectIDReader(cityPath),
		DeferIdentityToNativeOpen: preflightIdentityDeferredReader(cityPath),
		// The bridge native schema gate (bd_series, schema_compat): never open
		// a store with the linked library when bd is a newer release series or
		// the store is ahead of the library.
		BDVersion:                 preflightBDVersionReader(cityPath),
		PinnedBeadsLibraryVersion: beads.PinnedLibraryVersion,
		DatabaseSchemaCursors:     preflightDatabaseSchemaCursorsReader(cityPath),
		SchemaCeilingMain:         ceilingMain,
		SchemaCeilingIgnored:      ceilingIgnored,
	}
}

// preflightBDVersionReader reads `bd version` through the same city runner,
// environment and PATH the scope's BdStore uses, so the series gate judges
// the bd that would actually serve the scope. bd version opens no store.
func preflightBDVersionReader(cityPath string) func() (string, error) {
	read := preflightBDVersionReaderWith(bdCommandRunnerForCity(cityPath), cityPath)
	return func() (string, error) {
		// A bd that does not exist for the city is told apart from one that
		// failed to answer: only the first may take the G1 exception.
		if _, err := resolveBdBinaryForScope(cityPath, cityPath); errors.Is(err, errBdNotOnPath) {
			return "", fmt.Errorf("%w: %w", contract.ErrBDNotFound, err)
		}
		return read()
	}
}

func preflightBDVersionReaderWith(run beads.CommandRunner, dir string) func() (string, error) {
	return func() (string, error) {
		out, err := run(dir, "bd", "version")
		if err != nil {
			if errors.Is(err, errBdNotOnPath) || errors.Is(err, exec.ErrNotFound) {
				return "", fmt.Errorf("%w: %w", contract.ErrBDNotFound, err)
			}
			return "", err
		}
		return strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0], nil
	}
}

// preflightDatabaseSchemaCursorsReader reads a direct/server scope's schema
// cursors over the same canonical target and pooled handle as the project-id
// reader. It never dials a proxied scope (bd owns that data port) and reports
// ok=false for a scope whose config is not gc's to resolve.
func preflightDatabaseSchemaCursorsReader(cityPath string) func(scope string) (int, int, bool, error) {
	return preflightDatabaseSchemaCursorsReaderWith(
		func(scope string) (contract.DoltConnectionTarget, bool, error) {
			return canonicalScopeDoltTarget(cityPath, scope)
		},
		preflightOpenDoltTarget,
	)
}

func preflightDatabaseSchemaCursorsReaderWith(
	resolve func(scope string) (contract.DoltConnectionTarget, bool, error),
	open func(contract.DoltConnectionTarget) (*sql.DB, error),
) func(scope string) (int, int, bool, error) {
	return func(scope string) (int, int, bool, error) {
		target, ok, err := resolve(scope)
		if err != nil || !ok {
			return 0, 0, false, err
		}
		if target.DoltMode == "proxied-server" {
			return 0, 0, false, nil
		}
		// Pooled handle owned by internal/doltpool; do not Close it. The pinned
		// connection is ours and goes back to the pool.
		db, err := open(target)
		if err != nil {
			return 0, 0, false, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), schemaCursorReadTimeout)
		defer cancel()
		conn, err := db.Conn(ctx)
		if err != nil {
			return 0, 0, false, err
		}
		defer conn.Close() //nolint:errcheck // returns the pinned connection to the pool
		cursors, err := proxyendpoint.ReadCursorsDirect(ctx, conn)
		if err != nil {
			return 0, 0, false, err
		}
		return cursors.Main, cursors.Ignored, true, nil
	}
}

// preflightOpenDoltTarget opens the pooled handle for a canonical target, by
// socket when one is published and by host/port otherwise.
func preflightOpenDoltTarget(target contract.DoltConnectionTarget) (*sql.DB, error) {
	if target.Socket != "" {
		return managedDoltOpenDatabaseSocket(target.Socket, target.User, target.Database)
	}
	return managedDoltOpenDatabase(target.Host, target.Port, target.User, target.Database)
}

func preflightBDContextReader(cityPath string) func(scope string) (contract.PreflightBDContext, error) {
	return func(scope string) (contract.PreflightBDContext, error) {
		out, err := bdCommandRunnerForCity(cityPath)(scope, "bd", "context", "--json")
		if err != nil {
			return contract.PreflightBDContext{}, err
		}
		var raw struct {
			Backend       string `json:"backend"`
			DoltMode      string `json:"dolt_mode"`
			BDVersion     string `json:"bd_version"`
			SchemaVersion int    `json:"schema_version"`
		}
		if err := json.Unmarshal(out, &raw); err != nil {
			return contract.PreflightBDContext{}, fmt.Errorf("parse bd context --json: %w", err)
		}
		return contract.PreflightBDContext{
			Backend:       raw.Backend,
			DoltMode:      raw.DoltMode,
			BDVersion:     raw.BDVersion,
			SchemaVersion: raw.SchemaVersion,
		}, nil
	}
}

// preflightIdentityDeferredReader reports whether a scope resolves to an
// external Dolt endpoint (e.g. a hosted beads-gateway). The direct root/plaintext
// project_id probe cannot authenticate such endpoints, so when it comes back
// unconfirmed the identity check defers to beadslib's native-open verification
// (which authenticates via the credential command and refuses to connect on a
// _project_id mismatch) instead of degrading the scope off the native store.
func preflightIdentityDeferredReader(cityPath string) func(scope string) bool {
	return func(scope string) bool {
		target, ok, err := canonicalScopeDoltTarget(cityPath, scope)
		if err != nil || !ok {
			return false
		}
		return target.External || target.DoltMode == "proxied-server"
	}
}

func preflightDatabaseProjectIDReader(cityPath string) func(scope string) (string, bool, error) {
	return func(scope string) (string, bool, error) {
		target, ok, err := canonicalScopeDoltTarget(cityPath, scope)
		if err != nil || !ok {
			return "", false, err
		}
		if target.DoltMode == "proxied-server" {
			// Identity is verified by the provider-owned proxied connection;
			// there is no direct SQL endpoint to probe here.
			return "", false, nil
		}
		// Pooled handle owned by internal/doltpool; do not Close.
		var db *sql.DB
		if target.Socket != "" {
			db, err = managedDoltOpenDatabaseSocket(target.Socket, target.User, target.Database)
		} else {
			db, err = managedDoltOpenDatabase(target.Host, target.Port, target.User, target.Database)
		}
		if err != nil {
			return "", false, err
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := db.PingContext(ctx); err != nil {
			return "", false, err
		}
		return readDatabaseProjectID(ctx, db)
	}
}
