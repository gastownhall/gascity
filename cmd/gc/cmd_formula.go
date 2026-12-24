package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/executionevent"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/graphroute"
	"github.com/gastownhall/gascity/internal/graphv2"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/orders"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

func newFormulaCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "formula",
		Short: "Manage and inspect formulas",
		Long: `Manage and inspect formulas.

A formula is a reusable TOML method for how multi-step work should be done
(a bead is the work itself). See docs/reference/specs/formula-spec-v2.md for
the file format, the formulas v2 contract, and the [requires]
formula_compiler opt-in.`,
	}

	cmd.AddCommand(newFormulaListCmd(stdout, stderr))
	cmd.AddCommand(newFormulaShowCmd(stdout, stderr))
	cmd.AddCommand(newFormulaCatalogCmd(stdout, stderr))
	cmd.AddCommand(newFormulaCookCmd(stdout, stderr))
	cmd.AddCommand(newFormulaVersionCheckCmd(stdout, stderr))
	return cmd
}

func newFormulaListCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List available formulas",
		Long: `List all formulas available in the city's formula search paths.

Formulas are discovered from the well-known formulas/ directories of
city and rig pack layers, the city's own formulas/ directory, and the
rig-local formulas_dir directory. Later layers win for same-named
formulas.

With --rig, only that rig's scope is listed: the city layers beneath the
rig's own, the same search paths "gc formula show --rig" compiles against
and the supervisor's formulas route serves for scope_kind=rig. Without
--rig, every city and rig layer is listed.

Examples:
  gc formula list
  gc formula list --rig mo --json`,
		RunE: func(_ *cobra.Command, _ []string) error {
			cityPath, paths, rows, err := listFormulaRows(stderr)
			if err != nil {
				return formulaCommandError(stderr, "gc formula list", jsonOutput, err)
			}
			if jsonOutput {
				return writeCLIJSONLine(stdout, formulaListJSON{
					SchemaVersion: "1",
					OK:            true,
					CityPath:      cityPath,
					SearchPaths:   paths,
					Formulas:      rows,
					Summary:       formulaListSummaryJSON{Count: len(rows)},
				})
			}
			if len(paths) == 0 {
				_, _ = fmt.Fprintln(stdout, "No formula search paths configured.")
				return nil
			}
			if len(rows) == 0 {
				_, _ = fmt.Fprintln(stdout, "No formulas found.")
				return nil
			}

			for _, row := range rows {
				_, _ = fmt.Fprintln(stdout, row.Name)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSON")
	return cmd
}

func newFormulaShowCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "show <formula-name>",
		Short: "Show a compiled formula recipe",
		Long: `Compile and display a formula recipe.

By default, shows the recipe with {{variable}} placeholders intact.
Use --var to substitute variables and preview the resolved output.

When --rig is set (or cwd is inside a rig), rig-scoped formula_vars from
city.toml are shown as "(rig default=...)" alongside each applicable var.
An explicit --city pins city scope, which has no rig-scoped formula_vars.

Examples:
  gc formula show mol-feature
  gc formula show mol-feature --var title="Auth system" --var branch=main
  gc formula show mol-polecat-work --rig mo`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			varFlags, _ := cmd.Flags().GetStringArray("var")

			vars := make(map[string]string, len(varFlags))
			for _, v := range varFlags {
				key, value, ok := strings.Cut(v, "=")
				if ok && key != "" {
					vars[key] = value
				}
			}

			compileVars := vars

			cityPath, err := resolveCity()
			if err != nil {
				return formulaCommandError(stderr, "gc formula show", jsonOutput, err)
			}
			cfg, err := loadCityConfig(cityPath, stderr)
			if err != nil {
				return formulaCommandError(stderr, "gc formula show", jsonOutput, err)
			}
			scope, err := resolveFormulaScope(cfg, cityPath, stderr)
			if err != nil {
				return formulaCommandError(stderr, "gc formula show", jsonOutput, err)
			}
			searchPaths := scope.searchPaths
			rigVars := rigFormulaVarsForScope(cfg, cityPath)
			recipe, err := formula.CompileWithoutRuntimeVarValidation(cmd.Context(), name, searchPaths, compileVars)
			if err != nil {
				return formulaCommandError(stderr, "gc formula show", jsonOutput, err)
			}
			if len(vars) > 0 {
				if err := formula.ValidateProvidedVarDefs(recipe.Vars, vars); err != nil {
					return formulaCommandError(stderr, "gc formula show", jsonOutput, err)
				}
			}

			// Apply var substitution for display only when --var flags were provided.
			// Without explicit vars, placeholders stay intact per documented behavior.
			var displayVars map[string]string
			if len(vars) > 0 {
				displayVars = formula.ApplyDefaults(
					&formula.Formula{Vars: recipe.Vars},
					vars,
				)
			}

			if jsonOutput {
				return writeCLIJSONLine(stdout, formulaShowJSONFromRecipe(recipe, cityPath, scope, rigVars, vars, displayVars))
			}

			_, _ = fmt.Fprintf(stdout, "Formula: %s\n", recipe.Name)
			if recipe.Description != "" {
				desc := recipe.Description
				if len(displayVars) > 0 {
					desc = formula.Substitute(desc, displayVars)
				}
				_, _ = fmt.Fprintf(stdout, "Description: %s\n", desc)
			}
			if recipe.Phase != "" {
				_, _ = fmt.Fprintf(stdout, "Phase: %s\n", recipe.Phase)
			}
			if recipe.RootOnly {
				_, _ = fmt.Fprintln(stdout, "Root only: true")
			}
			if len(recipe.Vars) > 0 {
				names := make([]string, 0, len(recipe.Vars))
				for name := range recipe.Vars {
					names = append(names, name)
				}
				slices.Sort(names)

				requiredNames := make([]string, 0, len(names))
				optionalNames := make([]string, 0, len(names))
				for _, name := range names {
					def := recipe.Vars[name]
					if def != nil && def.Required {
						requiredNames = append(requiredNames, name)
						continue
					}
					optionalNames = append(optionalNames, name)
				}

				if len(requiredNames) > 0 {
					_, _ = fmt.Fprintln(stdout, "\nRequired vars:")
					for _, name := range requiredNames {
						def := recipe.Vars[name]
						var attrs []string
						if v, ok := rigVars[name]; ok {
							attrs = append(attrs, "rig default="+strconv.Quote(v))
						}
						attrStr := ""
						if len(attrs) > 0 {
							attrStr = " (" + strings.Join(attrs, ", ") + ")"
						}
						_, _ = fmt.Fprintf(stdout, "  {{%s}}: %s%s\n", name, def.Description, attrStr)
					}
				}
				if len(optionalNames) > 0 {
					header := "\nVariables:"
					if len(requiredNames) > 0 {
						header = "\nOptional vars:"
					}
					_, _ = fmt.Fprintln(stdout, header)
					for _, name := range optionalNames {
						def := recipe.Vars[name]
						var attrs []string
						if v, ok := rigVars[name]; ok {
							attrs = append(attrs, "rig default="+strconv.Quote(v))
						} else if def != nil && def.Default != nil {
							attrs = append(attrs, "default="+*def.Default)
						}
						attrStr := ""
						if len(attrs) > 0 {
							attrStr = " (" + strings.Join(attrs, ", ") + ")"
						}
						_, _ = fmt.Fprintf(stdout, "  {{%s}}: %s%s\n", name, def.Description, attrStr)
					}
				}
			}

			displayCount := len(recipe.Steps)
			for _, s := range recipe.Steps {
				if s.IsRoot {
					displayCount--
				}
			}
			_, _ = fmt.Fprintf(stdout, "\nSteps (%d):\n", displayCount)
			for i, step := range recipe.Steps {
				if step.IsRoot {
					continue
				}
				title := step.Title
				if len(displayVars) > 0 {
					title = formula.Substitute(title, displayVars)
				}

				typeStr := ""
				if step.Type != "" && step.Type != "task" {
					typeStr = fmt.Sprintf(" (%s)", step.Type)
				}

				var blockDeps []string
				for _, dep := range recipe.Deps {
					if dep.StepID == step.ID && dep.Type == "blocks" {
						blockDeps = append(blockDeps, dep.DependsOnID)
					}
				}
				depStr := ""
				if len(blockDeps) > 0 {
					depStr = fmt.Sprintf(" [needs: %s]", strings.Join(blockDeps, ", "))
				}

				connector := "├──"
				if i == len(recipe.Steps)-1 {
					connector = "└──"
				}

				_, _ = fmt.Fprintf(stdout, "  %s %s: %s%s%s\n", connector, step.ID, title, typeStr, depStr)
			}

			return nil
		},
	}

	cmd.Flags().StringArray("var", nil, "variable substitution for preview (key=value)")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSON")
	return cmd
}

func newFormulaCatalogCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:    "catalog",
		Short:  "List formulas opted into agent workflow discovery",
		Hidden: true,
		RunE: func(_ *cobra.Command, _ []string) error {
			cityPath, err := resolveCity()
			if err != nil {
				return formulaCommandError(stderr, "gc formula catalog", jsonOutput, err)
			}
			cfg, err := loadCityConfig(cityPath, stderr)
			if err != nil {
				return formulaCommandError(stderr, "gc formula catalog", jsonOutput, err)
			}
			scope, err := resolveFormulaScope(cfg, cityPath, stderr)
			if err != nil {
				return formulaCommandError(stderr, "gc formula catalog", jsonOutput, err)
			}
			entries, warnings := formulaCatalogEntries(scope.searchPaths)
			if jsonOutput {
				return writeCLIJSONLine(stdout, formulaCatalogJSONFromEntries(entries, warnings))
			}
			for _, warning := range warnings {
				_, _ = fmt.Fprintln(stderr, warning.Message)
			}
			for _, entry := range entries {
				_, _ = fmt.Fprintf(stdout, "%s\t%s\n", entry.Name, entry.Description)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSON")
	return cmd
}

type formulaListJSON struct {
	SchemaVersion string                 `json:"schema_version"`
	OK            bool                   `json:"ok"`
	CityPath      string                 `json:"city_path,omitempty"`
	SearchPaths   []string               `json:"search_paths"`
	Formulas      []formulaListRowJSON   `json:"formulas"`
	Summary       formulaListSummaryJSON `json:"summary"`
	Warnings      []jsonContractWarning  `json:"warnings,omitempty"`
}

type formulaListRowJSON struct {
	Name   string `json:"name"`
	Source string `json:"source,omitempty"`
}

type formulaListSummaryJSON struct {
	Count int `json:"count"`
}

type formulaCatalogJSON struct {
	SchemaVersion string                    `json:"schema_version"`
	OK            bool                      `json:"ok"`
	Formulas      []formulaCatalogEntryJSON `json:"formulas"`
	Summary       formulaListSummaryJSON    `json:"summary"`
	Warnings      []jsonContractWarning     `json:"warnings,omitempty"`
}

type formulaCatalogEntryJSON struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type formulaShowJSON struct {
	SchemaVersion string                `json:"schema_version"`
	OK            bool                  `json:"ok"`
	CityPath      string                `json:"city_path,omitempty"`
	Name          string                `json:"name"`
	Description   string                `json:"description,omitempty"`
	Metadata      map[string]any        `json:"metadata,omitempty"`
	Phase         string                `json:"phase,omitempty"`
	Pour          bool                  `json:"pour,omitempty"`
	RootOnly      bool                  `json:"root_only,omitempty"`
	SearchPaths   []string              `json:"search_paths"`
	Vars          []formulaVarJSON      `json:"vars,omitempty"`
	Steps         []formulaStepJSON     `json:"steps"`
	Deps          []formulaDepJSON      `json:"deps,omitempty"`
	ProvidedVars  map[string]string     `json:"provided_vars,omitempty"`
	Warnings      []jsonContractWarning `json:"warnings,omitempty"`
}

type formulaVarJSON struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Default     *string  `json:"default,omitempty"`
	RigDefault  *string  `json:"rig_default,omitempty"`
	Required    bool     `json:"required,omitempty"`
	Type        string   `json:"type,omitempty"`
	Pattern     string   `json:"pattern,omitempty"`
	Enum        []string `json:"enum,omitempty"`
}

