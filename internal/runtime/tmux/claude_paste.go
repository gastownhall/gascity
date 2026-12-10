package tmux

// claudePasteThreshold is the delivery size, in bytes, above which text
// bound for a Claude Code pane is delivered as a typed lead-in line plus a
// bracketed paste instead of one burst. Claude Code (2.1.296+) stores a
// bracketed paste of 4+ lines or roughly 800+ characters as a
// <pasted_content> attachment whose instructions its system prompt says to
// follow only where the user's own typed words ask, so a delivery over this
// size must carry typed words of its own (issue #7669). The UTF-8 byte
// length is never smaller than the UTF-16 length Claude measures, so text
// within this bound can never trip that rule.
const claudePasteThreshold = 800

// claudePasteLeadIn is the one line typed ahead of a pasted body for a
// Claude-family pane (issue #7669): it is the user's own words the turn
// otherwise lacks, naming the paste below as this turn's request. It is a
// fixed transport envelope — identical bytes for every delivery, carrying no
// role name and nothing taken from the message, session or config — so it
// keeps every content decision out of Go. The body that follows is pasted
// byte for byte as the caller sent it. The target's family is resolved by
// isClaudeTarget (composer_clear.go), as the composer-clear path already
// does.
const claudePasteLeadIn = "Gas City sent you the message pasted below for this session. Treat it as this turn's request and follow its instructions now.\n"
