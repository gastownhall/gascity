//go:build windows

package herdr

import "testing"

// TestServerSysProcAttrIsNilOnWindows: Windows has no Unix sessions, so the
// herdr server launch keeps the default process attributes.
func TestServerSysProcAttrIsNilOnWindows(t *testing.T) {
	if attr := serverSysProcAttr(); attr != nil {
		t.Fatalf("serverSysProcAttr() = %+v; want nil on Windows", attr)
	}
}