type formulaStepJSON struct {
	ID          string            `json:"id"`
	Title       string            `json:"title,omitempty"`
	Description string            `json:"description,omitempty"`
	Notes       string            `json:"notes,omitempty"`
	Type        string            `json:"type,omitempty"`
	Priority    *int              `json:"priority,omitempty"`
	Labels      []string          `json:"labels,omitempty"`
	Assignee    string            `json:"assignee,omitempty"`
	IsRoot      bool              `json:"is_root,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

type formulaDepJSON struct {
	StepID      string `json:"step_id"`
	DependsOnID string `json:"depends_on_id"`
	Type        string `json:"type,omitempty"`
	Metadata    string `json:"metadata,omitempty"`
}

type jsonContractWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// listFormulaRows lists every city and rig layer, or only the --rig scope
// when one is named. A city that does not resolve or load lists nothing; an
// explicit --rig the city does not bind is an error, never an empty list.
func listFormulaRows(stderr io.Writer) (string, []string, []formulaListRowJSON, error) {
	cityPath, err := resolveCity()
	if err != nil {
		return "", nil, nil, nil
	}
	cfg, err := loadCityConfig(cityPath, stderr)
	if err != nil {
		return cityPath, nil, nil, nil
	}
	paths := formulaSearchPathsForList(cfg)
	if strings.TrimSpace(rigFlag) != "" {
		scope, err := resolveFormulaScope(cfg, cityPath, stderr)
		if err != nil {
			return cityPath, nil, nil, err
		}
		paths = scope.searchPaths
	}

	rows := formulaRowsForSearchPaths(paths)
	return cityPath, paths, rows, nil
}

func formulaRowsForSearchPaths(paths []string) []formulaListRowJSON {
	return formulaRowsForSearchPathsWithSource(formula.FSSource{}, paths)
}

func formulaRowsForSearchPathsWithSource(src formula.Source, paths []string) []formulaListRowJSON {
	winners := formula.ResolveAllWithSource(src, paths)

	names := make([]string, 0, len(winners))
	for name := range winners {
		names = append(names, name)
	}
	slices.Sort(names)

	rows := make([]formulaListRowJSON, 0, len(names))
	for _, name := range names {
		rows = append(rows, formulaListRowJSON{Name: name, Source: winners[name]})
	}
	return rows
}

func formulaCatalogEntries(searchPaths []string) ([]formulaCatalogEntryJSON, []jsonContractWarning) {
	parser := formula.NewParser(searchPaths...).SetSource(formula.SourceFromEnv())
	rows := formulaRowsForSearchPathsWithSource(parser.Source(), searchPaths)

	entries := make([]formulaCatalogEntryJSON, 0, len(rows))
	warnings := make([]jsonContractWarning, 0)
	for _, row := range rows {
		parsed, err := parser.ParseFile(row.Source)
		if err != nil {
			warnings = append(warnings, formulaCatalogWarning("formula_catalog_parse_failed", row.Name, err))
			continue
		}
		if parsed.Catalog == nil {
			continue
		}

		name := strings.TrimSpace(parsed.Catalog.Name)
		if name == "" {
			warnings = append(warnings, formulaCatalogWarning("formula_catalog_invalid_metadata", row.Name, fmt.Errorf("catalog.name is required")))
			continue
		}
		if name != row.Name {
			warnings = append(warnings, formulaCatalogWarning("formula_catalog_invalid_metadata", row.Name, fmt.Errorf("catalog.name %q must match formula name %q", name, row.Name)))
			continue
		}
		description := strings.TrimSpace(parsed.Catalog.Description)
		if description == "" {
			warnings = append(warnings, formulaCatalogWarning("formula_catalog_invalid_metadata", row.Name, fmt.Errorf("catalog.description is required")))
			continue
		}
		entries = append(entries, formulaCatalogEntryJSON{
			Name:        name,
			Description: description,
		})
	}

	slices.SortFunc(entries, func(a, b formulaCatalogEntryJSON) int {
		return strings.Compare(a.Name, b.Name)
	})
	return entries, warnings
}

func formulaCatalogWarning(code, name string, err error) jsonContractWarning {
	return jsonContractWarning{
		Code:    code,
		Message: fmt.Sprintf("skipping formula %q: %v", name, err),
	}
}

func formulaCatalogJSONFromEntries(entries []formulaCatalogEntryJSON, warnings []jsonContractWarning) formulaCatalogJSON {
	return formulaCatalogJSON{
		SchemaVersion: "1",
		OK:            true,
		Formulas:      entries,
		Summary:       formulaListSummaryJSON{Count: len(entries)},
		Warnings:      warnings,
	}
}

func formulaSearchPathsForList(cfg *config.City) []string {
	if cfg == nil {
		return nil
	}
	seen := make(map[string]struct{})
	var all []string
	add := func(paths []string) {
		for _, p := range paths {
			if _, ok := seen[p]; !ok {
				seen[p] = struct{}{}
				all = append(all, p)
			}
		}
	}
	add(cfg.FormulaLayers.City)
	for _, layers := range cfg.FormulaLayers.Rigs {
		add(layers)
	}
	return all
}

// orderFormulaSearchPaths returns the formula search paths for dispatching
// an order: the order's own scope (SearchPaths(a.Rig), which already
// embeds the city layers beneath any rig-specific ones), plus the order's
// own discovery layer appended last
// (highest priority) so a same-named formula co-located with the order
// still wins on a collision. a.FormulaLayer records where the ORDER FILE
// was found (for name-collision precedence when the same order name
// appears in multiple layers) — it is not the set of layers the order's
// FORMULA may live in. Order dispatch used to conflate the two, searching
// only a.FormulaLayer, so an order authored in one layer (e.g. the city's
// own orders/) could never dispatch a formula shipped by a different
// layer (e.g. an imported pack) even though gc formula list/show resolved
// it fine (#4378).
func orderFormulaSearchPaths(cfg *config.City, a orders.Order) []string {
	var searchPaths []string
	if cfg != nil {
		// Clone: SearchPaths hands back the stored slice, and
		// ComputeFormulaLayers grows those slices with append, so
		// appending in place could write through spare capacity into
		// cfg.FormulaLayers.
		searchPaths = slices.Clone(cfg.FormulaLayers.SearchPaths(a.Rig))
	}
	if a.FormulaLayer != "" {
		searchPaths = append(searchPaths, a.FormulaLayer)
	}
	return searchPaths
}

// printGraphV2Deprecations surfaces deprecated graph.v2 constructs (the legacy
// issue alias, #2941) found while preparing an invocation.
func printGraphV2Deprecations(stderr io.Writer, deprecations []string) {
	for _, d := range deprecations {
		fmt.Fprintf(stderr, "warning: %s\n", d) //nolint:errcheck
	}
}

func formulaCommandError(stderr io.Writer, command string, jsonOutput bool, err error) error {
	if err == nil || jsonOutput {
		return err
	}
	fmt.Fprintf(stderr, "%s: %v\n", command, err) //nolint:errcheck // best-effort stderr
	return errExit
}

func formulaShowJSONFromRecipe(recipe *formula.Recipe, cityPath string, scope formulaScope, rigVars, providedVars, displayVars map[string]string) formulaShowJSON {
	out := formulaShowJSON{
		SchemaVersion: "1",
		OK:            true,
		CityPath:      cityPath,
		Name:          recipe.Name,
		Description:   recipe.Description,
		Metadata:      recipe.Metadata,
		Phase:         recipe.Phase,
		Pour:          recipe.Pour,
		RootOnly:      recipe.RootOnly,
		SearchPaths:   scope.searchPaths,
		ProvidedVars:  providedVars,
	}
	if len(displayVars) > 0 {
		out.Description = formula.Substitute(out.Description, displayVars)
	}

	names := recipe.VariableNames()
	out.Vars = make([]formulaVarJSON, 0, len(names))
	for _, name := range names {
		def := recipe.Vars[name]
		if def == nil {
			out.Vars = append(out.Vars, formulaVarJSON{Name: name})
			continue
		}
		row := formulaVarJSON{
			Name:        name,
			Description: def.Description,
			Default:     def.Default,
			Required:    def.Required,
			Type:        def.Type,
			Pattern:     def.Pattern,
			Enum:        def.Enum,
		}
		if v, ok := rigVars[name]; ok {
			rigDefault := v
			row.RigDefault = &rigDefault
		}
		out.Vars = append(out.Vars, row)
	}

	out.Steps = make([]formulaStepJSON, 0, len(recipe.Steps))
	for _, step := range recipe.Steps {
		row := formulaStepJSON{
			ID:          step.ID,
			Title:       step.Title,
			Description: step.Description,
			Notes:       step.Notes,
			Type:        step.Type,
			Priority:    step.Priority,
			Labels:      step.Labels,
			Assignee:    step.Assignee,
			IsRoot:      step.IsRoot,
			Metadata:    step.Metadata,
		}
		if len(displayVars) > 0 {
			row.Title = formula.Substitute(row.Title, displayVars)
			row.Description = formula.Substitute(row.Description, displayVars)
			row.Notes = formula.Substitute(row.Notes, displayVars)
		}
		out.Steps = append(out.Steps, row)
	}

	out.Deps = make([]formulaDepJSON, 0, len(recipe.Deps))
	for _, dep := range recipe.Deps {
		out.Deps = append(out.Deps, formulaDepJSON{
			StepID:      dep.StepID,
			DependsOnID: dep.DependsOnID,
			Type:        dep.Type,
			Metadata:    dep.Metadata,
		})
	}
	return out
}

func newFormulaCookCmd(stdout, stderr io.Writer) *cobra.Command {
	var title string
	var vars []string
	var metadata []string
	var attach string
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "cook <formula-name>",
		Short: "Instantiate a formula into the current bead store",
		Long: `Compile and instantiate a formula as real beads in the current store.

This is a low-level workflow construction tool. It creates the formula root
and all compiled step beads without routing any work.

With --attach=<bead-id>, the given bead gains a blocking dependency on the
sub-DAG root, so it won't close until the sub-DAG completes. This is a
"blocks" dependency only, not a parent-child relationship — the sub-DAG
root does not become a child of the attached bead (gc bd list --parent
will not find it), and convoy auto-close, which watches parent-child
children and "tracks" members rather than blocks dependents, is not
triggered by the sub-DAG completing. This is the core primitive for
late-bound DAG expansion — any agent, script, or workflow step can call it
to expand a bead into a sub-workflow at runtime.

With --attach on a v2 formula — one declaring
[requires] formula_compiler = ">=2.0.0" — the invocation runs under a
per-source workflow lock and is idempotent: a repeat cook for the same
source bead reuses the live workflow instead of duplicating it, and a
conflicting live workflow from the same source is an error. A repeat
cook still writes its --meta pairs to the workflow root it reuses, under
the same lock, so the pairs of the last cook to take the lock are the
ones that stay, gc.exclude_claimants aside.

A --meta gc.exclude_claimants joins the claimant exclusions the cooked
beads inherit (the formula root's, the attach bead's and, when a v1
formula grafts onto a bead of a live workflow, that workflow root's)
instead of replacing them, on every arm: the root and every bead the
cook creates exclude all of those identities. A repeat cook joins its
value with the live root's members; beads created under the root from
then on inherit the union, and beads that already exist keep their own.

On a city that serves the graph class from its own [storage] binding, most
of --attach is NOT SUPPORTED YET, in city and rig scope alike, and refuses
rather than serving. A graft is graph class whatever the formula's version —
every bead it creates carries gc.root_bead_id — so the sub-DAG belongs in
the binding while the blocking dependency belongs beside the attach bead,
and a split city cannot have both:

  * attach bead in the city's WORK ledger — refused. Writing the sub-DAG
    beside it strands graph-class beads in the work store, which gc storage
    status reports and exits non-zero on; writing it into the binding leaves
    the work store holding a blocks row naming an id it cannot resolve,
    which never clears. Representing that block across the store boundary
    needs a cross-class membership edge: ga-2orlf.
  * attach bead in the BINDING, v2 (graph.v2) formula — refused. It
    normalizes its target into a synthetic input convoy, which is a work
    bead that can live in neither store; its membership edge to the target
    would be cross-class. Same remedy: ga-2orlf.
  * attach bead in the BINDING, v1 formula — served. The sub-DAG and its
    blocking dependency are both written to the binding.
  * attach bead in a RIG's own store (RIG scope: --rig, GC_RIG, or a cwd
    inside a rig) — refused for a work bead, for the city work ledger's
    reason: every graph bead of every rig lives in the binding, so a rig's
    own store holds only work. Launch the formula against the bead with
    gc sling <target> <bead> --on <formula> instead. The one graft served
    there is a v1 formula onto a graph bead of a tree created before the
    rig's graph beads moved to the binding, which extends that tree where
    it lives; a v2 formula is refused, because it starts a new workflow
    root in the binding and its attach edge would cross stores.

Single-store cities are unaffected: --attach behaves exactly as it always
has, in every scope. If an earlier cook already stranded beads in a split
city's work store, copy them into the binding with
` + storageRecoveryInstruction() + `.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cityPath, err := resolveCity()
			if err != nil {
				return formulaCommandError(stderr, "gc formula cook", jsonOutput, err)
			}
			cfg, err := loadCityConfig(cityPath, stderr)
			if err != nil {
				return formulaCommandError(stderr, "gc formula cook", jsonOutput, err)
			}
			scope, err := resolveFormulaScope(cfg, cityPath, stderr)
			if err != nil {
				return formulaCommandError(stderr, "gc formula cook", jsonOutput, err)
			}
			store, err := openStoreAtForCity(scope.storeRoot, cityPath)
			if err != nil {
				return formulaCommandError(stderr, "gc formula cook", jsonOutput, err)
			}
			// store is the scope's work store; the convoy and invocation calls below
			// take it as the work class.
			storeWork := beads.WorkStore{Store: store}
			// A graph.v2 cook materializes a workflow root and its steps, and
			// every one of those beads is GRAPH class (molecule.Instantiate
			// stamps gc.root_bead_id on each member of a graph pour). On a city
			// whose graph class is served by its own binding, creating them
			// through the scope store mints them in the WORK ledger under the
			// work prefix — the stranded-infrastructure-bead shape that is fatal
			// to boot. The scope store still answers the work-class beads the
			// cook touches: the synthetic input convoy and, on the --attach arms,
			// the attach bead. resolveGraphStore returns the exact store value it
			// was handed on every city that relocates nothing, so a single-store
			// cook runs against the one store it always did.
			//
			// The --attach arms do not use this: a graft follows its PARENT,
			// not its class, so they route by the attach bead's id instead —
			// see attachStore below. Following the parent is only sound when
			// the parent's store may hold graph-class beads, which on a split
			// city means the binding at every scope (the S4 placement rule),
			// or a rig store still holding a pre-S4 tree;
			// attachGraftClassRefusal is the gate that keeps the two rules
			// from contradicting each other.
			graphStore := resolveGraphStore(cliStorageRoutes(cityPath), store, cfg, cityPath, nil)

			cookVars := parseFormulaVars(vars)

			// Parse --meta before any bead exists so a malformed flag, or a key the
			// bead store would refuse, refuses the cook write-free: before
			// PrepareInvocation can mint a synthetic input convoy, and before any
			// root, step or blocking dependency is written, on whichever arm runs
			// below. The non-attach arms' class-must-not-flip guard
			// (cookMetaClassFlip) also judges it against the recipe root before
			// anything is cooked, so a refused stamp leaves no molecule behind.
			rootMeta, err := parseMetadataArgs(metadata)
			if err != nil {
				return formulaCommandError(stderr, "gc formula cook", jsonOutput, err)
			}

			if attach != "" {
				isGraphFormula, _, err := graphv2.IsGraphV2Formula(args[0], scope.searchPaths)
				if err != nil {
					return formulaCommandError(stderr, "gc formula cook", jsonOutput, fmt.Errorf("load formula %q: %w", args[0], err))
				}
				// A graft is a TWO-ENDED edge, so the arm that can serve it runs
				// WHOLE against the store that holds the ATTACH BEAD, resolved
				// by id — parent read, sub-DAG materialization and the blocking
				// dep alike. That is what keeps the edge co-resident: move only
				// the sub-DAG root and the other store records a `blocks` row
				// naming an id it cannot resolve, which no backend rejects (bd
				// passes a cross-prefix target through as an external ref;
				// SQLite's deps table has no foreign key) and which every Ready
				// implementation reads as a blocker that never clears. That is
				// the dangling edge #5150 reproduced as "attach bead gc-1 is
				// not Ready after the whole workflow closed", and it is not
				// re-shipped here.
				//
				// The arm that can serve it is the V1 one. The graph.v2 arm
				// cannot, and refuses — see the block on isGraphFormula below.
				//
				// Every city that relocates nothing, and every split city whose
				// attach bead is work resident, gets back the exact store value
				// resolveFormulaScope opened, so attachStore != store is
				// precisely "the class binding holds this bead".
				attachStore, err := classRoutedStoreForID(cityPath, attach, store)
				if err != nil {
					return formulaCommandError(stderr, "gc formula cook", jsonOutput, err)
				}
				// The other half of co-residence, and it applies to BOTH arms:
				// keeping the graft beside a WORK-resident attach bead keeps the
				// edge resolvable and mints graph-class beads in the work
				// ledger, which is a stranded write. Neither placement is
				// expressible on a split city, so the graft is refused before
				// either arm runs — see formula_cook_attach_class.go, ga-99xhy.
				// The scope root travels with the store because a rig scope has
				// one more served shape than the city: a graft onto a graph node
				// of a tree the rig minted before S4 follows that tree in the
				// rig's store until the rig is imported.
				if err := attachGraftClassRefusal(cityPath, scope.storeRoot, attach, store, attachStore); err != nil {
					return formulaCommandError(stderr, "gc formula cook", jsonOutput, err)
				}
				if isGraphFormula {
					if attachStore != store {
						// REFUSED, not routed, and not silently redirected: a
						// graph.v2 invocation normalizes its target into an
						// input convoy (PrepareInvocation ->
						// NormalizeInputConvoy -> CreateSingleItemInputConvoy),
						// and a synthetic input convoy is a WORK bead by
						// explicit classification (coordclass.Classify). For an
						// attach bead the class binding owns there is nowhere to
						// put it:
						//
						//   - in the binding: a work-class bead born in the
						//     infra ledger, which the migration's own equality
						//     invariant says never happens — the rule
						//     drainUnitConvoyStore states for the drain's unit
						//     convoy, and graphv2's own
						//     TestSyntheticInputConvoyIsWorkClassAndCoResidentWithItsTarget
						//     asserts for this one;
						//   - in the work ledger: NormalizeInputConvoy cannot
						//     read the target there at all, and the convoy's one
						//     `tracks` edge to it is cross-class, which
						//     convoy.TrackItemIn refuses with
						//     ErrMemberNotCoResident even when the graph class
						//     handle is named.
						//
						// So the missing piece is a cross-class MEMBERSHIP edge,
						// which is a production mechanism rather than routing:
						// ga-2orlf. Refusing costs nobody a capability — on a
						// city without this routing the same invocation dies
						// with "formulas v2 target <id> not found" — and the two
						// alternatives are both silent: mis-homing the convoy,
						// or emitting a run whose execution.work_associated is
						// dropped because the projection's work leg reads a
						// convoy the work ledger never held (DepList answers
						// EMPTY there, not an error).
						//
						// The v1 arm below is unaffected and DOES serve this
						// bead: PrepareInvocation returns before
						// NormalizeInputConvoy for a non-graph formula, so it
						// mints no convoy and the whole graft is co-resident.
						return formulaCommandError(stderr, "gc formula cook", jsonOutput, fmt.Errorf(
							"--attach %s: %s is owned by the relocated class binding, and a graph.v2 formula's synthetic input convoy is a work bead — it can live neither there (a work-class bead in the infra ledger) nor in the work ledger (its `tracks` edge to %s would be cross-class, which convoy.TrackItemIn refuses); grafting a graph.v2 formula onto a class-owned bead needs a cross-class membership edge: ga-2orlf. A v1 formula attaches to %s today",
							attach, attach, attach, attach))
					}
					// A rig-resident attach bead that passed the class gate is a
					// graph node of a pre-S4 rig tree. A graph.v2 pour is a NEW
					// root, which the placement rule puts in the binding, so its
					// attach edge would cross stores: refused, naming the v1 arm
					// that extends the tree in place.
					placement := graphPlacementForScope(cliStorageRoutes(cityPath), cfg, cityPath, formulaCookGraphScope(scope), store)
					if placement != store {
						return formulaCommandError(stderr, "gc formula cook", jsonOutput, rigAttachGraphV2Refusal(attach))
					}
					// Past all three refusals only a single-store city reaches
					// here, so the placement store IS store: this arm runs on the
					// one store it always did, and its execution-fact legs are
					// the same value — the root, its steps and the input convoy
					// are all minted here.
					storeRef := workflowStoreRefForDir(scope.storeRoot, cityPath, loadedCityName(cfg, cityPath), cfg)
					var result *molecule.Result
					var syntheticInputConvoyID string
					// wired is set once the attach bead blocks on a live workflow
					// root. From then on this invocation has started a workflow,
					// so a later failure (the --meta stamp) must not close the
					// input convoy that workflow tracks.
					wired := false
					err := sourceworkflow.WithLock(cmd.Context(), cityPath, sourceWorkflowLockScopeForStoreRef(cityPath, cfg, scope.storeRoot, storeRef), attach, func() error {
						inv, err := graphv2.PrepareInvocation(cmd.Context(), storeWork, args[0], scope.searchPaths, attach, cookVars)
						if err != nil {
							return fmt.Errorf("prepare formulas v2 invocation: %w", err)
						}
						// PrepareInvocation may have minted a synthetic input convoy for a
						// bare bead target; capture it so a post-prepare failure below can
						// close it instead of stranding an open claim-attracting bead.
						syntheticInputConvoyID = inv.InputConvoy
						printGraphV2Deprecations(stderr, inv.Deprecations)
						cookVars = inv.Vars
						recipe, err := formula.CompileWithoutRuntimeVarValidation(cmd.Context(), args[0], scope.searchPaths, cookVars)
						if err != nil {
							return fmt.Errorf("compile: %w", err)
						}
						if err := molecule.ValidateRecipeRuntimeVars(recipe, molecule.Options{Title: title, Vars: cookVars}); err != nil {
							return fmt.Errorf("validate runtime vars: %w", err)
						}
						graphRootKey := stampFormulaCookGraphV2Root(recipe, args[0], inv.InputConvoy, cookVars)
						if err := decorateFormulaCookGraphV2Recipe(recipe, cookVars, storeRef, scope.rig, store, loadedCityName(cfg, cityPath), cityPath, cfg); err != nil {
							return fmt.Errorf("decorate formulas v2 recipe: %w", err)
						}
						if graphRootKey != "" {
							unlock := graphv2.LockKey(graphRootKey)
							defer unlock()
						}
						if err := closeFormulaCookFailedGraphV2Roots(store, recipe); err != nil {
							return err
						}
						existing, err := existingFormulaCookGraphV2Root(store, recipe)
						if err != nil {
							return err
						}
						if existing != nil {
							result = existing
							wired, err = wireFormulaCookGraphV2AttachRoot(store, attach, result.RootID, rootMeta)
							return err
						}
						if roots, err := formulaCookLiveInputConvoyGraphRoots(store, inv.InputConvoy, graphRootKey); err != nil {
							return err
						} else if len(roots) > 0 {
							return &sourceworkflow.ConflictError{
								SourceBeadID: attach,
								WorkflowIDs:  sourceworkflow.BlockingWorkflowIDs(roots),
							}
						}
						// store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
						if roots, err := sourceworkflow.ListLiveRoots(beads.GraphMolecule(beads.GraphStore{Store: store}), attach, storeRef, storeRef); err != nil {
							return fmt.Errorf("checking live workflows for %s: %w", attach, err)
						} else if len(roots) > 0 {
							return &sourceworkflow.ConflictError{
								SourceBeadID: attach,
								WorkflowIDs:  sourceworkflow.BlockingWorkflowIDs(roots),
							}
						}
						source, err := store.Get(attach)
						if err != nil {
							return fmt.Errorf("attach bead %s: %w", attach, err)
						}
						// The root carries the input convoy's claimant exclusions, the
						// attach bead's among them, as a slung workflow's root does.
						if err := graphv2.StampInputExclusions(recipe, storeWork, cookVars); err != nil {
							return fmt.Errorf("stamp input exclusions: %w", err)
						}
						result, err = molecule.Instantiate(cmd.Context(), beads.GraphMolecule(beads.GraphStore{Store: placement}), recipe, molecule.Options{
							Title:            title,
							Vars:             cookVars,
							IdempotencyKey:   graphRootKey,
							PriorityOverride: cloneFormulaCookPriority(source.Priority),
							RootMetadata:     formulaCookRootExclusion(rootMeta),
						})
						if err != nil {
							if cleanupErr := closeFormulaCookFailedGraphV2Roots(store, recipe); cleanupErr != nil {
								return errors.Join(err, cleanupErr)
							}
							return err
						}
						emitFormulaCookExecutionFacts(store, storeWork, cityPath, result, stderr)
						wired, err = wireFormulaCookGraphV2AttachRoot(store, attach, result.RootID, rootMeta)
						return err
					})
					if err != nil {
						// A failure before the workflow is wired discards the
						// invocation: close the synthetic input convoy it minted (the
						// success path threads the convoy into the started workflow,
						// so err == nil never reaches here). A failed --meta stamp
						// comes after the wiring, when the live workflow tracks that
						// convoy, so it stays open.
						if !wired {
							graphv2.CloseSyntheticInputConvoy(storeWork, syntheticInputConvoyID, attach)
						}
						return formulaCommandError(stderr, "gc formula cook", jsonOutput, err)
					}
					if jsonOutput {
						if err := writeCLIJSONLineOrErr(stdout, stderr, "gc formula cook", formulaCookJSONResult{
							SchemaVersion:  "1",
							OK:             true,
							Formula:        args[0],
							Mode:           "attach",
							AttachBeadID:   attach,
							RootID:         result.RootID,
							WorkflowRootID: result.RootID,
							Created:        result.Created,
							IDMapping:      result.IDMapping,
						}); err != nil {
							return err
						}
						_ = pokeControlDispatch(cityPath)
						return nil
					}
					_, _ = fmt.Fprintf(stdout, "Attached: %s -> %s (root: %s)\n", attach, result.RootID, result.RootID)
					_, _ = fmt.Fprintf(stdout, "Root: %s\n", result.RootID)
					_, _ = fmt.Fprintf(stdout, "Created: %d\n", result.Created)
					_ = pokeControlDispatch(cityPath)
					return nil
				}

				// Non-graph formula: PrepareInvocation returns before
				// NormalizeInputConvoy, so this call mints no input convoy and
				// the store it is handed only has to be able to LOAD the
				// formula. That is exactly why this arm can serve a class-owned
				// attach bead when the graph.v2 arm above cannot.
				inv, err := graphv2.PrepareInvocation(cmd.Context(), storeWork, args[0], scope.searchPaths, attach, cookVars)
				if err != nil {
					return formulaCommandError(stderr, "gc formula cook", jsonOutput, fmt.Errorf("prepare formulas v2 invocation: %w", err))
				}
				printGraphV2Deprecations(stderr, inv.Deprecations)
				cookVars = inv.Vars
				recipe, err := formula.CompileWithoutRuntimeVarValidation(cmd.Context(), args[0], scope.searchPaths, cookVars)
				if err != nil {
					return formulaCommandError(stderr, "gc formula cook: compile", jsonOutput, err)
				}
				graphRootKey := ""
				if inv.InputConvoy != "" {
					graphRootKey = stampFormulaCookGraphV2Root(recipe, args[0], inv.InputConvoy, cookVars)
				}

				// molecule.Attach reads the attach bead, materializes the
				// sub-DAG and writes the blocking dep through ONE store, so it
				// is handed the one that HOLDS the attach bead. That is the
				// whole of the two-store attach this arm can express: the edge
				// stays co-resident, and the sub-DAG follows its parent rather
				// than its class. See the attachStore comment above for the
				// half that is still deferred.
				//
				// The execution-fact emit below stays on `store`: it resolves
				// its own graph leg through resolveGraphStore, which already
				// names the binding, and its work leg is only read for an input
				// convoy this arm never mints.
				result, err := molecule.Attach(cmd.Context(), moleculeClassTarget(recipe, attachStore, attachStore), recipe, attach, molecule.AttachOptions{
					Title:          title,
					Vars:           cookVars,
					IdempotencyKey: graphRootKey,
					RootMetadata:   formulaCookRootExclusion(rootMeta),
				})
				if err != nil {
					return formulaCommandError(stderr, "gc formula cook: attach", jsonOutput, err)
				}
				emitAttachedFormulaCookExecutionFacts(store, cfg, cityPath, result.WorkflowRootID, stderr)
				// molecule.Attach materialized the sub-DAG through attachStore, so
				// the --meta stamp goes through it too: on a split city whose
				// binding owns the attach bead, the scope store has never held the
				// root and a stamp addressed there fails after the graft already
				// exists.
				if err := stampFormulaCookRootMetadata(attachStore, result.RootID, rootMeta); err != nil {
					// This arm has no idempotency key, so a caller that retries
					// the failed cook grafts a second sub-DAG.
					err = fmt.Errorf("sub-DAG %s is attached to %s, but --meta was not applied; cooking again attaches another sub-DAG, so set it with gc bd update %s --set-metadata: %w", result.RootID, attach, result.RootID, err)
					return formulaCommandError(stderr, "gc formula cook", jsonOutput, err)
				}

				if jsonOutput {
					if err := writeCLIJSONLineOrErr(stdout, stderr, "gc formula cook", formulaCookJSONResult{
						SchemaVersion:  "1",
						OK:             true,
						Formula:        args[0],
						Mode:           "attach",
						AttachBeadID:   attach,
						RootID:         result.RootID,
						WorkflowRootID: result.WorkflowRootID,
						Created:        result.Created,
					}); err != nil {
						return err
					}
					_ = pokeControlDispatch(cityPath)
					return nil
				}
				_, _ = fmt.Fprintf(stdout, "Attached: %s -> %s (root: %s)\n", attach, result.RootID, result.WorkflowRootID)
				_, _ = fmt.Fprintf(stdout, "Root: %s\n", result.RootID)
				_, _ = fmt.Fprintf(stdout, "Created: %d\n", result.Created)

				// Poke control dispatcher to pick up new beads
				_ = pokeControlDispatch(cityPath)
				return nil
			}

			cookRoutes := cliStorageRoutes(cityPath)

			isGraphFormula, _, err := graphv2.IsGraphV2Formula(args[0], scope.searchPaths)
			if err != nil {
				return formulaCommandError(stderr, "gc formula cook", jsonOutput, fmt.Errorf("load formula %q: %w", args[0], err))
			}
			inv, err := graphv2.PrepareInvocation(cmd.Context(), storeWork, args[0], scope.searchPaths, "", cookVars)
			if err != nil {
				return formulaCommandError(stderr, "gc formula cook", jsonOutput, fmt.Errorf("prepare formulas v2 invocation: %w", err))
			}
			printGraphV2Deprecations(stderr, inv.Deprecations)
			cookVars = inv.Vars

			var result *molecule.Result
			// rootStore is the store the cooked root ended up in, so the --meta
			// stamp below lands on the bead it just created rather than on a
			// store that has never held it. Both branches below assign it.
			var rootStore beads.Store
			if isGraphFormula {
				// This arm writes molecule.Cook's sequence out rather than
				// calling molecule.CookChoosingStore, and it needs all three
				// capabilities that function's doc comment names as absent: the
				// idempotency key is derived from the compiled recipe
				// (stampFormulaCookGraphV2Root), the graph lock must stay held
				// past the instantiate for the --meta stamp below, and the recipe
				// is decorated through the store that will own it.
				//
				// Stamp the run root with its store/scope identity before
				// instantiating, exactly as the --attach branch does via
				// decorateFormulaCookGraphV2Recipe. Without it a standalone-cooked
				// graph.v2 run root carries no gc.root_store_ref/gc.scope_kind, and
				// the dashboard run-detail projection rejects the whole run with 422
				// invalid_snapshot (sr-xz9f).
				storeRef := workflowStoreRefForDir(scope.storeRoot, cityPath, loadedCityName(cfg, cityPath), cfg)
				recipe, err := formula.CompileWithoutRuntimeVarValidation(cmd.Context(), args[0], scope.searchPaths, cookVars)
				if err != nil {
					return formulaCommandError(stderr, "gc formula cook: compile", jsonOutput, err)
				}
				if err := molecule.ValidateRecipeRuntimeVars(recipe, molecule.Options{Title: title, Vars: cookVars}); err != nil {
					return formulaCommandError(stderr, "gc formula cook", jsonOutput, err)
				}
				// One rule for both arms: the classifier picks the store, and it
				// answers ClassGraph for every graph.v2 pour (the compiler stamps
				// gc.kind=workflow on the root). The recipe is decorated through
				// the store that will own it, so the root's identity metadata is
				// written where the root lands.
				rootStore = moleculeClassStore(recipe, store, graphStore)
				if flip := cookMetaClassFlip(recipe, rootMeta, routesClassHolds(cookRoutes, rootStore)); flip != nil {
					return formulaCommandError(stderr, "gc formula cook", jsonOutput, cookMetaFlipError(args[0], flip))
				}
				graphRootKey := stampFormulaCookGraphV2Root(recipe, args[0], inv.InputConvoy, cookVars)
				if err := decorateFormulaCookGraphV2Recipe(recipe, cookVars, storeRef, scope.rig, rootStore, loadedCityName(cfg, cityPath), cityPath, cfg); err != nil {
					return formulaCommandError(stderr, "gc formula cook", jsonOutput, fmt.Errorf("decorate formulas v2 recipe: %w", err))
				}
				if graphRootKey != "" {
					unlock := graphv2.LockKey(graphRootKey)
					defer unlock()
				}
				result, err = molecule.Instantiate(cmd.Context(), moleculeClassTarget(recipe, rootStore, rootStore), recipe, molecule.Options{
					Title:          title,
					Vars:           cookVars,
					IdempotencyKey: graphRootKey,
					RootMetadata:   formulaCookRootExclusion(rootMeta),
				})
				if err != nil {
					return formulaCommandError(stderr, "gc formula cook", jsonOutput, err)
				}
				emitFormulaCookExecutionFacts(rootStore, storeWork, cityPath, result, stderr)
			} else {
				// The legacy compiler still emits a graph-class root for a
				// root-only formula: `phase = "vapor"` (or no [[steps]]) compiles
				// to a root stamped gc.kind=wisp, which is coordclass.Classify's
				// first arm. Asking the classifier instead of asking which
				// compiler ran is what keeps such a wisp out of the work ledger,
				// where it would read as a stranded infrastructure bead and stop
				// boot. A v1 POURED molecule classifies as work and stays exactly
				// where it always was.
				opts := molecule.Options{Title: title, Vars: cookVars, RootMetadata: formulaCookRootExclusion(rootMeta)}
				var err error
				var refused error
				var target beads.MoleculeTarget
				result, target, err = molecule.CookChoosingStore(cmd.Context(), args[0], scope.searchPaths, opts, func(recipe *formula.Recipe) beads.MoleculeTarget {
					chosen := moleculeClassStore(recipe, store, graphStore)
					// The chooser runs after compile and before instantiate:
					// the one point where the root's class and its store are
					// both known and nothing has been written. A nil store
					// stops the cook; the refusal is reported below.
					if flip := cookMetaClassFlip(recipe, rootMeta, routesClassHolds(cookRoutes, chosen)); flip != nil {
						refused = cookMetaFlipError(args[0], flip)
						return beads.MoleculeTarget{}
					}
					return moleculeClassTarget(recipe, chosen, chosen)
				})
				rootStore = target
				if refused != nil {
					return formulaCommandError(stderr, "gc formula cook", jsonOutput, refused)
				}
				if err != nil {
					return formulaCommandError(stderr, "gc formula cook", jsonOutput, err)
				}
			}

			if err := stampFormulaCookRootMetadata(rootStore, result.RootID, rootMeta); err != nil {
				return formulaCommandError(stderr, "gc formula cook", jsonOutput, err)
			}

			if jsonOutput {
				return writeCLIJSONLineOrErr(stdout, stderr, "gc formula cook", formulaCookJSONResult{
					SchemaVersion: "1",
					OK:            true,
					Formula:       args[0],
					Mode:          "cook",
					RootID:        result.RootID,
					Created:       result.Created,
					IDMapping:     result.IDMapping,
				})
			}
			_, _ = fmt.Fprintf(stdout, "Root: %s\n", result.RootID)
			_, _ = fmt.Fprintf(stdout, "Created: %d\n", result.Created)
			keys := make([]string, 0, len(result.IDMapping))
			for stepID := range result.IDMapping {
				keys = append(keys, stepID)
			}
			slices.Sort(keys)
			for _, stepID := range keys {
				_, _ = fmt.Fprintf(stdout, "%s -> %s\n", stepID, result.IDMapping[stepID])
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&title, "title", "t", "", "override root bead title")
	cmd.Flags().StringArrayVar(&vars, "var", nil, "variable substitution for formula (key=value, repeatable)")
	cmd.Flags().StringArrayVar(&metadata, "meta", nil, "set root bead metadata after cook (key=value, repeatable)")
	cmd.Flags().StringVar(&attach, "attach", "", "attach sub-DAG to existing bead (bead gains blocking dep on sub-DAG root)")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "output JSONL summary")
	return cmd
}

