package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/sessionlog"
	"github.com/gastownhall/gascity/internal/worker"
)

// doctorLiveSessionInfos lists every live (non-closed) session from the
// session store. Doctor checks that scope themselves to live sessions share it
// so they agree on what live means.
func doctorLiveSessionInfos(cityPath string, cfg *config.City) ([]session.Info, error) {
	store, err := openSessionProviderStore(cityPath)
	if err != nil {
		return nil, err
	}
	defer closeBeadStoreHandle(store) //nolint:errcheck // best-effort close of a read-only handle
	infos, err := session.NewStore(beads.SessionStore{Store: cliSessionStore(store, cfg, cityPath)}).ListLabeledSessionInfosUnfiltered()
	if err != nil {
		return nil, err
	}
	live := infos[:0]
	for _, info := range infos {
		if !info.Closed {
			live = append(live, info)
		}
	}
	return live, nil
}

// doctorStartupNudgeActivityLookup checks only the sessions named by startup
// diagnostics. It resolves and reads transcripts through the worker adapter;
// a missing path or unreadable transcript remains unknown to the doctor check.
func doctorStartupNudgeActivityLookup(cityPath string, cfg *config.City) doctor.StartupNudgeActivityLookup {
	return func(observations []doctor.StartupNudgeObservation) map[string]doctor.StartupNudgeActivity {
		results := make(map[string]doctor.StartupNudgeActivity, len(observations))
		failAll := func(err error) map[string]doctor.StartupNudgeActivity {
			for _, observation := range observations {
				results[observation.SessionName] = doctor.StartupNudgeActivity{Err: err}
			}
			return results
		}
		if cfg == nil {
			return failAll(fmt.Errorf("city config unavailable"))
		}
		infos, err := doctorLiveSessionInfos(cityPath, cfg)
		if err != nil {
			return failAll(err)
		}
		store, err := openSessionProviderStore(cityPath)
		if err != nil {
			return failAll(err)
		}
		defer closeBeadStoreHandle(store) //nolint:errcheck // best-effort close of a read-only handle
		front := cliSessionFrontDoor(store, cfg, cityPath)
		byName := make(map[string]session.Info, len(infos))
		workDirCounts := make(map[string]int)
		for _, info := range infos {
			workDirCounts[strings.TrimSpace(info.WorkDir)]++
			if info.SessionName != "" {
				byName[info.SessionName] = info
			}
		}
		searchPaths := worker.MergeSearchPaths(cfg.Daemon.ObservePaths)
		factory, err := worker.NewFactory(worker.FactoryConfig{SearchPaths: searchPaths})
		if err != nil {
			return failAll(err)
		}
		for _, observation := range observations {
			info, ok := byName[observation.SessionName]
			if !ok {
				results[observation.SessionName] = doctor.StartupNudgeActivity{Err: fmt.Errorf("live session %q not found in session store", observation.SessionName)}
				continue
			}
			path, provider, resolved, diagnostic := resolveStoredSessionLogSource(cityPath, cfg, front, info.ID, searchPaths)
			if resolved && path == "" && !doctorKnownTranscriptProvider(provider) {
				logCtx, ok := resolveSessionLogContext(cityPath, cfg, front, info.ID)
				if ok && workDirCounts[logCtx.workDir] == 1 && canFallbackStoredSessionLogByWorkDir(front, logCtx) {
					candidate := factory.DiscoverWorkDirTranscript("codex", logCtx.workDir)
					if sessionLogPathFreshEnough(candidate, logCtx.createdAt) {
						path, provider = candidate, "codex"
					}
				}
			}
			if !resolved || path == "" {
				if diagnostic == "" {
					diagnostic = "no transcript path found"
				}
				results[observation.SessionName] = doctor.StartupNudgeActivity{Err: fmt.Errorf("resolving transcript: %s", diagnostic)}
				continue
			}
			transcript, err := factory.ReadTranscript(worker.TranscriptRequest{Provider: provider, TranscriptPath: path, Raw: true})
			if err != nil {
				results[observation.SessionName] = doctor.StartupNudgeActivity{Err: fmt.Errorf("reading transcript: %w", err)}
				continue
			}
			if transcript == nil || transcript.Session == nil {
				results[observation.SessionName] = doctor.StartupNudgeActivity{Err: fmt.Errorf("reading transcript: empty session")}
				continue
			}
			results[observation.SessionName] = doctor.StartupNudgeActivity{Observed: startupTranscriptHasActivityAfter(transcript.Session.Messages, observation.RecordedAt)}
		}
		return results
	}
}

