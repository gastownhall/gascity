// Package citypresence records, inside each bead store a city uses, that the
// city is running against it, so a city about to use the same store can tell
// that another live city already does.
//
// Two cities on one store take each other's work. A city's controller adopts
// every open session bead its config can match, and a city-scoped or
// rig-qualified identity ("<rig>/<agent>") is the same string in every city
// that imports the same pack, so each city wakes the other's sessions and
// claims the other's tasks as its own. Nothing on a claim says which city made
// it. Until claims carry that, the supported shape is one live city per store,
// and this package is how gc sees a second one.
//
// A record is one bead per (city, scope) in the scope's store: the city's own
// store, or one rig's. It is a typed bead every backend serves (create, list
// by label, a single-key metadata write), never shown to agents as work, and
// rewritten by the running controller with a fresh expiry; a reader treats a
// record past its expiry, or marked stopped, as no city at all. The package
// holds no state and starts nothing: callers decide when to publish, how to
// report a finding, and whether a finding refuses anything.
package citypresence

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// Label marks a presence record. Read finds records by it, and nothing else
// carries it.
const Label = "gc:city-presence"

// BeadType is the type of a presence record: the infrastructure type for
// identity and state records. beads.RequiredCustomTypes registers it in every
// store gc provisions, gc's Ready and bd's own `bd ready` both leave it out,
// a plain `bd list` hides it, and bd keeps it in its unversioned wisps tier,
// so a refresh adds no Dolt history.
const BeadType = "agent"

// DefaultTTL is how long a published record stays live without a refresh. A
// city that crashes, or loses its store, stops counting once its record is
// this old.
const DefaultTTL = 10 * time.Minute

// DefaultRefreshInterval is how often a running city rewrites its records: a
// fifth of DefaultTTL, so four refreshes in a row can fail before the city
// stops counting as live.
const DefaultRefreshInterval = 2 * time.Minute

// Record states.
const (
	// StateRunning is a city whose controller is refreshing the record.
	StateRunning = "running"
	// StateStopped is a city that stopped and retired the record.
	StateStopped = "stopped"
)

// schemaVersion is the version of the JSON record this package writes.
const schemaVersion = 1

// titlePrefix starts every record's title. The core pack's jsonl export
// leaves out titles that start with "gc:".
const titlePrefix = "gc: "

const cityScopeWire = "city"

const rigScopeWirePrefix = "rig:"

// Scope is the role a city gives one of its bead stores: its own city store,
// or one rig's store.
type Scope struct{ rig string }

// CityScope is the city's own store, where its city-scoped agents, its
// sessions and its city-level work live.
func CityScope() Scope { return Scope{} }

// RigScope is the store of the city's rig named name.
func RigScope(name string) Scope { return Scope{rig: name} }

// IsCity reports whether s is a city's own store.
func (s Scope) IsCity() bool { return s.rig == "" }

// Rig is the rig's name, "" for the city scope.
func (s Scope) Rig() string { return s.rig }

// String is the scope's wire form: "city" or "rig:<name>".
func (s Scope) String() string {
	if s.IsCity() {
		return cityScopeWire
	}
	return rigScopeWirePrefix + s.rig
}

// Describe names the scope in a sentence: "its city store" or "rig <name>".
func (s Scope) Describe() string {
	if s.IsCity() {
		return "its city store"
	}
	return "rig " + s.rig
}

func parseScope(v string) (Scope, error) {
	if v == cityScopeWire {
		return CityScope(), nil
	}
	if name, ok := strings.CutPrefix(v, rigScopeWirePrefix); ok && strings.TrimSpace(name) != "" {
		return RigScope(name), nil
	}
	return Scope{}, fmt.Errorf("scope %q is neither %q nor %q<name>", v, cityScopeWire, rigScopeWirePrefix)
}

// Record is one city's presence in one store, as its bead holds it.
type Record struct {
	// BeadID is the record's bead.
	BeadID string
	// CityID is the writing city's identity, stable across its restarts.
	CityID string
	// CityName is the city's name, for messages.
	CityName string
	// Host is the host name the city ran on, for messages; "" when the
	// writer could not read it.
	Host string
	// Path is the city's directory on that host.
	Path string
	// Scope is the role the city gives this store.
	Scope Scope
	// State is StateRunning or StateStopped.
	State string
	// RunID names the controller run that wrote the record.
	RunID string
	// SeenAt is when the record was last written, by the writer's clock.
	SeenAt time.Time
	// ExpiresAt is when the record stops counting unless it is rewritten.
	ExpiresAt time.Time
	// Version is the writing gc's version, for messages.
	Version string
}

