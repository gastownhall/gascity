package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestBdCreateDefaultPriorityArgs is the args-in, args-out table for the
// create-default-priority rewrite with the key set to 3.
func TestBdCreateDefaultPriorityArgs(t *testing.T) {
	three := 3
	cases := []struct {
		name string
		in   []string
		want []string // nil: unchanged
	}{
		{"create", []string{"create", "t"}, []string{"create", "--priority", "3", "t"}},
		{"new alias", []string{"new", "t"}, []string{"new", "--priority", "3", "t"}},
		{"quick capture", []string{"q", "t"}, []string{"q", "--priority", "3", "t"}},
		{"create with flags", []string{"create", "t", "--type", "task", "--json"}, []string{"create", "--priority", "3", "t", "--type", "task", "--json"}},
		{"global flag before verb", []string{"--json", "create", "t"}, []string{"--json", "create", "--priority", "3", "t"}},
		{"global value flag before verb", []string{"-C", "/d", "create", "t"}, []string{"-C", "/d", "create", "--priority", "3", "t"}},
		{"priority after double dash", []string{"create", "t", "--", "-p"}, []string{"create", "--priority", "3", "t", "--", "-p"}},

		{"-p value", []string{"create", "t", "-p", "1"}, nil},
		{"--priority value", []string{"create", "t", "--priority", "0"}, nil},
		{"--priority=value", []string{"create", "t", "--priority=4"}, nil},
		{"-p joined", []string{"create", "t", "-p0"}, nil},
		{"short cluster with p", []string{"create", "t", "-qp", "1"}, nil},
		{"-p before title", []string{"create", "-p", "1", "t"}, nil},
		{"q with -p", []string{"q", "t", "-p", "2"}, nil},

		{"--file", []string{"create", "--file", "x.md"}, nil},
		{"--file=", []string{"create", "--file=x.md"}, nil},
		{"-f", []string{"create", "-f", "x.md"}, nil},
		{"-f joined", []string{"create", "-fx.md"}, nil},
		{"--graph", []string{"create", "--graph", "g.json"}, nil},
		{"--graph=", []string{"create", "--graph=g.json"}, nil},

		{"--priority= before verb", []string{"--priority=1", "create", "t"}, nil},
		{"-p= before verb", []string{"-p=1", "create", "t"}, nil},
		{"--file= before verb", []string{"--file=x.md", "create"}, nil},
		{"-f= before verb", []string{"-f=x.md", "create"}, nil},
		{"--graph= before verb", []string{"--graph=g.json", "create"}, nil},
		{"p and f in a value before verb", []string{"-C=/tmp/proj-f", "create", "t"}, []string{"-C=/tmp/proj-f", "create", "--priority", "3", "t"}},

		{"--help", []string{"create", "--help"}, nil},
		{"-h", []string{"create", "t", "-h"}, nil},
		{"q --help", []string{"q", "--help"}, nil},
		{"--help before verb", []string{"--help", "create"}, nil},

		{"update", []string{"update", "x", "--title", "y"}, nil},
		{"list", []string{"list"}, nil},
		{"show", []string{"show", "x"}, nil},
		{"gate create", []string{"gate", "create", "--title", "g"}, nil},
		{"bare bd", nil, nil},
		{"unrecognized flag hides verb", []string{"--bogus", "create", "t"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := append([]string(nil), tc.in...)
			got, inserted := bdCreateDefaultPriorityArgs(in, &three)
			want := tc.want
			if want == nil {
				want = tc.in
			}
			if inserted != (tc.want != nil) {
				t.Fatalf("inserted = %v, want %v (args %q)", inserted, tc.want != nil, tc.in)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("args = %q, want %q", got, want)
			}
			if !reflect.DeepEqual(in, tc.in) {
				t.Fatalf("input slice mutated: %q, was %q", in, tc.in)
			}
		})
	}
}

// TestBdCreateDefaultPriorityArgsUnset pins default-off: with the key unset
// nothing is inserted.
func TestBdCreateDefaultPriorityArgsUnset(t *testing.T) {
	in := []string{"create", "t"}
	got, inserted := bdCreateDefaultPriorityArgs(in, nil)
	if inserted || !reflect.DeepEqual(got, in) {
		t.Fatalf("bdCreateDefaultPriorityArgs(%q, nil) = %q, %v; want unchanged", in, got, inserted)
	}
}

