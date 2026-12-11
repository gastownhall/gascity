package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	gcapi "github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/doltauth"
	"github.com/gastownhall/gascity/internal/doltpool"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/spf13/cobra"
)

type managedDoltProjectIDReport struct {
	ProjectID           string
	MetadataUpdated     bool
	DatabaseUpdated     bool
	IdentityFileUpdated bool
	Source              string
	Layer               string
}

var (
	projectIdentityDisplayPath  = filepath.ToSlash(contract.ProjectIdentityPath(""))
	projectIdentityProjectIDRef = projectIdentityDisplayPath + "#project.id"
)

type reconcileAction int

const (
	actionNoOp reconcileAction = iota
	actionRefuseL1L3Mismatch
	actionRepairL2
	actionSeedL3
	actionRepairL2SeedL3
	actionSeedL2
	actionSeedL2L3
	actionMigrateFromL2
	actionRefuseLegacyMismatch
	actionMigrateL1SeedL3
	actionAdoptFromL3SeedL2
	actionGenerate
)

type reconcileDecision struct {
	Action     reconcileAction
	ResolvedID string
	L1ID       string
	L2ID       string
	L3ID       string
	Source     string
	Layer      string
	WriteL1    bool
	WriteL2    bool
	WriteL3    bool
}

func newEnsureProjectIDCmd(stdout, stderr io.Writer) *cobra.Command {
	var (
		metadataPath string
		host         string
		port         string
		user         string
		database     string
		cityPath     string
	)
	cmd := &cobra.Command{
		Use:    "ensure-project-id",
		Short:  "Ensure local metadata and the Dolt metadata table share a project identity",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rec, closeRecorder := openProjectIdentityEventRecorder(cityPath, stderr)
			defer closeRecorder()
			target := contract.DoltConnectionTarget{
				Host: host, Port: port, User: user, Database: database,
			}
			// An omitted --port means "resolve from the binding bd persisted";
			// an explicitly empty --port still fails loudly as a missing port.
			var (
				report managedDoltProjectIDReport
				err    error
			)
			if cmd.Flags().Changed("port") {
				report, err = ensureManagedDoltProjectIDAtTarget(metadataPath, target, cityPath, rec)
			} else {
				report, err = ensureProviderOwnedProjectID(metadataPath, cityPath, database, user, proxyendpoint.DefaultProcessTable(), rec)
				if err == nil && report.Source == projectIdentitySourceDataAuthRequired {
					fmt.Fprintf(stderr, "gc dolt-state ensure-project-id: database layer not reconciled: %v\n", errProjectIdentityDataAuthRequired) //nolint:errcheck
				}
			}
			if err != nil {
				fmt.Fprintf(stderr, "gc dolt-state ensure-project-id: %v\n", err) //nolint:errcheck
				return errExit
			}
			for _, line := range managedDoltProjectIDFields(report) {
				if _, writeErr := fmt.Fprintln(stdout, line); writeErr != nil {
					fmt.Fprintf(stderr, "gc dolt-state ensure-project-id: %v\n", writeErr) //nolint:errcheck
					return errExit
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&metadataPath, "metadata", "", "path to .beads/metadata.json")
	cmd.Flags().StringVar(&host, "host", "", "Dolt host")
	cmd.Flags().StringVar(&port, "port", "", "Dolt port")
	cmd.Flags().StringVar(&user, "user", "", "Dolt user")
	cmd.Flags().StringVar(&database, "database", "", "Dolt database")
	cmd.Flags().StringVar(&cityPath, "city", "", "city root (required for event emission)")
	_ = cmd.MarkFlagRequired("city")
	_ = cmd.MarkFlagRequired("metadata")
	_ = cmd.MarkFlagRequired("database")
	return cmd
}

func openProjectIdentityEventRecorder(cityPath string, stderr io.Writer) (events.Recorder, func()) {
	rec, err := openCityEventsLog(cityPath, io.Discard)
	if err != nil {
		fmt.Fprintf(stderr, "gc dolt-state ensure-project-id: events recorder unavailable: %v\n", err) //nolint:errcheck
		return events.Discard, func() {}
	}
	return rec, func() {
		_ = rec.Close()
	}
}

func ensureManagedDoltProjectIDWithRecorder(metadataPath, host, port, user, database string, cityPath string, rec events.Recorder) (managedDoltProjectIDReport, error) {
	return ensureManagedDoltProjectIDAtTarget(metadataPath, contract.DoltConnectionTarget{
		Host: host, Port: port, User: user, Database: database,
	}, cityPath, rec)
}

func ensureManagedDoltProjectIDAtTarget(metadataPath string, target contract.DoltConnectionTarget, cityPath string, rec events.Recorder) (managedDoltProjectIDReport, error) {
	metadataPath = strings.TrimSpace(metadataPath)
	if metadataPath == "" {
		return managedDoltProjectIDReport{}, fmt.Errorf("missing metadata path")
	}
	scopeRoot, err := scopeRootFromMetadataPath(metadataPath)
	if err != nil {
		return managedDoltProjectIDReport{}, err
	}
	target.Database = strings.TrimSpace(target.Database)
	target.Socket = strings.TrimSpace(target.Socket)
	target.Host = strings.TrimSpace(target.Host)
	target.Port = strings.TrimSpace(target.Port)
	target.User = strings.TrimSpace(target.User)
	database := target.Database
	if database == "" {
		return managedDoltProjectIDReport{}, fmt.Errorf("missing database")
	}

	fs := fsys.OSFS{}
	identityProjectID, identityOK, err := contract.ReadProjectIdentity(fs, scopeRoot)
	if err != nil {
		return managedDoltProjectIDReport{}, err
	}

	metadataProjectID, err := readManagedMetadataProjectID(metadataPath)
	if err != nil {
		return managedDoltProjectIDReport{}, err
	}
	metadataOK := metadataProjectID != ""

	// Pooled handle owned by internal/doltpool; do not Close.
	db, err := openScopeDoltDatabase(cityPath, scopeRoot, target, database)
	if err != nil {
		return managedDoltProjectIDReport{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		return managedDoltProjectIDReport{}, err
	}

	databaseProjectID, ok, err := readDatabaseProjectID(ctx, db)
	if err != nil {
		return managedDoltProjectIDReport{}, err
	}

	decision := decideReconcile(identityProjectID, identityOK, metadataProjectID, metadataOK, databaseProjectID, ok)
	seedL3 := func(ctx context.Context, projectID string) (bool, error) {
		return seedDatabaseProjectID(ctx, db, projectID)
	}
	return applyReconcileDecision(ctx, fs, scopeRoot, metadataPath, decision, cityPath, rec, seedL3)
}

// errProjectIdentityDataAuthRequired reports a provider-owned proxy whose
// endpoint record carries bd's control_proto marker: its data port speaks
// only bd's BDPROXY1 handshake, which gc cannot perform, so the reconcile
// has no SQL endpoint it may dial (see proxyendpoint.Record.RequiresDataAuth).
var errProjectIdentityDataAuthRequired = fmt.Errorf("provider-owned proxy data port requires bd's BDPROXY1 handshake: %w", proxyendpoint.ErrDataAuthRequired)

// projectIdentitySourceDataAuthRequired is the report source when the
// reconcile skipped every layer because the proxy's data port requires
// BDPROXY1; bd owns the project identity it wrote at init.
const projectIdentitySourceDataAuthRequired = "database_layer_not_reconciled"

// ensureProviderOwnedProjectID resolves the SQL endpoint bd persisted for the
// scope and reconciles the project identity against it. A proxy that requires
// BDPROXY1 on its data port is never dialed: the result is a report with
// Source projectIdentitySourceDataAuthRequired and no layer written.
func ensureProviderOwnedProjectID(metadataPath, cityPath, database, user string, processTable proxyendpoint.ProcessTable, rec events.Recorder) (managedDoltProjectIDReport, error) {
	target, err := resolveProviderOwnedProjectIdentityTargetWithProcessTable(metadataPath, cityPath, database, user, processTable)
	if errors.Is(err, errProjectIdentityDataAuthRequired) {
		return managedDoltProjectIDReport{Source: projectIdentitySourceDataAuthRequired, Layer: "none"}, nil
	}
	if err != nil {
		return managedDoltProjectIDReport{}, err
	}
	return ensureManagedDoltProjectIDAtTarget(metadataPath, target, cityPath, rec)
}

func resolveProviderOwnedProjectIdentityTargetWithProcessTable(metadataPath, cityPath, database, user string, processTable proxyendpoint.ProcessTable) (contract.DoltConnectionTarget, error) {
	scopeRoot, err := scopeRootFromMetadataPath(metadataPath)
	if err != nil {
		return contract.DoltConnectionTarget{}, err
	}
	target, err := contract.ResolveDoltConnectionTarget(fsys.OSFS{}, cityPath, scopeRoot)
	if err != nil {
		return contract.DoltConnectionTarget{}, fmt.Errorf("resolve provider-owned Dolt binding: %w", err)
	}
	if strings.EqualFold(strings.TrimSpace(target.DoltMode), "proxied-server") && target.Socket == "" && target.Port == "" {
		target, err = resolveLocalProxiedProjectIdentityTarget(scopeRoot, target, processTable)
		if err != nil {
			return contract.DoltConnectionTarget{}, err
		}
	}
	if target.Socket == "" && target.Port == "" {
		return contract.DoltConnectionTarget{}, fmt.Errorf("provider-owned Dolt binding for %s has no SQL endpoint", scopeRoot)
	}
	target.Database = strings.TrimSpace(database)
	if strings.TrimSpace(user) != "" {
		target.User = strings.TrimSpace(user)
	}
	return target, nil
}

func resolveLocalProxiedProjectIdentityTarget(scopeRoot string, target contract.DoltConnectionTarget, processTable proxyendpoint.ProcessTable) (contract.DoltConnectionTarget, error) {
	root, err := proxyendpoint.ProviderRoot(scopeRoot)
	if err != nil {
		return contract.DoltConnectionTarget{}, fmt.Errorf("resolve provider-owned proxy root for %s: %w", scopeRoot, err)
	}
	endpoint := proxyendpoint.Inspect(root, processTable)
	if !endpoint.Verdict.Live() {
		if endpoint.Err == nil {
			return contract.DoltConnectionTarget{}, fmt.Errorf("provider-owned proxy endpoint %s is not live (%s)", root, endpoint.Verdict)
		}
		return contract.DoltConnectionTarget{}, fmt.Errorf("provider-owned proxy endpoint %s is not live (%s): %w", root, endpoint.Verdict, endpoint.Err)
	}
	if endpoint.Record.RequiresDataAuth() {
		return contract.DoltConnectionTarget{}, fmt.Errorf("provider-owned proxy endpoint %s: %w", root, errProjectIdentityDataAuthRequired)
	}
	target.Host = proxyendpoint.Host
	target.Port = strconv.Itoa(endpoint.Record.Port)
	target.Socket = ""
	target.External = false
	return target, nil
}

func managedDoltProjectIDFields(report managedDoltProjectIDReport) []string {
	return []string{
		"project_id\t" + report.ProjectID,
		"metadata_updated\t" + strconv.FormatBool(report.MetadataUpdated),
		"database_updated\t" + strconv.FormatBool(report.DatabaseUpdated),
		"source\t" + report.Source,
		"identity_file_updated\t" + strconv.FormatBool(report.IdentityFileUpdated),
		"layer\t" + report.Layer,
	}
}

func scopeRootFromMetadataPath(metadataPath string) (string, error) {
	cleaned := filepath.Clean(strings.TrimSpace(metadataPath))
	if filepath.Base(cleaned) != "metadata.json" || filepath.Base(filepath.Dir(cleaned)) != ".beads" {
		return "", fmt.Errorf("metadata path %q is not <scope>/.beads/metadata.json", metadataPath)
	}
	return filepath.Dir(filepath.Dir(cleaned)), nil
}

func decideReconcile(l1 string, l1ok bool, l2 string, l2ok bool, l3 string, l3ok bool) reconcileDecision {
	if l1ok {
		switch {
		case l2ok && l3ok:
			switch {
			case l1 == l2 && l2 == l3:
				return reconcileDecision{Action: actionNoOp, ResolvedID: l1, Source: "match", Layer: "l1"}
			case l1 == l2 && l1 != l3:
				return reconcileDecision{Action: actionRefuseL1L3Mismatch, L1ID: l1, L2ID: l2, L3ID: l3}
			case l1 != l2 && l1 == l3:
				return reconcileDecision{Action: actionRepairL2, ResolvedID: l1, L1ID: l1, L2ID: l2, L3ID: l3, Source: "l2-repair", Layer: "l1", WriteL2: true}
			default:
				return reconcileDecision{Action: actionRefuseL1L3Mismatch, L1ID: l1, L2ID: l2, L3ID: l3}
			}
		case l2ok && !l3ok:
			if l1 == l2 {
				return reconcileDecision{Action: actionSeedL3, ResolvedID: l1, L1ID: l1, L2ID: l2, Source: "l3-seed", Layer: "l1", WriteL3: true}
			}
			return reconcileDecision{Action: actionRepairL2SeedL3, ResolvedID: l1, L1ID: l1, L2ID: l2, Source: "l2-repair-l3-seed", Layer: "l1", WriteL2: true, WriteL3: true}
		case !l2ok && l3ok:
			if l1 == l3 {
				return reconcileDecision{Action: actionSeedL2, ResolvedID: l1, L1ID: l1, L3ID: l3, Source: "l2-seed", Layer: "l1", WriteL2: true}
			}
			return reconcileDecision{Action: actionRefuseL1L3Mismatch, L1ID: l1, L3ID: l3}
		default:
			return reconcileDecision{Action: actionSeedL2L3, ResolvedID: l1, L1ID: l1, Source: "l2-l3-seed", Layer: "l1", WriteL2: true, WriteL3: true}
		}
	}

	switch {
	case l2ok && l3ok:
		if l2 == l3 {
			return reconcileDecision{Action: actionMigrateFromL2, ResolvedID: l2, L2ID: l2, L3ID: l3, Source: "l1-migrate-from-l2", Layer: "l2", WriteL1: true}
		}
		return reconcileDecision{Action: actionRefuseLegacyMismatch, L2ID: l2, L3ID: l3}
	case l2ok && !l3ok:
		return reconcileDecision{Action: actionMigrateL1SeedL3, ResolvedID: l2, L2ID: l2, Source: "l1-migrate-l3-seed", Layer: "l2", WriteL1: true, WriteL3: true}
	case !l2ok && l3ok:
		return reconcileDecision{Action: actionAdoptFromL3SeedL2, ResolvedID: l3, L3ID: l3, Source: "l1-adopt-l2-seed", Layer: "l3", WriteL1: true, WriteL2: true}
	default:
		return reconcileDecision{Action: actionGenerate, Source: "generated", Layer: "generated", WriteL1: true, WriteL2: true, WriteL3: true}
	}
}

func applyReconcileDecision(ctx context.Context, fs fsys.FS, scopeRoot string, metadataPath string, decision reconcileDecision, cityPath string, rec events.Recorder, seedL3 func(context.Context, string) (bool, error)) (managedDoltProjectIDReport, error) {
	report := managedDoltProjectIDReport{
		ProjectID: decision.ResolvedID,
		Source:    decision.Source,
		Layer:     decision.Layer,
	}

	switch decision.Action {
	case actionNoOp:
		return report, nil
	case actionRefuseL1L3Mismatch:
		return managedDoltProjectIDReport{}, formatL1L3MismatchError(decision.L1ID, decision.L3ID)
	case actionRefuseLegacyMismatch:
		return managedDoltProjectIDReport{}, formatLegacyL2L3MismatchError(decision.L2ID, decision.L3ID)
	case actionRepairL2:
		updated, err := writeManagedMetadataProjectID(metadataPath, decision.ResolvedID)
		if err != nil {
			return managedDoltProjectIDReport{}, err
		}
		report.MetadataUpdated = updated
		if updated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "cache_repair", "L2", decision.L2ID, decision.ResolvedID)
		}
		return report, nil
	case actionSeedL3:
		updated, err := seedL3(ctx, decision.ResolvedID)
		if err != nil {
			return managedDoltProjectIDReport{}, err
		}
		report.DatabaseUpdated = updated
		if updated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "cache_repair", "L3", "", decision.ResolvedID)
		}
		return report, nil
	case actionRepairL2SeedL3:
		metaUpdated, err := writeManagedMetadataProjectID(metadataPath, decision.ResolvedID)
		if err != nil {
			return managedDoltProjectIDReport{}, err
		}
		if metaUpdated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "cache_repair", "L2", decision.L2ID, decision.ResolvedID)
		}
		dbUpdated, err := seedL3(ctx, decision.ResolvedID)
		if err != nil {
			return managedDoltProjectIDReport{}, err
		}
		if dbUpdated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "cache_repair", "L3", "", decision.ResolvedID)
		}
		report.MetadataUpdated = metaUpdated
		report.DatabaseUpdated = dbUpdated
		return report, nil
	case actionSeedL2:
		updated, err := writeManagedMetadataProjectID(metadataPath, decision.ResolvedID)
		if err != nil {
			return managedDoltProjectIDReport{}, err
		}
		report.MetadataUpdated = updated
		if updated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "cache_repair", "L2", "", decision.ResolvedID)
		}
		return report, nil
	case actionSeedL2L3:
		metaUpdated, err := writeManagedMetadataProjectID(metadataPath, decision.ResolvedID)
		if err != nil {
			return managedDoltProjectIDReport{}, err
		}
		if metaUpdated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "cache_repair", "L2", "", decision.ResolvedID)
		}
		dbUpdated, err := seedL3(ctx, decision.ResolvedID)
		if err != nil {
			return managedDoltProjectIDReport{}, err
		}
		if dbUpdated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "cache_repair", "L3", "", decision.ResolvedID)
		}
		report.MetadataUpdated = metaUpdated
		report.DatabaseUpdated = dbUpdated
		return report, nil
	case actionMigrateFromL2:
		updated, err := writeProjectIdentityIfNeeded(fs, scopeRoot, decision.ResolvedID)
		if err != nil {
			return managedDoltProjectIDReport{}, err
		}
		report.IdentityFileUpdated = updated
		if updated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "migrated_from_metadata", "L1", "", decision.ResolvedID)
		}
		return report, nil
	case actionMigrateL1SeedL3:
		identityUpdated, err := writeProjectIdentityIfNeeded(fs, scopeRoot, decision.ResolvedID)
		if err != nil {
			return managedDoltProjectIDReport{}, err
		}
		if identityUpdated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "migrated_from_metadata", "L1", "", decision.ResolvedID)
		}
		dbUpdated, err := seedL3(ctx, decision.ResolvedID)
		if err != nil {
			return managedDoltProjectIDReport{}, err
		}
		if dbUpdated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "migrated_from_metadata", "L3", "", decision.ResolvedID)
		}
		report.IdentityFileUpdated = identityUpdated
		report.DatabaseUpdated = dbUpdated
		return report, nil
	case actionAdoptFromL3SeedL2:
		identityUpdated, err := writeProjectIdentityIfNeeded(fs, scopeRoot, decision.ResolvedID)
		if err != nil {
			return managedDoltProjectIDReport{}, err
		}
		if identityUpdated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "migrated_from_database", "L1", "", decision.ResolvedID)
		}
		metaUpdated, err := writeManagedMetadataProjectID(metadataPath, decision.ResolvedID)
		if err != nil {
			return managedDoltProjectIDReport{}, err
		}
		if metaUpdated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "migrated_from_database", "L2", "", decision.ResolvedID)
		}
		report.IdentityFileUpdated = identityUpdated
		report.MetadataUpdated = metaUpdated
		return report, nil
	case actionGenerate:
		projectID, err := generateLocalProjectID()
		if err != nil {
			return managedDoltProjectIDReport{}, err
		}
		identityUpdated, metaUpdated, dbUpdated, err := writeProjectIdentityToAllLayers(ctx, fs, scopeRoot, projectID, seedL3)
		if err != nil {
			return managedDoltProjectIDReport{}, err
		}
		report.ProjectID = projectID
		report.IdentityFileUpdated = identityUpdated
		report.MetadataUpdated = metaUpdated
		report.DatabaseUpdated = dbUpdated
		if identityUpdated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "generated", "L1", "", projectID)
		}
		if metaUpdated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "generated", "L2", "", projectID)
		}
		if dbUpdated {
			emitProjectIdentityStampedEvent(rec, cityPath, scopeRoot, "generated", "L3", "", projectID)
		}
		return report, nil
	default:
		return managedDoltProjectIDReport{}, fmt.Errorf("unknown project identity reconcile action %d", decision.Action)
	}
}

