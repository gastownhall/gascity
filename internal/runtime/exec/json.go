// Package exec implements [runtime.Provider] by delegating each operation
// to a user-supplied script via fork/exec. This follows the Git credential
// helper pattern: a single script receives the operation name as its first
// argument and communicates via stdin/stdout.
//
// See docs/reference/exec-session-provider.md for the protocol
// specification and contrib/session-scripts/ for maintained scripts.
package exec

import (
	"encoding/json"

	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/runtime"
)

// copyEntry is the JSON wire format for [runtime.CopyEntry].
type copyEntry struct {
	Src    string `json:"src"`
	RelDst string `json:"rel_dst,omitempty"`
}

// startConfig is the JSON wire format sent to the script's stdin on Start.
// It is intentionally separate from [runtime.Config] to own the serialization
// contract — the script sees stable JSON field names regardless of Go struct
// changes.
type startConfig struct {
	WorkDir            string            `json:"work_dir,omitempty"`
	Command            string            `json:"command,omitempty"`
	Lifecycle          runtime.Lifecycle `json:"lifecycle,omitempty"`
	Env                map[string]string `json:"env,omitempty"`
	ProcessNames       []string          `json:"process_names,omitempty"`
	Nudge              string            `json:"nudge,omitempty"`
	ReadyPromptPrefix  string            `json:"ready_prompt_prefix,omitempty"`
	ReadyDelayMs       int               `json:"ready_delay_ms,omitempty"`
	PreStart           []string          `json:"pre_start,omitempty"`
	SessionSetup       []string          `json:"session_setup,omitempty"`
	SessionSetupScript string            `json:"session_setup_script,omitempty"`
	SessionLive        []string          `json:"session_live,omitempty"`
	PackOverlayDirs    []string          `json:"pack_overlay_dirs,omitempty"`
	OverlayDir         string            `json:"overlay_dir,omitempty"`
	CopyFiles          []copyEntry       `json:"copy_files,omitempty"`
	// WorkDirExclude lists work_dir-relative patterns for controller-local
	// state a runtime that copies work_dir elsewhere must leave behind.
	// See [citylayout.MatchWorkDirExclude] for the pattern grammar.
	WorkDirExclude []string `json:"work_dir_exclude,omitempty"`
	// FreshOnly asks an observe.v1 script to refuse a name any box holds,
	// live or dead (exit 73), and never to recycle, kill or reuse one. Only
	// startFresh sets it.
	FreshOnly bool `json:"fresh_only,omitempty"`
}

// wiredConfig is a [runtime.Config] whose env is fit to leave the
// controller for the pack's boxes (Provider.wireConfig). The marshalers take
// nothing else, and outside tests only wire_env.go builds one, so every op
// that sends a start config to the script goes through wireConfig.
type wiredConfig struct {
	runtime.Config
}

// marshalStartConfig converts a wired [runtime.Config] to JSON for the exec
// script.
func marshalStartConfig(cfg wiredConfig) ([]byte, error) {
	return json.Marshal(newStartConfig(cfg.Config))
}

// marshalHostStagedStartConfig is marshalStartConfig for a pack sharing the
// host filesystem whose host work gc did itself (Provider.startConfigFor):
// the overlays and copied files it staged, the pre_start it ran, and the
// session_setup it runs after the launch are left out, so the pack does
// exactly what the config carries. work_dir_exclude stays: it is the floor
// of what an export of the work dir skips, not work gc did.
func marshalHostStagedStartConfig(cfg wiredConfig) ([]byte, error) {
	sc := newStartConfig(cfg.Config)
	sc.PackOverlayDirs, sc.OverlayDir, sc.CopyFiles = nil, "", nil
	sc.PreStart, sc.SessionSetup, sc.SessionSetupScript = nil, nil, ""
	return json.Marshal(sc)
}

// newStartConfig is cfg's full start config.
func newStartConfig(cfg runtime.Config) startConfig {
	var cfs []copyEntry
	for _, ce := range cfg.CopyFiles {
		cfs = append(cfs, copyEntry{Src: ce.Src, RelDst: ce.RelDst})
	}
	sc := startConfig{
		WorkDir:            cfg.WorkDir,
		Command:            cfg.Command,
		Lifecycle:          cfg.Lifecycle,
		Env:                cfg.Env,
		ProcessNames:       cfg.ProcessNames,
		Nudge:              cfg.Nudge,
		ReadyPromptPrefix:  cfg.ReadyPromptPrefix,
		ReadyDelayMs:       cfg.ReadyDelayMs,
		PreStart:           cfg.PreStart,
		SessionSetup:       cfg.SessionSetup,
		SessionSetupScript: cfg.SessionSetupScript,
		SessionLive:        cfg.SessionLive,
		PackOverlayDirs:    cfg.PackOverlayDirs,
		OverlayDir:         cfg.OverlayDir,
		CopyFiles:          cfs,
		FreshOnly:          cfg.FreshOnly,
	}
	if cfg.WorkDir != "" {
		sc.WorkDirExclude = citylayout.WorkDirExportExcludes()
	}
	return sc
}