// emitFormulaCookExecutionFacts projects the cooked run's execution facts from
// the two stores that own them: the graph store holds the root and its steps,
// the work store holds the tracks edges of the input convoy the root names.
// Wrapping one store as both legs reads the convoy out of the ledger it does not
// live in; on a city that relocates nothing the two arguments are the same value.
func emitFormulaCookExecutionFacts(graphStore beads.Store, workStore beads.WorkStore, cityPath string, result *molecule.Result, stderr io.Writer) {
	if result == nil || !result.GraphWorkflow {
		return
	}
	if err := executionevent.EmitCurrent(openCityRecorderAt(cityPath, stderr), beads.GraphStore{Store: graphStore}, workStore, result.RootID, "formula-cook"); err != nil {
		fmt.Fprintf(stderr, "warning: gc formula cook: projecting execution facts for %s: %v\n", result.RootID, err) //nolint:errcheck // successful cook is preserved
	}
}

func emitAttachedFormulaCookExecutionFacts(store beads.Store, _ *config.City, cityPath, workflowRootID string, stderr io.Writer) {
	stores := cliStores(cityPath, store)
	if err := executionevent.EmitCurrent(openCityRecorderAt(cityPath, stderr), stores.Graph(), stores.Work(), workflowRootID, "formula-cook"); err != nil {
		fmt.Fprintf(stderr, "warning: gc formula cook: projecting execution facts for %s: %v\n", workflowRootID, err) //nolint:errcheck // successful attach is preserved
	}
}

