package herdr

import "errors"

// checkStatusFrame judges one wire frame without discarding a read error.
func checkStatusFrame(pane, want string, line []byte, readErr error) error {
	_, _, _, _ = pane, want, line, readErr
	return errors.New("status frame judge not implemented")
}

// checkFreshPaneID judges a successor against every previously observed ID.
func checkFreshPaneID(seen []string, next string) error {
	_, _ = seen, next
	return errors.New("fresh pane ID judge not implemented")
}
