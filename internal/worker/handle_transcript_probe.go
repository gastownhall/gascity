package worker

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/worker/transcriptprobe"
)

// maxStartAsks bounds how often one operation asks its provider about the
// session's stored key: more than once only when the key changes between the
// answer and the start.
const maxStartAsks = 3

// startPlan is what a start of a session launches: its command and hints,
// and, for a provider that names each start's transcript root itself, the
// answer they were composed from.
type startPlan struct {
	command string
	hints   runtime.Config
	answer  *sessionpkg.KeyAnswer
}

// withStart runs op, a Manager call that may start session id's runtime, with
// the command and hints a start needs. A provider with a
// transcript_probe_command is asked only once the Manager finds that it must
// start the runtime on a stored key (session.ErrKeyUnanswered): op then holds
// no lock and has done nothing, so it runs again with the answer. A live
// session is not asked about, except before an interrupt that may end in a
// restart.
func (h *SessionHandle) withStart(ctx context.Context, id string, op func(ctx context.Context, command string, hints runtime.Config) error) error {
	command, err := h.startCommand(id)
	if err != nil {
		return err
	}
	if !h.asksTranscriptRoot() {
		return op(ctx, command, h.runtimeHints())
	}
	err = op(sessionpkg.WithKeyAnswer(ctx, sessionpkg.KeyAnswer{}), command, h.runtimeHints())
	for asks := 0; asks < maxStartAsks && errors.Is(err, sessionpkg.ErrKeyUnanswered); asks++ {
		plan, planErr := h.askedStart(ctx, id)
		if planErr != nil {
			return planErr
		}
		opCtx := ctx
		if plan.answer != nil {
			opCtx = sessionpkg.WithKeyAnswer(ctx, *plan.answer)
		}
		err = op(opCtx, plan.command, plan.hints)
	}
	return err
}

// asksTranscriptRoot reports a provider that names the transcript root of
// each start itself.
func (h *SessionHandle) asksTranscriptRoot() bool {
	return strings.TrimSpace(h.session.TranscriptProbeCommand) != ""
}

// askedStart is the start of session id, its provider asked about the row's
// stored key first when it has a transcript_probe_command. It runs that
// command, so no lock may be held.
func (h *SessionHandle) askedStart(ctx context.Context, id string) (startPlan, error) {
	command, err := h.startCommand(id)
	if err != nil {
		return startPlan{}, err
	}
	plan := startPlan{command: command, hints: h.runtimeHints()}
	if !h.asksTranscriptRoot() {
		return plan, nil
	}
	info, pr, err := sessionRecordPersisted(h.manager, id)
	if err != nil {
		return startPlan{}, err
	}
	resume := h.resumeInfo(info)
	key := strings.TrimSpace(info.SessionKey)
	plan.answer = &sessionpkg.KeyAnswer{Key: key}
	if key == "" {
		plan.command = sessionpkg.BuildResumeCommand(resume)
		return plan, nil
	}
	launch, err := h.manager.LaunchConfig(id, plan.hints)
	if err != nil {
		return startPlan{}, err
	}
	a, err := transcriptprobe.Ask(ctx, transcriptprobe.Request{
		Command: h.session.TranscriptProbeCommand, WorkDir: launch.WorkDir, Env: launch.Env,
		Provider: h.historyProvider(info), SessionKey: key,
	})
	if err != nil {
		return startPlan{}, err
	}
	if line := a.LogLine(info.SessionName); line != "" {
		log.Print(line)
	}
	plan.hints.Env = mergeStringMaps(plan.hints.Env, a.Env)
	if a.Present {
		plan.command = sessionpkg.BuildResumeCommand(resume)
		return plan, nil
	}
	plan.hints.Nudge = sessionpkg.AppendStartContext(plan.hints.Nudge, a.StartContext())
	hasFlag := h.session.Resume.SessionIDFlag != ""
	if a.RetiresKey(strings.TrimSpace(pr.Metadata["started_config_hash"]) != "", hasFlag) {
		plan.answer.Retire, resume.SessionKey = true, ""
		if hasFlag {
			if resume.SessionKey, err = sessionpkg.GenerateSessionKey(); err != nil {
				return startPlan{}, fmt.Errorf("generating session key: %w", err)
			}
			plan.answer.NewKey = resume.SessionKey
		}
	}
	if resume.SessionKey == "" {
		plan.command = sessionpkg.BuildResumeCommand(resume)
		return plan, nil
	}
	plan.command, err = startCommandWithSessionID(resume, h.session)
	return plan, err
}