func emitProjectIdentityStampedEvent(rec events.Recorder, cityPath, scopeRoot, source, layer, oldID, newID string) {
	if rec == nil {
		return
	}
	payload := gcapi.ProjectIdentityStampedPayload{
		ScopeRoot: projectIdentityEventScopeRoot(cityPath, scopeRoot),
		Source:    source,
		Layer:     layer,
		OldID:     oldID,
		NewID:     newID,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	rec.Record(events.Event{
		Type:    events.ProjectIdentityStamped,
		Actor:   "gc dolt-state ensure-project-id",
		Subject: payload.ScopeRoot,
		Payload: data,
	})
}

func projectIdentityEventScopeRoot(cityPath, scopeRoot string) string {
	cityPath = strings.TrimSpace(cityPath)
	scopeRoot = strings.TrimSpace(scopeRoot)
	if cityPath == "" || scopeRoot == "" {
		return filepath.ToSlash(filepath.Clean(scopeRoot))
	}
	rel, err := filepath.Rel(filepath.Clean(cityPath), filepath.Clean(scopeRoot))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(filepath.Clean(scopeRoot))
	}
	if rel == "." {
		return ""
	}
	return filepath.ToSlash(rel)
}

func writeProjectIdentityIfNeeded(fs fsys.FS, scopeRoot string, id string) (bool, error) {
	existing, ok, err := contract.ReadProjectIdentity(fs, scopeRoot)
	if err != nil {
		return false, err
	}
	if ok {
		if existing == id {
			return false, nil
		}
		return false, fmt.Errorf("identity %s already has project.id %q, refusing to overwrite with %q", contract.ProjectIdentityPath(scopeRoot), existing, id)
	}
	if err := contract.WriteProjectIdentity(fs, scopeRoot, id); err != nil {
		return false, err
	}
	return true, nil
}