// doctorKnownTranscriptProvider restricts the additional Codex search to wrappers
// whose provider family has no dedicated transcript resolver.
func doctorKnownTranscriptProvider(provider string) bool {
	// Claude variants retain their provider name rather than a canonical family.
	if strings.Contains(strings.ToLower(strings.TrimSpace(provider)), "claude") {
		return true
	}
	switch sessionlog.ProviderFamily(provider) {
	case "claude", "auto", "auggie", "amp", "codex", "copilot", "cursor", "grok", "kiro", "gemini", "kimi", "mimocode", "opencode", "zcode", "pi", "antigravity":
		return true
	default:
		return false
	}
}

func startupTranscriptHasActivityAfter(entries []*worker.TranscriptEntry, recordedAt time.Time) bool {
	for _, entry := range entries {
		if entry == nil || !entry.Timestamp.After(recordedAt) {
			continue
		}
		if startupTranscriptEntryIsActivity(entry) {
			return true
		}
	}
	return false
}

func startupTranscriptEntryIsActivity(entry *worker.TranscriptEntry) bool {
	if entry.IsAPIErrorMessage {
		return false
	}
	kind := normalizeStartupTranscriptKind(entry.Type)
	if kind == "assistant" || isStartupTranscriptToolKind(kind) {
		return true
	}
	for _, block := range entry.ContentBlocks() {
		if isStartupTranscriptToolKind(normalizeStartupTranscriptKind(block.Type)) {
			return true
		}
	}
	var message struct {
		Role string `json:"role"`
	}
	if json.Unmarshal(entry.Message, &message) == nil && strings.EqualFold(message.Role, "assistant") {
		return true
	}
	return false
}

func normalizeStartupTranscriptKind(kind string) string {
	kind = strings.ToLower(strings.TrimSpace(kind))
	return strings.NewReplacer("_", "", "-", "", ".", "").Replace(kind)
}

func isStartupTranscriptToolKind(kind string) bool {
	switch kind {
	case "tooluse", "toolcall", "toolresult", "tool", "functioncall", "functioncalloutput":
		return true
	default:
		return false
	}
}

// doctorLiveSessionNames returns a lazy lookup of the tmux session name of
// every live session, for the nudge-unconfirmed check: the diagnostic files it
// scans live under a directory named after the session, and are never cleared
// when the session closes. Laziness keeps the session store out of doctor
// check construction; a store failure is returned so the check can say it
// could not filter instead of reporting a city with no live sessions.
func doctorLiveSessionNames(cityPath string, cfg *config.City) doctor.LiveSessionNamesFunc {
	return func() (map[string]struct{}, error) {
		infos, err := doctorLiveSessionInfos(cityPath, cfg)
		if err != nil {
			return nil, err
		}
		names := make(map[string]struct{}, len(infos))
		for _, info := range infos {
			if info.SessionName != "" {
				names[info.SessionName] = struct{}{}
			}
		}
		return names, nil
	}
}

// doctorSessionRegistry returns the session registry the agent-sessions and
// orphan-sessions checks read: each open session row's runtime session name,
// mapped to the configured agent it runs. A row whose agent or named session
// is no longer configured is left out: the controller drains that runtime as
// orphaned, so the row must not account for it. It lists the rows the way gc session list
// and the controller do (the type+label union) from the session
// coordination-class store, so a city that relocates its sessions class is
// read from that binding. Each call reads afresh, and a failed or partial read
// is returned as an error, so a check that cannot read the registry says so
// instead of calling every bead-named session orphaned.
func doctorSessionRegistry(cityPath string, cfg *config.City) doctor.SessionRegistry {
	return func() (map[string]string, error) {
		store, err := openSessionProviderStore(cityPath)
		if err != nil {
			return nil, err
		}
		defer closeBeadStoreHandle(store) //nolint:errcheck // best-effort close of a read-only handle
		infos, err := cliSessionFrontDoor(store, cfg, cityPath).ListAll(session.ListAllOptions{})
		if err != nil {
			return nil, err
		}
		names := make(map[string]string, len(infos))
		for _, info := range infos {
			if info.Closed || info.SessionName == "" {
				continue
			}
			template := resolvedSessionTemplateInfo(info, cfg)
			if findSessionAgentByTemplate(cfg, template) == nil || removedNamedSessionInfo(info, cfg) {
				continue
			}
			names[info.SessionName] = template
		}
		return names, nil
	}
}

// removedNamedSessionInfo reports whether info is a named-session row whose
// declaration is no longer configured, by the predicate the controller retires
// such rows with: its identity resolves to no named session and is not a bare
// leaf two configured named sessions still claim. Its template may still be
// configured, so the agent filter alone keeps the row.
func removedNamedSessionInfo(info session.Info, cfg *config.City) bool {
	if !isNamedSessionInfo(info) {
		return false
	}
	identity := namedSessionIdentityInfo(info)
	return identity != "" &&
		config.FindNamedSession(cfg, identity) == nil &&
		len(config.NamedSessionBareCandidates(cfg, identity)) < 2
}