type formulaCookJSONResult struct {
	SchemaVersion  string            `json:"schema_version"`
	OK             bool              `json:"ok"`
	Formula        string            `json:"formula"`
	Mode           string            `json:"mode"`
	AttachBeadID   string            `json:"attach_bead_id,omitempty"`
	RootID         string            `json:"root_id"`
	WorkflowRootID string            `json:"workflow_root_id,omitempty"`
	Created        int               `json:"created"`
	IDMapping      map[string]string `json:"id_mapping,omitempty"`
}

// formulaCookRootExclusion returns the --meta gc.exclude_claimants pair as the
// root metadata a cook materializes with, or nil when --meta names no
// exclusion. molecule unites it with the formula root's members (and, on the
// graph.v2 attach arm, the input's) and hands the union to every bead it
// creates, atomically with their creation; written only by the --meta stamp
// after the cook, it would reach the root alone.
func formulaCookRootExclusion(meta map[string]string) map[string]string {
	value, ok := meta[beadmeta.ExcludeClaimantsMetadataKey]
	if !ok {
		return nil
	}
	return map[string]string{beadmeta.ExcludeClaimantsMetadataKey: value}
}

// stampFormulaCookRootMetadata writes the --meta pairs onto the cooked root
// through the store that holds it. An empty map writes nothing. A
// gc.exclude_claimants pair joins the members the root already carries (its
// formula's, its input's, an earlier cook's) instead of replacing them, since
// every bead created under the root later inherits the root's set.
func stampFormulaCookRootMetadata(store beads.Store, rootID string, meta map[string]string) error {
	if len(meta) == 0 {
		return nil
	}
	key := beadmeta.ExcludeClaimantsMetadataKey
	if value, ok := meta[key]; ok {
		root, err := store.Get(rootID)
		if err != nil {
			return fmt.Errorf("reading root %s %s: %w", rootID, key, err)
		}
		if union := beadmeta.UnionExcludedClaimants(root.Metadata[key], value); union != "" {
			meta = maps.Clone(meta)
			meta[key] = union
		}
	}
	if err := store.SetMetadataBatch(rootID, meta); err != nil {
		return fmt.Errorf("setting root metadata on %s: %w", rootID, err)
	}
	return nil
}

