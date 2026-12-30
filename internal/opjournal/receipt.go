package opjournal

import "time"

// A message typed into a session's pane is confirmed by its receipt: the
// session's own transcript records the text as user input. Until it does, the
// op stays open with what was typed recorded on it (Typing, written by the
// Take before any key), the next look at it reads the transcript before
// anything else, and it is typed again only when that is safe.

const (
	// DegradationReceiptUnavailable marks a typed delivery closed without a
	// receipt because none can be had. It replaces any other degradation.
	DegradationReceiptUnavailable = "receipt_unavailable"
	// MaxTypings is how often one op's text is typed.
	MaxTypings = 3
	// RetypeSettle is how long after a typing, and after the conversation's
	// newest record, a missing record is believed.
	RetypeSettle = 30 * time.Second
	// UnconfirmedAfter is how long after the last typing an op that is still
	// not recorded, and whose retype a tool call or the input box still
	// blocks, closes failed{delivery_unconfirmed}.
	UnconfirmedAfter = 10 * time.Minute
	// receiptHoldBackoff gates a held op before the next look.
	receiptHoldBackoff = 15 * time.Second
	// lastErrorUnconfirmed is the last_error of an op released because its
	// typed text is not recorded yet.
	lastErrorUnconfirmed = "unconfirmed"
)

// Typing is what an op records of the typings of its text. The zero value is
// an op never typed.
type Typing struct {
	// Count is the typings; one the runtime refused before any key is not
	// counted.
	Count int
	// Since is when the op was first taken to be typed: no record of its
	// text is older.
	Since time.Time
	// At is when the op was last taken to be typed.
	At time.Time
	// Generation and SessionKey name the transcript the text went into.
	Generation int64
	SessionKey string
	// Unobserved says the runtime could not see the last typing's submit, so
	// the text is never typed again.
	Unobserved bool
}

// again is t as a Take under spec records it, before any key. A first typing
// names the transcript it goes into; a later one keeps the earlier name until
// its Done, so a host that dies in between still reads it.
func (t Typing) again(spec *takeSpec, now time.Time) Typing {
	if t.Count == 0 {
		t.Since = now
		t.Generation, t.SessionKey = spec.fence.Generation, spec.probe.SessionKey
	}
	t.Count++
	t.At = now
	return t
}

// recordsTyping reports whether a Take of e under spec types e's text into a
// pane, and so records the typing.
func recordsTyping(spec *takeSpec, e entry) bool {
	return spec.probe.Caps.Receipts && (spec.kind == TakeContent || spec.kind == TakeNow && e.op.Kind == KindMessage)
}

// typedBefore are the typing records the ops of spec held before its Take,
// by op id.
func typedBefore(spec *takeSpec) map[string]Typing {
	var out map[string]Typing
	for _, e := range spec.ops {
		if e.cur.Typed.Count == 0 {
			continue
		}
		if out == nil {
			out = map[string]Typing{}
		}
		out[e.cur.ID] = e.cur.Typed
	}
	return out
}

// ReceiptState is how one op of a delivery settles.
type ReceiptState int

// Receipt states.
const (
	// ReceiptHeld: nothing was typed; the op is released and looked at again.
	ReceiptHeld ReceiptState = iota
	// ReceiptOpen: typed by this call and not recorded yet.
	ReceiptOpen
	// ReceiptRecorded: the transcript records the text.
	ReceiptRecorded
	// ReceiptUnavailable: no receipt can be had; the op closes as delivered.
	ReceiptUnavailable
	// ReceiptFailed: the op closes failed{Reason}.
	ReceiptFailed
)

// Receipt settles one op of a delivery confirmed by receipts.
type Receipt struct {
	State ReceiptState
	// Reason is a ReceiptFailed's.
	Reason string
	// MessageID and MessageAt name a ReceiptRecorded's record.
	MessageID string
	MessageAt time.Time
	// RetryAt gates a ReceiptOpen or ReceiptHeld op's next look.
	RetryAt time.Time
}

// RetypeLook is what a host saw, before any key, of the conversation that an
// op typed before and not recorded would be typed into.
type RetypeLook struct {
	// NewestAt is the time of the newest record.
	NewestAt time.Time
	// ToolCallOpen says a tool call is unanswered.
	ToolCallOpen bool
	// BoxReader says the runtime can see that the provider's input box is on
	// screen.
	BoxReader bool
}

// HeldReceipt holds an op typed before for a look at until, or after a short
// backoff when until is zero. It sets no bound of its own: the op's start_by
// does.
func HeldReceipt(until, now time.Time) Receipt {
	if until.IsZero() {
		until = now.Add(receiptHoldBackoff)
	}
	return Receipt{State: ReceiptHeld, RetryAt: until}
}

// BlockedReceipt holds an op typed before whose retype is blocked (by a tool
// call, the runtime refusing it, or a conversation it would now go into that
// cannot be read), until it has waited UnconfirmedAfter since its last typing,
// when it fails as unconfirmed.
func BlockedReceipt(prior Typing, now time.Time) Receipt {
	if now.Sub(prior.At) >= UnconfirmedAfter {
		return Receipt{State: ReceiptFailed, Reason: ReasonDeliveryUnconfirmed}
	}
	return HeldReceipt(time.Time{}, now)
}

