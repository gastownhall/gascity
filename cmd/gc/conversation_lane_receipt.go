package main

// The lane's delivery receipt (internal/opjournal/receipt.go): a message
// typed into a pane is confirmed by the session's transcript, read through the
// worker handle, and is typed again only when that is safe.

import (
	"context"
	"errors"
	"time"

	"github.com/gastownhall/gascity/internal/opjournal"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/worker"
)

// laneReceiptPolls is how often the transcript is read again after the first
// look that follows a typing.
const laneReceiptPolls = 15

// laneReceiptPoll is the time between those reads: 15 s of looking, within the
// effect's context, which ends before its lease does. A variable so a test of
// the wall-clock path can shorten it.
var laneReceiptPoll = time.Second

// laneReceipts reports whether the lane confirms typed content by the
// session's transcript: content it types into a pane. A protocol-mode runtime
// (ACP included) and one that deduplicates keyed deliveries keep their own
// receipts.
func laneReceipts(caps opjournal.Caps, protocol bool, transport string) bool {
	return caps.Live && !caps.Dedup && !protocol && transport != "acp"
}

// deliverConfirmed is Deliver where typed content is confirmed by receipt: an
// op typed before is looked for first, and every typing is looked for after
// it.
func (e *conversationLaneExec) deliverConfirmed(ctx context.Context, d opjournal.Delivery) opjournal.DeliveryResult {
	retype := len(d.Typed) > 0
	if retype {
		if receipts, again := e.beforeRetype(ctx, d); !again {
			return laneTyped(d, e.deps.clk.Now(), receipts)
		}
	}
	at := e.deps.clk.Now()
	dv, result, typed := e.sendTyped(ctx, d, retype, at)
	if !typed {
		if receipts := blockedRetype(d, result, at); receipts != nil {
			return laneTyped(d, at, receipts)
		}
		return result
	}
	dv.Receipts = e.afterTyping(ctx, d, at)
	return dv
}

// blockedRetype settles a retype the runtime refused before any key, as it
// does one with no input box on screen: each op typed before is held, or fails
// once it has waited its cutoff (opjournal.BlockedReceipt). It is nil when that
// fails none, and the refusal then stands as the delivery's result.
func blockedRetype(d opjournal.Delivery, result opjournal.DeliveryResult, now time.Time) map[string]opjournal.Receipt {
	refused, ok := result.(opjournal.NotDelivered)
	if !ok || !errors.Is(refused.Cause, runtime.ErrNudgeNotSent) {
		return nil
	}
	receipts, failed := map[string]opjournal.Receipt{}, false
	for _, op := range d.Ops {
		if prior, typed := d.Typed[op.ID]; typed {
			receipts[op.ID] = opjournal.BlockedReceipt(prior, now)
			failed = failed || receipts[op.ID].State == opjournal.ReceiptFailed
		}
	}
	if !failed {
		return nil
	}
	return receipts
}

// deliverUnsourced is Deliver to a pane whose session has no source of
// receipts: after a delivery, or a submit the runtime could not confirm, each
// op closes as delivered, and says no receipt could be had
// (opjournal.ReceiptUnavailable). Any other result stands, since no look can
// tell later whether its text arrived.
func (e *conversationLaneExec) deliverUnsourced(ctx context.Context, d opjournal.Delivery) opjournal.DeliveryResult {
	at := e.deps.clk.Now()
	result := e.send(ctx, d, false)
	dv, delivered := result.(opjournal.Delivered)
	if !delivered {
		if unknown, ok := result.(opjournal.Unknown); !ok || !laneSubmitUnconfirmed(unknown.Cause) {
			return result
		}
		dv = laneTyped(d, at, nil)
	}
	dv.Receipts = map[string]opjournal.Receipt{}
	for _, op := range d.Ops {
		dv.Receipts[op.ID] = opjournal.Receipt{State: opjournal.ReceiptUnavailable}
	}
	return dv
}

// sendTyped sends d at at. typed reports that its text may be in the pane: a
// delivery, or a submit the runtime could not confirm, which settles the same
// way. Else result is the delivery's.
func (e *conversationLaneExec) sendTyped(ctx context.Context, d opjournal.Delivery, retype bool, at time.Time) (dv opjournal.Delivered, result opjournal.DeliveryResult, typed bool) {
	result = e.send(ctx, d, retype)
	dv, typed = result.(opjournal.Delivered)
	if _, unconfirmed := result.(opjournal.Unknown); unconfirmed {
		dv, typed = laneTyped(d, at, nil), true
	}
	return dv, result, typed
}

// laneTyped is a delivery of d at at that has no answer from the runtime of
// its own, settled by receipts.
func laneTyped(d opjournal.Delivery, at time.Time, receipts map[string]opjournal.Receipt) opjournal.Delivered {
	return opjournal.Delivered{
		Record:   opjournal.DeliveryRecord{At: at, Ack: opjournal.AckDelivered, Generation: d.Fence.Generation, Epoch: d.Fence.Epoch, Mode: d.Mode},
		Via:      laneViaLive,
		Receipts: receipts,
	}
}