func writeProjectIdentityToAllLayers(ctx context.Context, fs fsys.FS, scopeRoot string, id string, seedL3 func(context.Context, string) (bool, error)) (l1Updated, l2Updated, l3Updated bool, err error) {
	l1Updated, err = writeProjectIdentityIfNeeded(fs, scopeRoot, id)
	if err != nil {
		return false, false, false, err
	}
	metadataPath := filepath.Join(scopeRoot, ".beads", "metadata.json")
	l2Updated, err = writeManagedMetadataProjectID(metadataPath, id)
	if err != nil {
		return l1Updated, false, false, err
	}
	l3Updated, err = seedL3(ctx, id)
	if err != nil {
		return l1Updated, l2Updated, false, err
	}
	return l1Updated, l2Updated, l3Updated, nil
}

func formatL1L3MismatchError(l1, l3 string) error {
	return fmt.Errorf(
		"PROJECT IDENTITY MISMATCH — refusing to connect:\n"+
			"  canonical "+projectIdentityProjectIDRef+" = %q\n"+
			"  database metadata._project_id              = %q\n"+
			"\n"+
			"The git-tracked identity does not match the database stamp. "+
			"The database may belong to a different rig, or the identity "+
			"file may have been changed without re-stamping the database. "+
			"Inspect both values and resolve manually before reconnecting.",
		l1, l3,
	)
}

