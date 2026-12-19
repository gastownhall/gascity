package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
)

// rigRoute pairs a bead prefix with the absolute directory it lives in.
type rigRoute struct {
	Prefix string
	AbsDir string
}

// routeEntry is a single line in routes.jsonl — maps a prefix to a relative path.
// Prefix uses bd's spelling (see routePrefix), because bd selects a route by
// exact equality with a bead id's prefix up to and including its first "-"
// (bdRouteFor).
type routeEntry struct {
	Prefix string `json:"prefix"`
	Path   string `json:"path"`
}

// generateRoutesFor computes the route entries for a single rig, given all
// known rigs. Each route is a relative path from `from` to every rig
// (including itself as ".") keyed by the rig's prefix in bd's spelling
// (routePrefix). Returns an error if any relative path cannot be computed.
func generateRoutesFor(from rigRoute, all []rigRoute) ([]routeEntry, error) {
	routes := make([]routeEntry, 0, len(all))
	for _, to := range all {
		rel, err := filepath.Rel(from.AbsDir, to.AbsDir)
		if err != nil {
			return nil, fmt.Errorf("computing relative path from %q to %q: %w",
				from.AbsDir, to.AbsDir, err)
		}
		routes = append(routes, routeEntry{Prefix: routePrefix(to.Prefix), Path: rel})
	}
	return routes, nil
}

// routePrefix spells a bead prefix the way bd's routes.jsonl expects it:
// the bare prefix followed by exactly one "-". An empty prefix stays empty.
// bd reads an id's prefix only up to its first "-" (bdRouteFor), so the route
// of a prefix that itself contains "-" ("agent-diagnostics-") is written but
// never selected: its ids select the route of the part before their first "-"
// ("agent-"), when some scope has that prefix, or no route.
func routePrefix(prefix string) string {
	bare := strings.TrimRight(prefix, "-")
	if bare == "" {
		return ""
	}
	return bare + "-"
}

// bdRouteFor is the routes.jsonl line bd selects for a bead id it does not
// find in the store it runs against (beads cmd/bd/routed.go:
// resolveViaPrefixRoutingWithAccess, extractBeadPrefix): the first line whose
// prefix equals the id up to and including its first "-". An id with no "-"
// after its first character selects no line.
func bdRouteFor(routes []routeEntry, id string) (routeEntry, bool) {
	idx := strings.Index(id, "-")
	if idx <= 0 {
		return routeEntry{}, false
	}
	prefix := id[:idx+1]
	for _, route := range routes {
		if route.Prefix == prefix {
			return route, true
		}
	}
	return routeEntry{}, false
}

// routesOutOf reports whether bd, run against the scope at dir, can resolve
// the bead id in another scope's store. all is every scope's route
// (collectRigRoutes), from which gc writes each scope's routes.jsonl
// (generateRoutesFor). bd reads its own store first and follows the line it
// selects for the id (bdRouteFor) only on a miss there, skipping the scope's
// own "." line, so an id that selects that line or no line is resolved in
// dir's store or not at all. A dir that is no scope's root gets no routes from
// gc. A scope whose routes cannot be computed may route anywhere.
func routesOutOf(all []rigRoute, dir, id string) bool {
	for _, from := range all {
		if !samePath(from.AbsDir, dir) {
			continue
		}
		routes, err := generateRoutesFor(from, all)
		if err != nil {
			return true
		}
		route, ok := bdRouteFor(routes, strings.TrimSpace(id))
		return ok && route.Path != "."
	}
	return false
}

// writeAllRoutes generates and writes routes.jsonl for every rig. Each rig
// gets a routes.jsonl in its .beads/ directory mapping all known prefixes
// to relative paths.
func writeAllRoutes(rigs []rigRoute) error {
	for _, rig := range rigs {
		routes, err := generateRoutesFor(rig, rigs)
		if err != nil {
			return fmt.Errorf("generating routes for %q: %w", rig.Prefix, err)
		}
		if err := writeRoutesFile(rig.AbsDir, routes); err != nil {
			return fmt.Errorf("writing routes for %q: %w", rig.Prefix, err)
		}
	}
	return nil
}

// writeRoutesFile atomically writes routes.jsonl to <dir>/.beads/routes.jsonl.
// Uses temp file + rename for crash safety per CLAUDE.md conventions.
func writeRoutesFile(dir string, routes []routeEntry) error {
	beadsDir := filepath.Join(dir, ".beads")
	if err := ensureBeadsDir(fsys.OSFS{}, beadsDir); err != nil {
		return fmt.Errorf("creating .beads dir: %w", err)
	}

	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, r := range routes {
		if err := enc.Encode(r); err != nil {
			return fmt.Errorf("encoding route %q: %w", r.Prefix, err)
		}
	}

	target := filepath.Join(beadsDir, "routes.jsonl")
	// Use PID + timestamp for uniqueness so concurrent gc processes don't
	// clobber each other's temp files.
	suffix := strconv.Itoa(os.Getpid()) + "." + strconv.FormatInt(time.Now().UnixNano(), 36)
	tmp := target + ".tmp." + suffix
	if err := os.WriteFile(tmp, []byte(buf.String()), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		os.Remove(tmp) //nolint:errcheck // best-effort cleanup
		return err
	}
	return nil
}

// collectRigRoutes builds the list of all rig routes (HQ + configured rigs)
// for route generation. Uses EffectivePrefix for consistent prefix resolution.
func collectRigRoutes(cityPath string, cfg *config.City) []rigRoute {
	hqPrefix := config.EffectiveHQPrefix(cfg)

	rigs := []rigRoute{{Prefix: hqPrefix, AbsDir: cityPath}}
	for i := range cfg.Rigs {
		if strings.TrimSpace(cfg.Rigs[i].Path) == "" {
			continue
		}
		rigs = append(rigs, rigRoute{
			Prefix: cfg.Rigs[i].EffectivePrefix(),
			AbsDir: cfg.Rigs[i].Path,
		})
	}
	return rigs
}