// beforeRetype looks, before any key, for the ops of d typed before. again
// reports that each of them may be typed again; else nothing is typed, and
// each op settles by its receipt (one not named is held).
func (e *conversationLaneExec) beforeRetype(ctx context.Context, d opjournal.Delivery) (receipts map[string]opjournal.Receipt, again bool) {
	receipts, again = map[string]opjournal.Receipt{}, true
	for _, op := range d.Ops {
		prior, typed := d.Typed[op.ID]
		if !typed {
			continue
		}
		if r, retype := e.lookBeforeRetype(ctx, d.Fence, op, prior); !retype {
			receipts[op.ID], again = r, false
		}
	}
	return receipts, again
}

// lookBeforeRetype settles one op typed before, by the transcript its text
// went into; retype reports that it may be typed again.
func (e *conversationLaneExec) lookBeforeRetype(ctx context.Context, fence opjournal.Fence, op opjournal.Op, prior opjournal.Typing) (r opjournal.Receipt, retype bool) {
	unavailable := opjournal.Receipt{State: opjournal.ReceiptUnavailable}
	now := e.deps.clk.Now()
	scan, err := e.typedInput(ctx, prior.SessionKey, prior.Since, op)
	switch {
	case prior.SessionKey == "" && prior.Generation != fence.Generation:
		// The current conversation is not the one typed into.
		return unavailable, false
	case ctx.Err() != nil:
		return opjournal.HeldReceipt(time.Time{}, now), false
	case err != nil || laneInputVerdict(scan) == worker.InputUnknown:
		return unavailable, false
	case laneInputVerdict(scan) == worker.InputFound:
		return laneRecorded(scan), false
	}
	if prior.SessionKey != "" && prior.SessionKey != e.info.SessionKey {
		// The text would now go into another conversation: whether that one
		// is settled, and has a call open, is read from it.
		if scan, err = e.typedInput(ctx, "", prior.Since, op); err != nil {
			// A conversation may have no transcript before its first
			// prompt, so this hold ends at the cutoff. A canceled pass
			// says nothing about the transcript.
			if ctx.Err() != nil {
				return opjournal.HeldReceipt(time.Time{}, now), false
			}
			return opjournal.BlockedReceipt(prior, now), false
		}
		if laneInputVerdict(scan) == worker.InputFound {
			return laneRecorded(scan), false
		}
	}
	return opjournal.JudgeAbsent(op, prior, opjournal.RetypeLook{
		NewestAt:     scan.NewestAt,
		ToolCallOpen: scan.ToolCallOpen,
		BoxReader:    e.boxReader(fence),
	}, now)
}

// boxReader reports whether a retype's runtime can see the provider's input
// box before its keys: tmux, for a Claude session, under a fence.
func (e *conversationLaneExec) boxReader(fence opjournal.Fence) bool {
	return fence.Token != "" && e.lastCaps.Input != opjournal.FenceNone &&
		session.ProviderFamilyFromInfo(e.info, "") == "claude"
}

// afterTyping looks for the records of d's typing at at, until every op's is
// found or laneReceiptPolls have passed.
func (e *conversationLaneExec) afterTyping(ctx context.Context, d opjournal.Delivery, at time.Time) map[string]opjournal.Receipt {
	receipts := map[string]opjournal.Receipt{}
	for poll := 0; ; poll++ {
		open := false
		for _, op := range d.Ops {
			if r, seen := receipts[op.ID]; seen && r.State != opjournal.ReceiptOpen {
				continue
			}
			receipts[op.ID] = e.lookAfterTyping(ctx, d, op, at)
			open = open || receipts[op.ID].State == opjournal.ReceiptOpen
		}
		if !open || poll == laneReceiptPolls || !e.wait(ctx, laneReceiptPoll) {
			return receipts
		}
	}
}

// lookAfterTyping is one look for op's record after its typing at at. An op
// typed before is looked for from its first typing.
func (e *conversationLaneExec) lookAfterTyping(ctx context.Context, d opjournal.Delivery, op opjournal.Op, at time.Time) opjournal.Receipt {
	since := at
	if prior, typed := d.Typed[op.ID]; typed {
		since = prior.Since
	}
	scan, err := e.typedInput(ctx, "", since, op)
	switch {
	case errors.Is(err, worker.ErrNoReceiptSource):
		return opjournal.Receipt{State: opjournal.ReceiptUnavailable}
	case err == nil && laneInputVerdict(scan) == worker.InputFound:
		return laneRecorded(scan)
	}
	return opjournal.Receipt{State: opjournal.ReceiptOpen, RetryAt: at.Add(opjournal.RetypeSettle)}
}

// typedInput asks the transcript of the conversation under key, the current
// one when key is empty, for op's text since since.
func (e *conversationLaneExec) typedInput(ctx context.Context, key string, since time.Time, op opjournal.Op) (worker.InputScan, error) {
	h := e.turnHandle
	if h == nil {
		var err error
		if h, err = e.turns(); err != nil {
			return worker.InputScan{}, err
		}
	}
	return h.TypedInput(ctx, key, since, []string{opjournal.TypedText(op, e.lastCaps.Text)})
}

// laneInputVerdict is the verdict of a one-text scan.
func laneInputVerdict(scan worker.InputScan) (v worker.InputVerdictKind) {
	if len(scan.Inputs) == 1 {
		v = scan.Inputs[0].Verdict
	}
	return v
}

// laneRecorded is the receipt of a one-text scan that found its record.
func laneRecorded(scan worker.InputScan) opjournal.Receipt {
	return opjournal.Receipt{State: opjournal.ReceiptRecorded, MessageID: scan.Inputs[0].ID, MessageAt: scan.Inputs[0].At}
}
