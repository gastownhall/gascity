//go:build !windows

package sling

import (
	"fmt"

	"github.com/gastownhall/gascity/internal/beads"
)

// CheckSlingQueryBeadID reports whether beadID may be substituted for {} in a
// sling_query. runtime.ShellQuote makes the ID one literal sh word, but when
// the sling program is bd (the default sling queries run bd), bd still reads
// that word: one starting with '-' as a flag, one holding '/' as a path and
// one holding '@' as a revision pin (beads.IsBdIDSelector). Quoting cannot
// change that, so such an ID, or an empty one, is refused. bd and gc never
// mint an ID of these shapes.
func CheckSlingQueryBeadID(beadID string) error {
	if beadID == "" || !beads.IsBdIDSelector(beadID) {
		return fmt.Errorf("sling_query: refusing bead ID %q: a bead ID passed to a sling_query must not be empty, start with '-' or contain '/' or '@'; bd would read it as a flag, a path or a revision instead of a bead ID", beadID)
	}
	return nil
}