// createPriorityFakeBd logs each invocation's argv and, for create, answers
// with a fixed JSON body on stdout, as bd create --json does.
const createPriorityFakeBd = `#!/bin/sh
case "$1" in version) echo 'bd version 1.3.2 (test)'; exit 0 ;; esac
printf '%s\n' "$*" >> "${BD_CALL_LOG}"
case "$1" in
  create) echo '{"id":"demo-new","title":"t","priority":3}' ;;
  *) : ;;
esac
`

// newCreatePriorityTestCity builds a city with a bound rig and a fake bd on
// PATH, with beadsTable appended to city.toml. It returns the call log path.
func newCreatePriorityTestCity(t *testing.T, beadsTable string) string {
	t.Helper()
	disableManagedDoltRecoveryForTest(t)
	origCityFlag, origRigFlag := cityFlag, rigFlag
	t.Cleanup(func() { cityFlag, rigFlag = origCityFlag, origRigFlag })
	cityFlag, rigFlag = "", ""

	cityDir := t.TempDir()
	toml := `[workspace]
name = "demo"
prefix = "demo"

[[rigs]]
name = "frontend"
path = "frontend"
prefix = "fe"
` + beadsTable
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(cityDir, ".beads"), filepath.Join(cityDir, "frontend", ".beads")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "bd"), []byte(createPriorityFakeBd), 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "bd-calls.log")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("BD_CALL_LOG", log)
	t.Setenv("GC_CITY_PATH", cityDir)
	t.Setenv("GC_RIG", "")
	setCwd(t, cityDir)
	return log
}

const createPriorityNotice = "gc bd: no -p given, filed at P3 ([beads] create_default_priority)\n"

// TestGcBdCreateDefaultPriorityPassthrough runs the passthrough end to end
// against a fake bd: the key set inserts --priority after the verb, keeps bd's
// stdout byte for byte, and adds one stderr line; the key unset changes
// nothing and prints no line.
func TestGcBdCreateDefaultPriorityPassthrough(t *testing.T) {
	const beadsOn = "\n[beads]\ncreate_default_priority = 3\n"
	const bdStdout = "{\"id\":\"demo-new\",\"title\":\"t\",\"priority\":3}\n"
	cases := []struct {
		name       string
		beads      string
		args       []string
		wantCall   string
		wantNotice bool
	}{
		{"set, create --json", beadsOn, []string{"create", "t", "--json"}, "create --priority 3 t --json", true},
		{"set, rig flag before verb", beadsOn, []string{"--rig", "frontend", "create", "t", "--json"}, "create --priority 3 t --json", true},
		{"set, explicit -p", beadsOn, []string{"create", "t", "-p", "1", "--json"}, "create t -p 1 --json", false},
		{"unset", "", []string{"create", "t", "--json"}, "create t --json", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			log := newCreatePriorityTestCity(t, tc.beads)
			var stdout, stderr bytes.Buffer
			if got := doBd(tc.args, &stdout, &stderr); got != 0 {
				t.Fatalf("doBd(%q) = %d, want 0; stderr=%q", tc.args, got, stderr.String())
			}
			if stdout.String() != bdStdout {
				t.Fatalf("stdout = %q, want bd's own %q", stdout.String(), bdStdout)
			}
			calls := singleExecBdCalls(t, log)
			if len(calls) != 1 || calls[0] != tc.wantCall {
				t.Fatalf("bd invocations = %q, want exactly %q", calls, tc.wantCall)
			}
			wantNotices := 0
			if tc.wantNotice {
				wantNotices = 1
			}
			if n := strings.Count(stderr.String(), createPriorityNotice); n != wantNotices {
				t.Fatalf("stderr = %q, want the notice %d time(s)", stderr.String(), wantNotices)
			}
			if !tc.wantNotice && strings.Contains(stderr.String(), "create_default_priority") {
				t.Fatalf("stderr = %q, want no create_default_priority line", stderr.String())
			}
		})
	}
}