func stampFormulaCookGraphV2Root(recipe *formula.Recipe, formulaName, inputConvoyID string, vars map[string]string) string {
	if recipe == nil || len(recipe.Steps) == 0 || strings.TrimSpace(inputConvoyID) == "" {
		return ""
	}
	root := &recipe.Steps[0]
	if root.Metadata == nil {
		root.Metadata = make(map[string]string)
	}
	rootKey := graphv2.RootKey(inputConvoyID, formulaName, vars, "formula-cook", "")
	root.Metadata[beadmeta.InputConvoyIDMetadataKey] = inputConvoyID
	root.Metadata[beadmeta.Graphv2RootKeyMetadataKey] = rootKey
	if metadata := graphv2.RuntimeVarsMetadata(vars); metadata != "" {
		root.Metadata[graphv2.RuntimeVarsMetadataKey] = metadata
	}
	return rootKey
}

func decorateFormulaCookGraphV2Recipe(recipe *formula.Recipe, vars map[string]string, storeRef, rigContext string, store beads.Store, cityName, cityPath string, cfg *config.City) error {
	// cook does not route the workflow root to an agent, but rig-scoped step
	// targets still need the invocation's rig context to resolve — the same
	// context sling derives from its entry agent's qualified name. A rig-scoped
	// rootStoreRef already supplies that context through the store-scope
	// fallback in DecorateGraphWorkflowRecipeWithDefaultBinding (#4175); thread
	// the already-resolved formulaScope.rig in explicitly as well so the cook
	// call site states the rig context directly instead of relying solely on the
	// store-ref encoding (empty QualifiedName so the root stays unrouted;
	// MetadataOnly mirrors the no-session default binding).
	defaultRoute := graphroute.GraphRouteBinding{RigContext: strings.TrimSpace(rigContext), MetadataOnly: true}
	// store is the caller's graph/scope store, not the sessions class: graphroute resolves session targets through it, as it always has (typed-store T9(d)).
	return graphroute.DecorateGraphWorkflowRecipeWithDefaultBinding(recipe, graphroute.GraphWorkflowRouteVars(recipe, vars), "", "formula-cook", "", storeRef, defaultRoute, beads.SessionStore{Store: store}, cityName, cfg, cliGraphrouteDeps(cityPath))
}