// JudgeAbsent settles op, typed before, whose text the transcript, read, does
// not record. A pending interaction never gets here: the plan holds the op.
// retype reports that the host may type it again, and then the
// Receipt is not set.
func JudgeAbsent(op Op, prior Typing, look RetypeLook, now time.Time) (r Receipt, retype bool) {
	failed := func(reason string) (Receipt, bool) { return Receipt{State: ReceiptFailed, Reason: reason}, false }
	settled := prior.At
	if look.NewestAt.After(settled) {
		settled = look.NewestAt
	}
	settled = settled.Add(RetypeSettle)
	switch {
	case now.Before(settled):
		return HeldReceipt(settled, now), false
	case prior.Unobserved || op.Policy.Guarantee == GuaranteeAtMostOnce:
		return failed(ReasonDeliveryUnconfirmed)
	case prior.Count >= MaxTypings:
		return failed(ReasonDeliveryLost)
	case !look.BoxReader:
		return failed(ReasonDeliveryUnconfirmed)
	case look.ToolCallOpen:
		return BlockedReceipt(prior, now), false
	}
	return Receipt{}, true
}

// closesExpiredAtMostOnce reports whether an op whose lease expired closes
// ambiguous rather than being taken again: an at-most-once op that records no
// typing, which a later look could not settle.
func closesExpiredAtMostOnce(op Op) bool {
	return op.Policy.Guarantee == GuaranteeAtMostOnce && op.Typed.Count == 0
}

// contentBlockOf is why op waits on the runtime's state before anything else:
// the content block, unless op is of a class the probe admits past it, then a
// pending interaction. An op typed before and not recorded waits for a host
// that can read its receipt, and is typed again only at a boundary: it never
// steers or interrupts a running turn.
func contentBlockOf(probe Probe, boundary Tri, op Op) (WaitReason, string) {
	switch {
	case probe.ContentBlock != "" && !probe.admits(op):
		return WaitContentBlock, probe.ContentBlock
	case probe.Pending != "":
		return WaitPendingInteraction, ""
	case op.Typed.Count == 0:
		return "", ""
	case !probe.Caps.Receipts:
		return WaitNotLive, ""
	case probe.Running && boundary == TriNo:
		return WaitBusy, ""
	}
	return "", ""
}

// waitBlockedBy is wait for a runtime-state reason: a busy boundary is
// probed again.
func (tp *takePlan) waitBlockedBy(op Op, r WaitReason, detail string) {
	tp.wait(op, r, detail)
	tp.busy = tp.busy || r == WaitBusy
}

// receiptArm is how a delivery settles its batch: accepted when it closes an
// op as delivered (nil receipts: all of them), else rejected when it fails
// one, else released.
func receiptArm(receipts map[string]Receipt) DoneArm {
	if receipts == nil {
		return DoneAccepted
	}
	arm := DoneReleased
	for _, r := range receipts {
		switch r.State {
		case ReceiptRecorded, ReceiptUnavailable:
			return DoneAccepted
		case ReceiptFailed:
			arm = DoneRejected
		}
	}
	return arm
}

// receiptNext is the op Done writes for cur, settled by r, under a delivery
// whose ack was ack. release releases it with backoff and lastErr.
func receiptNext(tb *takenBatch, ack AckKind, r Receipt, success Outcome, cur Op, now time.Time, release func(Op, time.Duration, string) Op) Op {
	by := "lane:" + tb.lease.Nonce
	switch r.State {
	case ReceiptRecorded:
		if validateText("delivery message id", r.MessageID, maxMessageIDLen) == nil {
			success.Result.Delivery.MessageID = r.MessageID
		}
		if storableTime(r.MessageAt) && !r.MessageAt.IsZero() {
			success.Result.Delivery.MessageAt = utc(r.MessageAt)
		}
		return closedAt(cur, success, by, now)
	case ReceiptUnavailable:
		success.Degradation = DegradationReceiptUnavailable
		return closedAt(cur, success, by, now)
	case ReceiptFailed:
		cur.Typed = typedBefore(tb.spec)[cur.ID]
		return closedAt(cur, Outcome{Arm: ArmFailed, Reason: r.Reason}, by, now)
	}
	lastErr := lastErrorUnconfirmed
	if r.State == ReceiptOpen {
		cur.Typed.Generation, cur.Typed.SessionKey = tb.spec.fence.Generation, tb.spec.probe.SessionKey
		cur.Typed.Unobserved = ack == AckDeliveredUnobserved
		cur.MaybeDelivered = cur.Attempt
	} else {
		// Nothing was typed: the Take's typing and attempt are undone.
		cur.Typed = typedBefore(tb.spec)[cur.ID]
		if cur.Attempt > cur.MaybeDelivered {
			cur.Attempt--
		}
		lastErr = cur.LastError
	}
	if cur.Cancel.Recorded() {
		return closedAt(cur, Outcome{Arm: ArmCanceled}, by, now)
	}
	return release(cur, max(r.RetryAt.Sub(now), 0), lastErr)
}
