package config

import (
	"cmp"
	"strings"
)

// Provenance fields that say who wrote an option setting.
const (
	optionDefaultsField = "option_defaults" // MapKeyLayer
	optionFlagsField    = "option_flags"    // MapKeyLayer
	schemaDefaultsField = "schema_defaults" // MapKeyLayer, defaults a config's options_schema declares
	resumeCommandField  = "resume_command"  // FieldLayer
	commandField        = "command"         // FieldLayer
	acpCommandField     = "acp_command"     // FieldLayer
)

// schemaLayerSuffix marks the layer of an option value as the default in that
// layer's options_schema. It ranks below every layer of the chain.
const schemaLayerSuffix = ".options_schema"

// Layers outside the provider chain.
const (
	agentLayerPrefix  = "agents."
	sessionLayer      = "session override"
	workBeadLayer     = "work bead"
	workspaceLayer    = "workspace"
	startCommandLayer = "workspace.start_command"
)

// ProviderProvenance records the layer that contributed each field of a
// ResolvedProvider. Populated during ResolveProviderChain. Per-field
// granularity for scalars and per-map-key granularity for additive maps
// (Env, PermissionModes, OptionDefaults). Per-segment granularity for
// args (Args ++ ArgsAppend) is captured via ArgsSegments.
//
// Design: engdocs/design/provider-inheritance.md §Provenance data model.
//
// This is v1 — tracks field-level attribution sufficient for
// `gc config explain --provider <name>` to answer "which layer set X".
// Future extensions (per-options-schema-entry attribution, per-args-
// segment highlighting in explain UI) slot in without breaking callers.
type ProviderProvenance struct {
	// Chain is the resolved ancestry from leaf (index 0) to root (index
	// len-1). Duplicates ResolvedProvider.Chain for convenience.
	Chain []HopIdentity

	// FieldLayer maps field name (TOML/API snake_case) → the layer that
	// contributed that field's final value. Layers use the form
	//   "providers.<name>"  for custom providers
	//   "builtin:<name>"    for built-in ancestors
	// Only populated for fields that vary across layers; unset means the
	// field took its zero value or was not exercised.
	FieldLayer map[string]string

	// MapKeyLayer maps field name → (key → layer). Used for additive
	// maps where different keys may come from different layers. Example:
	//   FieldLayer["option_defaults"] is unset;
	//   MapKeyLayer["option_defaults"]["permission_mode"] = "builtin:codex"
	//   MapKeyLayer["option_defaults"]["effort"] = "providers.codex-max"
	// "option_flags" does the same for ResolvedProvider.OptionFlags. A key an
	// agent sets has the layer "agents.<name>" once ResolveProvider merged the
	// agent.
	MapKeyLayer map[string]map[string]string
}

// compareLayers orders two layers: negative when a is more specific than b.
func (p ProviderProvenance) compareLayers(a, b string) int {
	return cmp.Compare(p.layerRank(a), p.layerRank(b))
}

// layerRank numbers the layers from the most specific one: a session override,
// the agent, then the chain from leaf to root. Any other layer comes last.
func (p ProviderProvenance) layerRank(layer string) int {
	if layer == sessionLayer {
		return -2
	}
	if strings.HasPrefix(layer, agentLayerPrefix) {
		return -1
	}
	for i, hop := range p.Chain {
		if provenanceSource(hop) == layer {
			return i
		}
	}
	return len(p.Chain)
}

// setFieldLayer attributes a scalar field to a layer.
func (p *ProviderProvenance) setFieldLayer(field, layer string) {
	if p.FieldLayer == nil {
		p.FieldLayer = make(map[string]string)
	}
	p.FieldLayer[field] = layer
}

// setMapKeyLayer attributes one key of a map field to a layer.
func (p *ProviderProvenance) setMapKeyLayer(field, key, layer string) {
	if p.MapKeyLayer == nil {
		p.MapKeyLayer = make(map[string]map[string]string)
	}
	if p.MapKeyLayer[field] == nil {
		p.MapKeyLayer[field] = make(map[string]string)
	}
	p.MapKeyLayer[field][key] = layer
}

// clone returns a deep copy of the provenance so callers cannot mutate
// the cached value.
func (p ProviderProvenance) clone() ProviderProvenance {
	out := ProviderProvenance{}
	if p.Chain != nil {
		out.Chain = append([]HopIdentity(nil), p.Chain...)
	}
	if p.FieldLayer != nil {
		out.FieldLayer = make(map[string]string, len(p.FieldLayer))
		for k, v := range p.FieldLayer {
			out.FieldLayer[k] = v
		}
	}
	if p.MapKeyLayer != nil {
		out.MapKeyLayer = make(map[string]map[string]string, len(p.MapKeyLayer))
		for k, inner := range p.MapKeyLayer {
			cp := make(map[string]string, len(inner))
			for k2, v := range inner {
				cp[k2] = v
			}
			out.MapKeyLayer[k] = cp
		}
	}
	return out
}

// agentLayer is the layer label of an agent's settings.
func agentLayer(agent *Agent) string { return agentLayerPrefix + agent.QualifiedName() }

// provenanceSource returns the canonical layer label for a hop. Mirrors
// the formatHopName helper used in error messages but returns the form
// most useful for provenance consumers.
func provenanceSource(id HopIdentity) string {
	if id.Kind == "builtin" {
		return BasePrefixBuiltin + id.Name
	}
	return "providers." + id.Name
}
