package main

import (
	"context"
	"errors"
	"log"
	"strings"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/worker/transcriptprobe"
)

// launchTranscript is what a prepare knows of the transcript its launch would
// resume. The zero value is a prepare that launches nothing.
type launchTranscript struct {
	// known: the v2 start effect settled the session key, and state is its
	// transcript's, so the prepare neither probes, clears nor mints and
	// writes nothing (S-1).
	known bool
	state sessTranscriptState
	// answer is what the provider's transcript_probe_command answered for a
	// known launch, nil when it was not asked.
	answer *transcriptprobe.Answer
	// ask asks the provider's transcript_probe_command. Nil for a prepare
	// that launches nothing, which reads such a provider's transcript as
	// unknown.
	ask func(transcriptprobe.Request) (transcriptprobe.Answer, error)
}

// askingLaunch is the launchTranscript of a legacy prepare that launches
// under ctx.
func askingLaunch(ctx context.Context) launchTranscript {
	return launchTranscript{ask: func(req transcriptprobe.Request) (transcriptprobe.Answer, error) {
		return transcriptprobe.Ask(ctx, req)
	}}
}

// asksTranscriptRoot reports that rp names the transcript root of each start
// itself (transcript_probe_command), so the roots gc knows decide nothing
// about its conversations.
func asksTranscriptRoot(rp *config.ResolvedProvider) bool {
	return rp != nil && strings.TrimSpace(rp.TranscriptProbeCommand) != ""
}

// transcriptRequest is the question a launch of info as cfg asks rp.
func transcriptRequest(rp *config.ResolvedProvider, info session.Info, cfg runtime.Config) transcriptprobe.Request {
	return transcriptprobe.Request{
		Command:    rp.TranscriptProbeCommand,
		WorkDir:    cfg.WorkDir,
		Env:        cfg.Env,
		Provider:   sessionTranscriptProvider(rp, info),
		SessionKey: strings.TrimSpace(info.SessionKey),
	}
}

// answeredState is the state of the key's transcript a says.
func answeredState(a transcriptprobe.Answer) sessTranscriptState {
	if a.Present {
		return sessTranscriptPresent
	}
	return sessTranscriptAbsent
}

// answerRetiresKey reports that a's start drops info's key for a new one.
func answerRetiresKey(a transcriptprobe.Answer, info session.Info, rp *config.ResolvedProvider) bool {
	return a.RetiresKey(strings.TrimSpace(info.StartedConfigHash) != "", rp != nil && rp.SessionIDFlag != "")
}

// logTranscriptAnswer logs what a says is wrong, for the session named name.
func logTranscriptAnswer(a transcriptprobe.Answer, name string) {
	if line := a.LogLine(name); line != "" {
		log.Print(line)
	}
}

// errTranscriptNotAsked: a launch composed a resume its provider's
// transcript_probe_command was not asked about.
var errTranscriptNotAsked = errors.New("the provider's transcript_probe_command was not asked about this session key")

// askRow asks tp's transcript_probe_command about row's key for a v2 launch
// of row, in the env and work dir its prepare gives it. Nil when there is
// nothing to ask: no command, no key, a wake_mode that never resumes, or a
// prepare that fails, which the launch's own prepare reports.
func askRow(ctx context.Context, r effectReads, w *World, row session.Info, tp TemplateParams, sources dispatchOptionSources) (*transcriptprobe.Answer, error) {
	if !asksTranscriptRoot(tp.ResolvedProvider) || strings.TrimSpace(row.SessionKey) == "" || row.WakeMode == "fresh" {
		return nil, nil
	}
	prepared, err := prepareRowWith(r, w, row, tp, sessTranscriptUnknown, sources, nil)
	if err != nil {
		return nil, nil
	}
	a, err := transcriptprobe.Ask(ctx, transcriptRequest(tp.ResolvedProvider, row, prepared.cfg))
	if err != nil {
		return nil, err
	}
	logTranscriptAnswer(a, strings.TrimSpace(row.SessionName))
	return &a, nil
}