func formatLegacyL2L3MismatchError(l2, l3 string) error {
	return fmt.Errorf(
		"LEGACY PROJECT IDENTITY MISMATCH — refusing to connect:\n"+
			"  metadata.json project_id      = %q\n"+
			"  database metadata._project_id  = %q\n"+
			"\n"+
			"This rig predates the canonical "+projectIdentityDisplayPath+" file. "+
			"The two legacy storage layers disagree, so we cannot safely "+
			"seed the canonical layer from either one. Inspect both values "+
			"and decide which is correct, then create "+projectIdentityDisplayPath+" "+
			"with the chosen value to unblock reconcile.",
		l2, l3,
	)
}

// managedDoltOpenDatabase returns the shared pooled *sql.DB for a managed
// Dolt database. The handle is owned by internal/doltpool — callers must
// NOT Close it. The previous per-call sql.Open+Close pattern here was the
// 2,618-TIME_WAIT hotspot (city-scale plan item 1.2).
func managedDoltOpenDatabase(host, port, user, database string) (*sql.DB, error) {
	return managedDoltOpenDatabaseAs(host, port, user, managedDoltPassword(), database)
}

// managedDoltOpenDatabaseAs is managedDoltOpenDatabase with an explicit
// password, for callers that resolved the account through doltauth. An empty
// user falls back to root: that is the account of a managed local Dolt, where
// nothing is configured.
func managedDoltOpenDatabaseAs(host, port, user, password, database string) (*sql.DB, error) {
	host = managedDoltConnectHost(host)
	port = strings.TrimSpace(port)
	if port == "" {
		return nil, fmt.Errorf("missing port")
	}
	user = strings.TrimSpace(user)
	if user == "" {
		user = "root"
	}
	database = strings.TrimSpace(database)
	if database == "" {
		return nil, fmt.Errorf("missing database")
	}
	return doltpool.Open(host, port, user, password, database)
}