// Live reports whether the record says a city is running at now: it is not
// stopped and not past its expiry. A state this version does not know counts
// as running, so a newer gc's record still holds its store. The expiry is the
// writer's clock, so a reader honors the TTL the writer chose.
func (r Record) Live(now time.Time) bool {
	return r.State != StateStopped && now.Before(r.ExpiresAt)
}

// Self is the city doing the reading or the writing.
type Self struct {
	// CityID is the city's identity. Records carrying it are the city's own.
	CityID string
	// CityName is the city's name.
	CityName string
	// Host is the host the city runs on; "" when it could not be read.
	Host string
	// Path is the city's directory.
	Path string
	// RunID names the controller run, "" for a command that only reads.
	RunID string
	// Since is when the run, or the one-shot check, began. A record written
	// before it cannot be another live writer of this city's record, and one
	// from this host and directory written before it is this directory's own
	// earlier run (see Evaluate).
	Since time.Time
	// Version is the gc version.
	Version string
}

// wireRecord is a record's JSON form, the value of
// beadmeta.CityPresenceMetadataKey.
type wireRecord struct {
	Schema    int       `json:"schema"`
	CityID    string    `json:"city_id"`
	City      string    `json:"city"`
	Host      string    `json:"host,omitempty"`
	Path      string    `json:"path,omitempty"`
	Scope     string    `json:"scope"`
	State     string    `json:"state"`
	RunID     string    `json:"run_id,omitempty"`
	SeenAt    time.Time `json:"seen_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Version   string    `json:"gc_version,omitempty"`
}

func encode(r Record) (string, error) {
	data, err := json.Marshal(wireRecord{
		Schema:    schemaVersion,
		CityID:    r.CityID,
		City:      r.CityName,
		Host:      r.Host,
		Path:      r.Path,
		Scope:     r.Scope.String(),
		State:     r.State,
		RunID:     r.RunID,
		SeenAt:    r.SeenAt.UTC(),
		ExpiresAt: r.ExpiresAt.UTC(),
		Version:   r.Version,
	})
	if err != nil {
		return "", fmt.Errorf("encoding city presence record: %w", err)
	}
	return string(data), nil
}

// decode reads b's record. A later schema decodes by the fields this one
// knows, so a newer gc's record still counts.
func decode(b beads.Bead) (Record, error) {
	raw := b.Metadata[beadmeta.CityPresenceMetadataKey]
	if strings.TrimSpace(raw) == "" {
		return Record{}, fmt.Errorf("no %s metadata", beadmeta.CityPresenceMetadataKey)
	}
	var w wireRecord
	if err := json.Unmarshal([]byte(raw), &w); err != nil {
		return Record{}, fmt.Errorf("decoding %s: %w", beadmeta.CityPresenceMetadataKey, err)
	}
	if strings.TrimSpace(w.CityID) == "" {
		return Record{}, errors.New("record names no city id")
	}
	scope, err := parseScope(w.Scope)
	if err != nil {
		return Record{}, err
	}
	if strings.TrimSpace(w.State) == "" {
		return Record{}, errors.New("record names no state")
	}
	if w.ExpiresAt.IsZero() {
		return Record{}, errors.New("record has no expiry")
	}
	return Record{
		BeadID:    b.ID,
		CityID:    w.CityID,
		CityName:  w.City,
		Host:      w.Host,
		Path:      w.Path,
		Scope:     scope,
		State:     w.State,
		RunID:     w.RunID,
		SeenAt:    w.SeenAt,
		ExpiresAt: w.ExpiresAt,
		Version:   w.Version,
	}, nil
}

// Malformed is a bead that carries Label but holds no record this package
// can read: hand-edited, or written by something else.
type Malformed struct {
	BeadID string
	Err    error
}

// Snapshot is what Read found in one store.
type Snapshot struct {
	// Records are the readable records, live or not, in bead order.
	Records []Record
	// Malformed are the labeled beads that hold no readable record.
	Malformed []Malformed
}

// Lister is the store read Read needs. A typed class handle satisfies it.
type Lister interface {
	List(beads.ListQuery) ([]beads.Bead, error)
}

// Store is the store access Publish and Retire need: a list, a create and a
// single-key metadata write, which every backend gc supports serves. A typed
// class handle satisfies it.
type Store interface {
	Lister
	Create(beads.Bead) (beads.Bead, error)
	SetMetadata(id, key, value string) error
}

// Read lists the open presence records in store. It reads past any cache
// (Live) and across both storage tiers: bd keeps BeadType in its wisps tier,
// and another city's refresh reaches no cache of this process until its next
// re-scan. A store error is returned as is; the caller decides how to fail.
func Read(store Lister) (Snapshot, error) {
	found, err := store.List(beads.ListQuery{Label: Label, TierMode: beads.TierBoth, Live: true})
	if err != nil {
		return Snapshot{}, fmt.Errorf("listing city presence records: %w", err)
	}
	var snap Snapshot
	for _, b := range found {
		rec, err := decode(b)
		if err != nil {
			snap.Malformed = append(snap.Malformed, Malformed{BeadID: b.ID, Err: err})
			continue
		}
		snap.Records = append(snap.Records, rec)
	}
	return snap, nil
}

// own returns self's latest record for scope in snap: a city keeps one record
// per scope, and the latest one wins if a race ever left two.
func own(snap Snapshot, cityID string, scope Scope) (Record, bool) {
	var mine []Record
	for _, r := range snap.Records {
		if r.CityID == cityID && r.Scope == scope {
			mine = append(mine, r)
		}
	}
	if len(mine) == 0 {
		return Record{}, false
	}
	sort.SliceStable(mine, func(i, j int) bool { return mine[i].SeenAt.After(mine[j].SeenAt) })
	return mine[0], true
}

// Publish writes self's running record for scope into store, live until now
// plus ttl. snap is a Read of the same store: Publish rewrites self's record
// from it in place, so a restarted city keeps the record of the run before it,
// and creates the record when there is none or it was deleted since the read.
// prevID is the bead this writer last published for scope, "" for none: when
// snap does not show self's record, Publish rewrites prevID before it creates
// anything, so a store whose listing misses the record cannot make a writer
// create a new one every refresh. It returns the record as written.
func Publish(store Store, snap Snapshot, self Self, scope Scope, now time.Time, ttl time.Duration, prevID string) (Record, error) {
	if strings.TrimSpace(self.CityID) == "" {
		return Record{}, errors.New("publishing city presence: the city has no identity")
	}
	if ttl <= 0 {
		return Record{}, fmt.Errorf("publishing city presence: TTL %s is not positive", ttl)
	}
	rec := Record{
		CityID:    self.CityID,
		CityName:  self.CityName,
		Host:      self.Host,
		Path:      self.Path,
		Scope:     scope,
		State:     StateRunning,
		RunID:     self.RunID,
		SeenAt:    now.UTC(),
		ExpiresAt: now.Add(ttl).UTC(),
		Version:   self.Version,
	}
	value, err := encode(rec)
	if err != nil {
		return Record{}, err
	}
	rewrite := prevID
	if prev, ok := own(snap, self.CityID, scope); ok {
		rewrite = prev.BeadID
	}
	if rewrite != "" {
		err := store.SetMetadata(rewrite, beadmeta.CityPresenceMetadataKey, value)
		// A store that refuses the record's id as not a bead id it addresses
		// (beads.ErrNotBeadID) will refuse it on every refresh, and the record
		// keeps winning own() while its SeenAt lies ahead. Rewrite prevID, the
		// bead this writer created, instead of creating another each refresh.
		if errors.Is(err, beads.ErrNotBeadID) && prevID != "" && prevID != rewrite {
			rewrite = prevID
			err = store.SetMetadata(rewrite, beadmeta.CityPresenceMetadataKey, value)
		}
		if err == nil {
			rec.BeadID = rewrite
			return rec, nil
		}
		if !errors.Is(err, beads.ErrNotFound) {
			return Record{}, fmt.Errorf("refreshing city presence record %s for %s: %w", rewrite, scope, err)
		}
	}
	created, err := store.Create(beads.Bead{
		Title:       fmt.Sprintf("%scity %s presence (%s)", titlePrefix, self.CityName, scope),
		Type:        BeadType,
		Labels:      []string{Label},
		Description: description,
		Metadata:    map[string]string{beadmeta.CityPresenceMetadataKey: value},
	})
	if err != nil {
		return Record{}, fmt.Errorf("creating city presence record for %s: %w", scope, err)
	}
	rec.BeadID = created.ID
	return rec, nil
}

const description = "Gas City keeps this record while a city's controller runs against this " +
	"bead store, so that another city attaching the same store can tell it is in use. " +
	"The controller rewrites it every few minutes and marks it stopped when the city " +
	"stops; a record past its expiry counts as no city. Do not edit or close it: " +
	"the running city writes it again."

// Retire marks rec stopped as of now, so no reader counts the city any more.
// A record that no longer exists has nothing to retire.
func Retire(store Store, rec Record, now time.Time) error {
	rec.State = StateStopped
	rec.SeenAt = now.UTC()
	rec.ExpiresAt = now.UTC()
	value, err := encode(rec)
	if err != nil {
		return err
	}
	if err := store.SetMetadata(rec.BeadID, beadmeta.CityPresenceMetadataKey, value); err != nil {
		if errors.Is(err, beads.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("retiring city presence record %s for %s: %w", rec.BeadID, rec.Scope, err)
	}
	return nil
}

// Kind classifies a Finding.
type Kind int

const (
	// Conflict is another live city that uses the store as the same rig, or
	// where either city uses it as its city store. The two cities' identities
	// coincide there: each adopts the other's sessions and claims the other's
	// work.
	Conflict Kind = iota + 1
	// SharedApart is another live city that uses the store as a rig whose
	// name differs from this city's. Rig-scoped identities stay apart, but
	// both cities' city-scoped agents read the store, so work routed to a
	// city-scoped identity can be taken by either city.
	SharedApart
	// Copy is a live record with this city's own identity from another host
	// or directory: a copy of this city's directory, its .gc state included,
	// running there, or this city moved after a crash.
	Copy
)

// String names the kind.
func (k Kind) String() string {
	switch k {
	case Conflict:
		return "conflict"
	case SharedApart:
		return "shared"
	case Copy:
		return "copy"
	default:
		return fmt.Sprintf("Kind(%d)", int(k))
	}
}

// Finding is one live record of another city, or of a copy of this one, in
// the store of one of this city's scopes.
type Finding struct {
	// Kind classifies the finding.
	Kind Kind
	// Scope is this city's scope whose store holds the record.
	Scope Scope
	// Other is the record found.
	Other Record
}

// Evaluate returns the findings in records, read from the store this city
// uses as scope, at now. A record that is not live is no finding.
//
// A record with self's identity is the city itself (the run before a restart,
// or another scope of it on the same store), unless it is for the same scope,
// another run wrote it, and either it was written after self.Since (another
// live writer of this city's record: a copy of the directory, .gc included,
// running elsewhere) or it names another directory (such a copy, or this city
// moved after a crash). Either is a Copy. The host plays no part: host names
// change under a running city. The one exception is a one-shot reader (gc
// doctor, the gc start client), which runs no controller and has no RunID:
// to it, a record of its identity from its own host and directory is its
// city's controller, which may rewrite the record while the reader reads.
// Only one controller runs per directory on a host.
//
// A record with another identity, written before self.Since from self's host
// and directory, is this directory's own earlier run under an identity it has
// since lost (a .gc that did not survive, as in a container whose city
// directory is recreated on every start): only one controller runs per
// directory on a host. It is no finding. One written after self.Since is
// another live city that names the same host and directory, and is judged
// like any other.
func Evaluate(self Self, scope Scope, records []Record, now time.Time) []Finding {
	var out []Finding
	for _, r := range records {
		if !r.Live(now) {
			continue
		}
		writtenSince := r.SeenAt.After(self.Since)
		if self.CityID != "" && r.CityID == self.CityID {
			// A one-shot reader runs no controller of its own (no RunID), so
			// a record its controller rewrote while it read is no copy.
			ownController := self.RunID == "" && self.Host != "" && r.Host == self.Host && r.Path == self.Path
			if r.Scope == scope && r.RunID != self.RunID && !ownController && (writtenSince || r.Path != self.Path) {
				out = append(out, Finding{Kind: Copy, Scope: scope, Other: r})
			}
			continue
		}
		if self.Host != "" && r.Host == self.Host && r.Path == self.Path && !writtenSince {
			continue
		}
		kind := SharedApart
		if scope.IsCity() || r.Scope.IsCity() || config.RigNamespacesCollide(scope.Rig(), r.Scope.Rig()) {
			kind = Conflict
		}
		out = append(out, Finding{Kind: kind, Scope: scope, Other: r})
	}
	return out
}

// Describe says, in one sentence, which city f found and what its record
// says, relative to now: `city "south" (host h, /srv/south) uses this store
// as rig alpha, last seen 1m30s ago, live until 2026-12-26T10:10:00Z`.
func (f Finding) Describe(now time.Time) string {
	host := f.Other.Host
	if host == "" {
		host = "an unknown host"
	}
	where := host
	if f.Other.Path != "" {
		where += ", " + f.Other.Path
	}
	var b strings.Builder
	if f.Kind == Copy {
		fmt.Fprintf(&b, "this city's own identity (city %q, %s)", f.Other.CityName, where)
	} else {
		fmt.Fprintf(&b, "city %q (%s)", f.Other.CityName, where)
	}
	fmt.Fprintf(&b, " uses this store as %s, last seen %s ago, live until %s",
		f.Other.Scope.Describe(), now.Sub(f.Other.SeenAt).Round(time.Second), f.Other.ExpiresAt.UTC().Format(time.RFC3339))
	return b.String()
}