// wireFormulaCookGraphV2AttachRoot makes the attach bead block on the graph.v2
// workflow root, then stamps the --meta pairs on that root. Its caller holds the
// per-source workflow lock, so overlapping cooks of one source stamp in the
// order they held it and the last cook's pairs are the ones that stay. wired
// reports that the blocking dependency is in place: the workflow is live from
// then on, and a failed stamp leaves it attached.
func wireFormulaCookGraphV2AttachRoot(store beads.Store, attachBeadID, rootID string, meta map[string]string) (wired bool, err error) {
	if err := ensureFormulaCookAttachDep(store, attachBeadID, rootID); err != nil {
		return false, err
	}
	if err := stampFormulaCookRootMetadata(store, rootID, meta); err != nil {
		return true, fmt.Errorf("workflow %s is attached to %s, but --meta was not applied; set it with gc bd update %s --set-metadata: %w", rootID, attachBeadID, rootID, err)
	}
	return true, nil
}

func ensureFormulaCookAttachDep(store beads.Store, attachBeadID, rootID string) error {
	if store == nil || strings.TrimSpace(attachBeadID) == "" || strings.TrimSpace(rootID) == "" {
		return nil
	}
	deps, err := store.DepList(attachBeadID, "down")
	if err != nil {
		return fmt.Errorf("checking attach dependency %s -> %s: %w", attachBeadID, rootID, err)
	}
	for _, dep := range deps {
		if dep.IssueID == attachBeadID && dep.DependsOnID == rootID && dep.Type == "blocks" {
			return nil
		}
	}
	if err := store.DepAdd(attachBeadID, rootID, "blocks"); err != nil {
		return fmt.Errorf("wiring attach dependency %s -> %s: %w", attachBeadID, rootID, err)
	}
	return nil
}

func formulaCookLiveInputConvoyGraphRoots(store beads.Store, inputConvoyID, allowedRootKey string) ([]beads.Bead, error) {
	inputConvoyID = strings.TrimSpace(inputConvoyID)
	if store == nil || inputConvoyID == "" {
		return nil, nil
	}
	matches, err := store.ListByMetadata(map[string]string{beadmeta.InputConvoyIDMetadataKey: inputConvoyID}, 0)
	if err != nil {
		return nil, fmt.Errorf("checking live graph roots for input convoy %s: %w", inputConvoyID, err)
	}
	allowedRootKey = strings.TrimSpace(allowedRootKey)
	roots := make([]beads.Bead, 0, len(matches))
	for _, root := range matches {
		if root.Status == "closed" || !sourceworkflow.IsWorkflowRoot(root) {
			continue
		}
		if root.Metadata[beadmeta.FormulaContractMetadataKey] != beadmeta.FormulaContractGraphV2 {
			continue
		}
		if allowedRootKey != "" && strings.TrimSpace(root.Metadata[beadmeta.Graphv2RootKeyMetadataKey]) == allowedRootKey {
			continue
		}
		roots = append(roots, root)
	}
	slices.SortFunc(roots, func(a, b beads.Bead) int {
		return strings.Compare(a.ID, b.ID)
	})
	return roots, nil
}

func closeFormulaCookFailedGraphV2Roots(store beads.Store, recipe *formula.Recipe) error {
	// store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
	storeMolecule := beads.GraphMolecule(beads.GraphStore{Store: store})
	if store == nil || recipe == nil || len(recipe.Steps) == 0 {
		return nil
	}
	key := strings.TrimSpace(recipe.Steps[0].Metadata[beadmeta.Graphv2RootKeyMetadataKey])
	if key == "" {
		return nil
	}
	matches, err := sourceworkflow.KeyedRoots(storeMolecule, beadmeta.Graphv2RootKeyMetadataKey, key)
	if err != nil {
		return fmt.Errorf("looking up failed formulas v2 roots for key %s: %w", key, err)
	}
	for _, root := range matches {
		if root.Status == "closed" || root.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" {
			continue
		}
		if _, err := sourceworkflow.CloseWorkflowSubtree(storeMolecule, root.ID); err != nil {
			return fmt.Errorf("closing failed formulas v2 root %s: %w", root.ID, err)
		}
	}
	return nil
}

func existingFormulaCookGraphV2Root(store beads.Store, recipe *formula.Recipe) (*molecule.Result, error) {
	if store == nil || recipe == nil || len(recipe.Steps) == 0 {
		return nil, nil
	}
	key := strings.TrimSpace(recipe.Steps[0].Metadata[beadmeta.Graphv2RootKeyMetadataKey])
	if key == "" {
		return nil, nil
	}
	// store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
	matches, err := sourceworkflow.KeyedRoots(beads.GraphMolecule(beads.GraphStore{Store: store}), beadmeta.Graphv2RootKeyMetadataKey, key)
	if err != nil {
		return nil, fmt.Errorf("looking up formulas v2 root key %s: %w", key, err)
	}
	if len(matches) == 0 {
		return nil, nil
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("formulas v2 root key %s has multiple live roots: %s, %s", key, matches[0].ID, matches[1].ID)
	}
	rootStep := recipe.RootStep()
	idMapping := map[string]string{}
	if rootStep != nil {
		idMapping[rootStep.ID] = matches[0].ID
	}
	return &molecule.Result{
		RootID:        matches[0].ID,
		GraphWorkflow: true,
		IDMapping:     idMapping,
	}, nil
}

func cloneFormulaCookPriority(priority *int) *int {
	if priority == nil {
		return nil
	}
	clone := *priority
	return &clone
}

func parseFormulaVars(varFlags []string) map[string]string {
	if len(varFlags) == 0 {
		return nil
	}
	vars := make(map[string]string, len(varFlags))
	for _, v := range varFlags {
		key, value, ok := strings.Cut(v, "=")
		if ok && key != "" {
			vars[key] = value
		}
	}
	if len(vars) == 0 {
		return nil
	}
	return vars
}

// cookMetaClassFlip is the `gc formula cook --meta` door onto the one
// class-must-not-flip guard (coordclass.CheckFlip). The stamp lands on the
// cooked root, whose shape before the stamp is the recipe root (Steps[0]); holds
// is what the store the root is about to be minted in holds. A v1 poured root
// is minted in the work store, so `--meta gc.root_bead_id=…` (or gc.kind=wisp)
// would make it a graph-class bead there — the stranded row the audit's R3
// reproduced, after which every routed gc command refused. A single-store city
// holds nil and is never refused.
func cookMetaClassFlip(recipe *formula.Recipe, meta map[string]string, holds []coordclass.Class) *coordclass.Flip {
	if len(meta) == 0 {
		return nil
	}
	var root beads.Bead
	if recipe != nil && len(recipe.Steps) > 0 {
		step := recipe.Steps[0]
		root = beads.Bead{Type: step.Type, Labels: step.Labels, Metadata: step.Metadata}
		if root.Type == "" {
			root.Type = "task"
		}
	}
	return coordclass.CheckFlip(root, coordclass.Mutation{SetMetadata: meta}.Apply(root), holds)
}

// cookMetaFlipError renders a refused --meta stamp.
func cookMetaFlipError(formulaName string, flip *coordclass.Flip) error {
	return fmt.Errorf("%s", classFlipRefusalText(fmt.Sprintf("--meta on the root of %q", formulaName), flip))
}

// parseMetadataArgs parses --meta key=value pairs. It refuses a pair with no
// "=" or an empty key, and a key the bead store would refuse
// (beadmeta.ValidateKey): bd and native Dolt reject such a key on the stamp's
// SetMetadataBatch, which runs only after the cook has written its beads.
func parseMetadataArgs(items []string) (map[string]string, error) {
	if len(items) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(items))
	for _, item := range items {
		key, value, ok := strings.Cut(item, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("invalid metadata %q (want key=value)", item)
		}
		if err := beadmeta.ValidateKey(key); err != nil {
			return nil, fmt.Errorf("invalid metadata %q: %w", item, err)
		}
		out[key] = value
	}
	return out, nil
}

// formulaScope is the resolved rig/city context for a formula invocation.
// searchPaths falls back to city-level layers when the rig has no
// rig-specific entry (see FormulaLayers.SearchPaths).
type formulaScope struct {
	storeRoot   string
	searchPaths []string
	// rig is the resolved rig name ("" for city scope). Rig-scoped formula
	// steps need this context to resolve bare rig-scoped targets during cook.
	rig string
}