func managedDoltOpenDatabaseSocket(socket, user, database string) (*sql.DB, error) {
	return managedDoltOpenDatabaseSocketAs(socket, user, managedDoltPassword(), database)
}

// managedDoltOpenDatabaseSocketAs is managedDoltOpenDatabaseSocket with an
// explicit password.
func managedDoltOpenDatabaseSocketAs(socket, user, password, database string) (*sql.DB, error) {
	socket = strings.TrimSpace(socket)
	if socket == "" {
		return nil, fmt.Errorf("missing socket")
	}
	user = strings.TrimSpace(user)
	if user == "" {
		user = "root"
	}
	database = strings.TrimSpace(database)
	if database == "" {
		return nil, fmt.Errorf("missing database")
	}
	return doltpool.OpenSocket(socket, user, password, database)
}

// openScopeDoltDatabase opens the pooled handle for a scope's resolved Dolt
// target as the account gc is configured to use there. The handle is owned by
// internal/doltpool; callers must NOT Close it.
func openScopeDoltDatabase(cityPath, scopeRoot string, target contract.DoltConnectionTarget, database string) (*sql.DB, error) {
	user, password := scopeDirectSQLAuth(cityPath, scopeRoot, target)
	if target.Socket != "" {
		return managedDoltOpenDatabaseSocketAs(target.Socket, user, password, database)
	}
	return managedDoltOpenDatabaseAs(target.Host, target.Port, user, password, database)
}

