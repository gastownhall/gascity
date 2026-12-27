package pidutil

import "testing"

func TestPickUTF8Locale(t *testing.T) {
	for _, tc := range []struct {
		name, listing, want string
	}{
		{"macOS listing", "C\nPOSIX\nen_GB.UTF-8\nen_US\nen_US.UTF-8\nfr_FR.UTF-8\n", "en_US.UTF-8"},
		{"glibc listing", "C\nC.utf8\nPOSIX\nen_US.utf8\n", "C.utf8"},
		{"first listed wins", "en_US.UTF-8\nC.UTF-8\n", "en_US.UTF-8"},
		{"no UTF-8 locale", "C\nPOSIX\n", ""},
		{"empty", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pickUTF8Locale(tc.listing); got != tc.want {
				t.Fatalf("pickUTF8Locale(%q) = %q, want %q", tc.listing, got, tc.want)
			}
		})
	}
}
