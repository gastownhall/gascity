package config

import (
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
)

// TestBeadsCreateDefaultPriorityUnsetByDefault pins the default-off contract:
// a city that does not set the key decodes to nil, which leaves gc bd create
// on bd's own default priority.
func TestBeadsCreateDefaultPriorityUnsetByDefault(t *testing.T) {
	cfg, err := Parse([]byte("[workspace]\nname = \"test\"\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Beads.CreateDefaultPriority != nil {
		t.Fatalf("CreateDefaultPriority = %d, want nil when unset", *cfg.Beads.CreateDefaultPriority)
	}
}

// TestBeadsCreateDefaultPriorityAcceptsZeroToFour pins the accepted range,
// both ends included.
func TestBeadsCreateDefaultPriorityAcceptsZeroToFour(t *testing.T) {
	for _, v := range []string{"0", "1", "2", "3", "4"} {
		t.Run(v, func(t *testing.T) {
			cfg, err := Parse([]byte("[beads]\ncreate_default_priority = " + v + "\n"))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if cfg.Beads.CreateDefaultPriority == nil {
				t.Fatalf("CreateDefaultPriority = nil, want %s", v)
			}
			if got := *cfg.Beads.CreateDefaultPriority; strconv.Itoa(got) != v {
				t.Fatalf("CreateDefaultPriority = %d, want %s", got, v)
			}
		})
	}
}

// TestBeadsCreateDefaultPriorityRejectedOnBothLoadPaths pins that a value
// outside 0..4 fails config load with the key's name in the message, on the
// single-layer Parse and on the composed LoadWithIncludes.
func TestBeadsCreateDefaultPriorityRejectedOnBothLoadPaths(t *testing.T) {
	for _, v := range []string{"5", "-1"} {
		t.Run(v, func(t *testing.T) {
			layer := "[beads]\ncreate_default_priority = " + v + "\n"
			if _, err := Parse([]byte(layer)); err == nil || !strings.Contains(err.Error(), "beads.create_default_priority") {
				t.Fatalf("Parse: err = %v, want the beads.create_default_priority validation error", err)
			}
			fs := fsys.NewFake()
			fs.Files["/city/city.toml"] = []byte("[workspace]\nname = \"test\"\n\n" + layer)
			if _, _, err := LoadWithIncludes(fs, "/city/city.toml"); err == nil || !strings.Contains(err.Error(), "beads.create_default_priority") {
				t.Fatalf("LoadWithIncludes: err = %v, want the beads.create_default_priority validation error", err)
			}
		})
	}
}

// TestLoadWithIncludesPreservesCreateDefaultPriorityAcrossBeadsFragment: a
// fragment that defines only an unrelated [beads] key must not reset the
// root's create_default_priority; a fragment that sets it wins.
func TestLoadWithIncludesPreservesCreateDefaultPriorityAcrossBeadsFragment(t *testing.T) {
	root := []byte(`
include = ["fragment.toml"]

[workspace]
name = "test"

[beads]
create_default_priority = 3
`)
	cases := []struct {
		name     string
		fragment string
		want     int
	}{
		{"unrelated key keeps root", "[beads]\nconditional_writes = \"auto\"\n", 3},
		{"fragment key wins", "[beads]\ncreate_default_priority = 1\n", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := fsys.NewFake()
			fs.Files["/city/city.toml"] = root
			fs.Files["/city/fragment.toml"] = []byte(tc.fragment)
			cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
			if err != nil {
				t.Fatalf("LoadWithIncludes: %v", err)
			}
			if cfg.Beads.CreateDefaultPriority == nil || *cfg.Beads.CreateDefaultPriority != tc.want {
				t.Fatalf("CreateDefaultPriority = %v, want %d", cfg.Beads.CreateDefaultPriority, tc.want)
			}
		})
	}
}
