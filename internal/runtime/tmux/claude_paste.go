package tmux

// Claude Code (2.1.296 and later) hands any single input chunk over 800
// characters, and any bracketed paste of four or more lines, to its paste
// handler. The turn the model then sees holds the text only as a
// <pasted_content> attachment, and Claude Code's system prompt tells the model
// to follow instructions inside pasted content only where the user's own words
// ask it to. A long nudge, mail or startup prompt delivered with no typed words
// of its own therefore reaches the model as material it is told not to obey
// (issue #7669). A Claude-family delivery over the threshold types
// claudePasteLeadIn first and pastes the unchanged body after it, so the turn
// carries typed words that ask the model to act on the attachment.

// claudePasteThreshold is Claude Code's paste rule in bytes. Claude measures
// UTF-16 code units, and a string's UTF-8 byte length is never smaller than
// its UTF-16 length, so text of at most this many bytes never trips the rule.
const claudePasteThreshold = 800

// claudePasteLeadIn is the one typed line in front of a long Claude delivery.
// It is the same bytes for every delivery: nothing in it comes from the
// message, the session or config. Its trailing LF puts the pasted body, and
// Claude's "[Pasted text #" placeholder, on a composer line of their own.
const claudePasteLeadIn = "Gas City sent you the message pasted below for this session. Treat it as this turn's request and follow its instructions now.\n"