// scopeDirectSQLAuth returns the account gc's direct SQL helpers use against a
// scope's target. For an external server it is what doltauth resolves for the
// scope: GC_DOLT_USER, else the user bd recorded for the scope, and the
// password from GC_DOLT_PASSWORD, the scope's .beads/.env, or the credentials
// files. A managed local Dolt keeps its configured-nothing account: the
// target's user, or root, with the process's GC_DOLT_PASSWORD.
func scopeDirectSQLAuth(cityPath, scopeRoot string, target contract.DoltConnectionTarget) (user, password string) {
	if !target.External {
		return strings.TrimSpace(target.User), managedDoltPassword()
	}
	port, _ := strconv.Atoi(strings.TrimSpace(target.Port))
	auth := doltauth.Resolve(doltauth.AuthScopeRoot(cityPath, scopeRoot, target), strings.TrimSpace(target.User), strings.TrimSpace(target.Host), port)
	return auth.User, auth.Password
}

func readManagedMetadataProjectID(metadataPath string) (string, error) {
	data, err := os.ReadFile(metadataPath)
	if err != nil {
		return "", err
	}
	var meta map[string]any
	if err := json.Unmarshal(data, &meta); err != nil {
		return "", fmt.Errorf("parse metadata %s: %w", metadataPath, err)
	}
	raw, ok := meta["project_id"]
	if !ok || raw == nil {
		return "", nil
	}
	switch value := raw.(type) {
	case string:
		return strings.TrimSpace(value), nil
	default:
		projectID := strings.TrimSpace(fmt.Sprint(value))
		if projectID == "" || projectID == "<nil>" || strings.EqualFold(projectID, "null") {
			return "", nil
		}
		return projectID, nil
	}
}

