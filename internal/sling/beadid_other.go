//go:build !windows

package sling

import (
	"fmt"

	"github.com/gastownhall/gascity/internal/beads"
)

// CheckSlingQueryBeadID reports whether beadID may be substituted for {} in a
// sling_query. runtime.ShellQuote makes the ID one literal sh word, but the
// program still reads that word, and quoting cannot change how: bd reads one
// starting with '-' as flags (`bd update {}`, the default sling query, takes
// it as its options), and bd show reads one holding '/' as a path and one
// holding '@' as a revision pin. So an empty ID, and any ID gc's bd store does
// not address as a bead ID (beads.IsBdIDSelector), is refused. bd and gc
// never mint an ID of these shapes.
func CheckSlingQueryBeadID(beadID string) error {
	if beadID == "" || !beads.IsBdIDSelector(beadID) {
		return fmt.Errorf("sling_query: refusing bead ID %q: a bead ID passed to a sling_query must not be empty, start with '-' or contain '/' or '@'; bd reads a leading '-' as a flag, and bd show reads '/' as a path and '@' as a revision", beadID)
	}
	return nil
}