// formulaCookGraphScope names the graph scope a formula invocation runs in.
func formulaCookGraphScope(scope formulaScope) graphScope {
	if scope.rig != "" {
		return rigGraphScope(scope.rig)
	}
	return cityGraphScope()
}

// resolveFormulaScope determines the rig (if any) under which a formula
// invocation should run. Priority: --rig flag > explicit --city flag >
// GC_RIG env > enclosing rig from cwd > city. The GC_RIG tier mirrors
// resolveBdScopeTarget (cmd_bd.go): the controller sets GC_RIG reliably,
// while cwd detection fails for pool/polecat worktrees under
// .gc/worktrees/, which are not inside the registered rig.Path.
func resolveFormulaScope(cfg *config.City, cityPath string, stderr io.Writer) (formulaScope, error) {
	if name := strings.TrimSpace(rigFlag); name != "" {
		rig, ok := rigByName(cfg, name)
		if !ok {
			return formulaScope{}, fmt.Errorf("rig %q not found", name)
		}
		if strings.TrimSpace(rig.Path) == "" {
			return formulaScope{}, fmt.Errorf("rig %q is declared but has no path binding — run `gc rig add <dir> --name %s` to bind it", rig.Name, rig.Name)
		}
		return rigFormulaScope(cfg, cityPath, rig), nil
	}

	// An explicit --city pins city scope, symmetric with explicit --rig: a
	// deliberate city scope must never be silently downgraded to a rig store
	// by GC_RIG env or cwd auto-detection below. GC_RIG is ambient on every
	// controller-spawned agent, so without this pin `gc --city X formula
	// cook` lands on a rig store. (gastownhall/gascity#3410 did the same for
	// `gc bd`.)
	if strings.TrimSpace(cityFlag) != "" {
		return formulaScope{storeRoot: cityPath, searchPaths: cfg.FormulaLayers.City}, nil
	}

	gcRigDiscarded := ""
	if gcRig := strings.TrimSpace(os.Getenv("GC_RIG")); gcRig != "" {
		if rig, ok := rigByName(cfg, gcRig); ok && strings.TrimSpace(rig.Path) != "" {
			return rigFormulaScope(cfg, cityPath, rig), nil
		}
		// GC_RIG names an unknown or unbound rig. Unlike an explicit --rig
		// (which errors on the identical value), we do not fail: falling
		// through to cwd/city keeps formula commands working from agents
		// whose GC_RIG names a rig this city does not bind. The discard must
		// not be silent though — record it and warn below, naming the scope
		// actually used.
		gcRigDiscarded = gcRig
	}

	scope := formulaScope{
		storeRoot:   cityPath,
		searchPaths: cfg.FormulaLayers.City,
	}
	scopeDesc := "city"
	if cwd, err := os.Getwd(); err == nil {
		// resolveRigForDir already filters unbound rigs (see
		// rig_scope_resolution.go), so a true return guarantees rig.Path is
		// non-empty.
		if rig, ok, rerr := resolveRigForDir(cfg, cityPath, cwd); rerr != nil {
			return formulaScope{}, rerr
		} else if ok {
			scope = rigFormulaScope(cfg, cityPath, rig)
			scopeDesc = fmt.Sprintf("%q rig", rig.Name)
		}
	}

	if gcRigDiscarded != "" {
		fmt.Fprintf(stderr, "gc formula: warning: GC_RIG=%q does not name a bound rig in this city; ignoring it and using the %s scope instead (the same value via --rig would error)\n", gcRigDiscarded, scopeDesc) //nolint:errcheck // best-effort stderr
	}

	return scope, nil
}

func rigFormulaScope(cfg *config.City, cityPath string, rig config.Rig) formulaScope {
	return formulaScope{
		storeRoot:   resolveStoreScopeRoot(cityPath, rig.Path),
		searchPaths: cfg.FormulaLayers.SearchPaths(rig.Name),
		rig:         rig.Name,
	}
}

// rigFormulaVarsForScope returns rig-scoped formula var defaults for the
// active scope (honoring --rig, explicit --city, GC_RIG env, and cwd — same
// priority as resolveFormulaScope). Returns an empty map when no rig context
// is active so callers can treat the result as read-only annotations without
// nil checks. No stderr warning here for a discarded GC_RIG: this is always
// called alongside resolveFormulaScope (see newFormulaShowCmd), which
// already warns once for the same condition.
func rigFormulaVarsForScope(cfg *config.City, cityPath string) map[string]string {
	if cfg == nil {
		return map[string]string{}
	}
	if name := strings.TrimSpace(rigFlag); name != "" {
		if rig, ok := rigByName(cfg, name); ok {
			return cloneStringMap(rig.FormulaVars)
		}
		return map[string]string{}
	}
	// Symmetric with resolveFormulaScope: an explicit --city pins city scope,
	// which has no rig-scoped formula vars.
	if strings.TrimSpace(cityFlag) != "" {
		return map[string]string{}
	}
	if gcRig := strings.TrimSpace(os.Getenv("GC_RIG")); gcRig != "" {
		if rig, ok := rigByName(cfg, gcRig); ok && strings.TrimSpace(rig.Path) != "" {
			return cloneStringMap(rig.FormulaVars)
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		if rig, ok, rerr := resolveRigForDir(cfg, cityPath, cwd); rerr == nil && ok {
			return cloneStringMap(rig.FormulaVars)
		}
	}
	return map[string]string{}
}

// formulaVersionCheckResult holds the output for --json mode.
type formulaVersionCheckResult struct {
	SchemaVersion string `json:"schema_version"`
	BeadID        string `json:"bead_id"`
	FormulaName   string `json:"formula_name"`
	BeadHash      string `json:"bead_hash"`
	DiskHash      string `json:"disk_hash"`
	Match         bool   `json:"match"`
	FormulaPath   string `json:"formula_path,omitempty"`
}

func newFormulaVersionCheckCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "version-check <bead-id>",
		Short: "Check if a bead's formula matches the current on-disk version",
		Long: `Compare the formula content hash stored on a molecule/workflow bead
against the current on-disk formula file. Exits 0 if they match, 1 if
they diverge.

The bead must have gc.formula_hash metadata (set during instantiation).
The formula is located via the bead's Ref field and the current formula
search paths.

Use this to detect whether a running session's formula has been updated
since it was spawned.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			beadID := args[0]

			cityPath, err := resolveCity()
			if err != nil {
				return err
			}
			cfg, err := loadCityConfig(cityPath, stderr)
			if err != nil {
				return err
			}
			scope, err := resolveFormulaScope(cfg, cityPath, stderr)
			if err != nil {
				return err
			}

			store, err := openStoreAtForCity(scope.storeRoot, cityPath)
			if err != nil {
				return err
			}
			// version-check's subject is a molecule/workflow bead, which is the
			// graph class: on a city that relocates graph, every root this
			// command is about is minted in the binding and the scope store has
			// never held it. Reading it there reported "not found" for a live
			// root — a by-id read answering about the wrong ledger, which is
			// the same defect the `gc bd` by-id surface exists to close.
			// classRoutedStoreForID returns the exact store value passed in on
			// every city that relocates nothing.
			store, err = classRoutedStoreForID(cityPath, beadID, store)
			if err != nil {
				return err
			}

			bead, err := store.Get(beadID)
			if err != nil {
				return fmt.Errorf("reading bead %s: %w", beadID, err)
			}

			beadHash := bead.Metadata[beadmeta.FormulaHashMetadataKey]
			if beadHash == "" {
				return fmt.Errorf("bead %s has no gc.formula_hash metadata (created before hash tracking)", beadID)
			}

			formulaName := bead.Ref
			if formulaName == "" {
				return fmt.Errorf("bead %s has no Ref (formula name)", beadID)
			}

			recipe, err := formula.Compile(cmd.Context(), formulaName, scope.searchPaths, nil)
			if err != nil {
				return fmt.Errorf("compiling formula %q from disk: %w", formulaName, err)
			}

			diskHash := recipe.ContentHash
			match := beadHash == diskHash

			result := formulaVersionCheckResult{
				SchemaVersion: "1",
				BeadID:        beadID,
				FormulaName:   formulaName,
				BeadHash:      beadHash,
				DiskHash:      diskHash,
				Match:         match,
				FormulaPath:   recipe.FormulaSource,
			}

			switch {
			case jsonOutput:
				if err := writeCLIJSONLine(stdout, result); err != nil {
					return err
				}
			case match:
				_, _ = fmt.Fprintf(stdout, "✓ formula %s: bead %s matches on-disk version (hash %s)\n", formulaName, beadID, beadHash[:12])
			default:
				_, _ = fmt.Fprintf(stdout, "✗ formula %s: bead %s DIVERGES from on-disk version\n", formulaName, beadID)
				_, _ = fmt.Fprintf(stdout, "  bead hash: %s\n", beadHash)
				_, _ = fmt.Fprintf(stdout, "  disk hash: %s\n", diskHash)
				if result.FormulaPath != "" {
					_, _ = fmt.Fprintf(stdout, "  formula path: %s\n", result.FormulaPath)
				}
			}

			if !match {
				return errExit
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&jsonOutput, "json", false, "output result as JSON")
	return cmd
}