func writeManagedMetadataProjectID(metadataPath, projectID string) (bool, error) {
	data, err := os.ReadFile(metadataPath)
	if err != nil {
		return false, err
	}
	var meta map[string]any
	if err := json.Unmarshal(data, &meta); err != nil {
		return false, fmt.Errorf("parse metadata %s: %w", metadataPath, err)
	}
	if strings.TrimSpace(fmt.Sprint(meta["project_id"])) == projectID {
		return false, nil
	}
	meta["project_id"] = projectID
	encoded, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return false, err
	}
	encoded = append(encoded, '\n')
	if err := os.WriteFile(metadataPath, encoded, 0o644); err != nil {
		return false, err
	}
	return true, nil
}

func seedDatabaseProjectID(ctx context.Context, db *sql.DB, projectID string) (bool, error) {
	existing, ok, err := readDatabaseProjectID(ctx, db)
	if err != nil {
		return false, err
	}
	if ok {
		if existing != projectID {
			return false, fmt.Errorf("database _project_id %q does not match desired %q", existing, projectID)
		}
		return false, nil
	}
	if err := ensureDatabaseMetadataTable(ctx, db); err != nil {
		return false, err
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO metadata (`key`, value) VALUES ('_project_id', ?) ON DUPLICATE KEY UPDATE value = VALUES(value)", projectID); err != nil {
		return false, fmt.Errorf("seed database _project_id: %w", err)
	}
	return true, nil
}

func ensureDatabaseMetadataTable(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS metadata (`key` VARCHAR(255) PRIMARY KEY, value LONGTEXT)")
	if err != nil {
		return fmt.Errorf("ensure metadata table: %w", err)
	}
	return nil
}

func generateLocalProjectID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "gc-local-" + hex.EncodeToString(buf), nil
}
