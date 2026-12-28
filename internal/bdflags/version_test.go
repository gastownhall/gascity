package bdflags

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/mod/semver"
)

// TestEveryInventoryVersionIsInItsSeries: every pinned inventory's
// Version, the exact version its build reports, is a full semantic version in
// the release its id implies ("bd-1.5.0" holds 1.5.0 or a 1.5.0 prerelease;
// "bd-1.3.0-enterprise-…" holds 1.3.0), and PinnedVersion returns it.
func TestEveryInventoryVersionIsInItsSeries(t *testing.T) {
	nameRE := regexp.MustCompile(`^bd-(\d+\.\d+\.\d+)(?:-|$)`)
	for _, inv := range Inventories() {
		v := inv.Version
		if inv.PinnedVersion() != v {
			t.Errorf("%s: PinnedVersion() = %q, want its version %q", inv.Name, inv.PinnedVersion(), v)
		}
		sv, err := canonicalBdVersion(inv.PinnedVersion())
		if err != nil {
			t.Errorf("%s: version: %v", inv.Name, err)
			continue
		}
		// Messages print PinnedVersion verbatim, so it must be the bare
		// form bd prints: no "v", no surrounding space.
		if sv != "v"+v {
			t.Errorf("%s: version %q is not the bare form bd prints", inv.Name, v)
		}
		m := nameRE.FindStringSubmatch(inv.Name)
		if m == nil {
			t.Errorf("inventory id %q names no bd release", inv.Name)
			continue
		}
		release := "v" + m[1]
		if got, want := semver.MajorMinor(sv), semver.MajorMinor(release); got != want {
			t.Errorf("%s records bd %s, outside the %s series its id names", inv.Name, v, strings.TrimPrefix(want, "v"))
		}
		if core := strings.TrimSuffix(strings.TrimSuffix(sv, semver.Build(sv)), semver.Prerelease(sv)); core != release {
			t.Errorf("%s records bd %s, not %s or one of its prereleases", inv.Name, v, m[1])
		}
	}
}

func TestCompareBdVersionsOrdersBySemver(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"1.5.0-rc.1", "1.5.0-rc.2", -1},
		{"1.5.0-rc.2", "1.5.0", -1},
		{"1.5.0", "1.5.1", -1},
		{"1.5.0-rc.2", "1.5.1", -1},
		{"1.5.0-rc.2", "1.5.0-rc.10", -1},
		{"1.3.1", "1.3.2", -1},
		{"1.3.2-rc.1", "1.3.2", -1},
		{"1.4.2", "1.5.0-rc.1", -1},
		{"1.9.0", "1.10.0", -1},
		{"1.5.0", "1.5.0", 0},
		{"v1.5.0", "1.5.0", 0},
		{"1.5.0-rc.2", "v1.5.0-rc.2", 0},
		{"1.5.0+abc", "1.5.0", 0},
		{" 1.5.0\n", "1.5.0", 0},
		{"1.5.0", "1.5.0-rc.2", 1},
		{"2.0.0", "1.99.99", 1},
	} {
		got, err := CompareBdVersions(tc.a, tc.b)
		if err != nil || got != tc.want {
			t.Errorf("CompareBdVersions(%q, %q) = %d, %v; want %d", tc.a, tc.b, got, err, tc.want)
		}
		if rev, err := CompareBdVersions(tc.b, tc.a); err != nil || rev != -tc.want {
			t.Errorf("CompareBdVersions(%q, %q) = %d, %v; want %d", tc.b, tc.a, rev, err, -tc.want)
		}
	}
}

func TestCompareBdVersionsRefusesWhatIsNotAVersion(t *testing.T) {
	for _, bad := range []string{"", "v", "1", "1.5", "v1.5", "1.5.0.1", "1.5.x", "dev", "vv1.5.0", "1.5.0 rc", "1.5.0-", "01.5.0"} {
		for _, pair := range [][2]string{{bad, "1.5.0"}, {"1.5.0", bad}} {
			got, err := CompareBdVersions(pair[0], pair[1])
			if !errors.Is(err, ErrInvalidBdVersion) || got != 0 {
				t.Errorf("CompareBdVersions(%q, %q) = %d, %v; want 0 and ErrInvalidBdVersion", pair[0], pair[1], got, err)
			}
		}
	}
}
