//go:build unix

package scripts_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// packageRowsRecord is a `go test -json` record in the shape go writes it: two
// packages at once, a failed subtest, a passing test that prints lines that
// look like results, a timeout, a build failure, and a package without tests.
const packageRowsRecord = `{"ImportPath":"ex.test/broken","Action":"build-output","Output":"undefined: nope\n"}
{"ImportPath":"ex.test/broken","Action":"build-fail"}
{"Action":"output","Package":"ex.test/broken","Output":"FAIL\tex.test/broken [build failed]\n"}
{"Action":"fail","Package":"ex.test/broken","Elapsed":0,"FailedBuild":"ex.test/broken"}
{"Action":"output","Package":"ex.test/none","Output":"?   \tex.test/none\t[no test files]\n"}
{"Action":"skip","Package":"ex.test/none","Elapsed":0}
{"Action":"output","Package":"ex.test/bad","Test":"TestP/sub","Output":"--- FAIL: TestP/sub (0.00s)\n"}
{"Action":"fail","Package":"ex.test/bad","Test":"TestP/sub","Elapsed":0}
{"Action":"output","Package":"ex.test/good","Test":"TestA","Output":"--- PASS: TestA (0.00s)\n"}
{"Action":"pass","Package":"ex.test/good","Test":"TestA","Elapsed":0}
{"Action":"output","Package":"ex.test/good","Output":"PASS\n"}
{"Action":"output","Package":"ex.test/good","Output":"ok  \tex.test/good\t0.004s\n"}
{"Action":"pass","Package":"ex.test/good","Elapsed":0.004}
{"Action":"output","Package":"ex.test/bad","Test":"TestP","Output":"--- FAIL: TestP (0.00s)\n"}
{"Action":"fail","Package":"ex.test/bad","Test":"TestP","Elapsed":0}
{"Action":"output","Package":"ex.test/bad","Test":"TestQuote","Output":"--- FAIL: TestOther (0.00s)\n"}
{"Action":"output","Package":"ex.test/bad","Test":"TestQuote","Output":"ok  \tex.test/bad\t9s\n"}
{"Action":"pass","Package":"ex.test/bad","Test":"TestQuote","Elapsed":0}
{"Action":"output","Package":"ex.test/bad","Output":"FAIL\n"}
{"Action":"output","Package":"ex.test/bad","Output":"FAIL\tex.test/bad\t0.005s\n"}
{"Action":"fail","Package":"ex.test/bad","Elapsed":0.005}
{"Action":"output","Package":"ex.test/slow","Test":"TestHang","Output":"panic: test timed out after 2s\n"}
{"Action":"output","Package":"ex.test/slow","Test":"TestHang","Output":"\trunning tests:\n"}
{"Action":"output","Package":"ex.test/slow","Test":"TestHang","Output":"\t\tTestHang (2s)\n"}
{"Action":"output","Package":"ex.test/slow","Test":"TestHang","Output":"\n"}
{"Action":"output","Package":"ex.test/slow","Test":"TestHang","Output":"goroutine 21 [running]:\n"}
{"Action":"output","Package":"ex.test/slow","Output":"FAIL\tex.test/slow\t2.006s\n"}
{"Action":"fail","Package":"ex.test/slow","Elapsed":2.006}
{"Action":"run","Package":"ex.test/cut","Test":"TestNeverEnded"}
`

const packageRowsWant = `FAIL	ex.test/broken [build failed]
ok  	ex.test/good	0.004s
--- FAIL: TestP/sub (0.00s)
--- FAIL: TestP (0.00s)
FAIL	ex.test/bad	0.005s
panic: test timed out after 2s
	running tests:
		TestHang (2s)
FAIL	ex.test/slow	2.006s
`

func writePackageRowsFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGoTestPackageRows(t *testing.T) {
	record := writePackageRowsFile(t, "record.jsonl", packageRowsRecord)
	raw := "?   \tex.test/none\t[no test files]\nok  \tex.test/good\t(cached)\n" +
		"=== RUN   TestP\n--- FAIL: TestP (0.00s)\n    --- FAIL: TestP/sub (0.00s)\n        a_test.go:3: x\nFAIL\nFAIL\tex.test/bad\t0.005s\n" +
		"panic: test timed out after 2s\n\trunning tests:\n\t\tTestHang (2s)\n\ngoroutine 21 [running]:\nFAIL\tex.test/slow\t2.006s\nFAIL\n"
	rawWant := "ok  \tex.test/good\t(cached)\n" +
		"--- FAIL: TestP (0.00s)\n    --- FAIL: TestP/sub (0.00s)\nFAIL\tex.test/bad\t0.005s\n" +
		"panic: test timed out after 2s\n\trunning tests:\n\t\tTestHang (2s)\nFAIL\tex.test/slow\t2.006s\n"
	for _, tt := range []struct {
		name, log, want string
		wantErr         bool
	}{
		{name: "record", log: "observable go test: log=" + record + "\nok  \tex.test/tail\t1s\n", want: packageRowsWant},
		{name: "two records", log: "observable go test: log=" + record + "\nobservable go test: log=" + record + "\n", want: packageRowsWant + packageRowsWant},
		{name: "raw go output", log: raw, want: rawWant},
		{name: "no results", log: "make: nothing to do\n"},
		{name: "missing record", log: "observable go test: log=" + record + ".gone\n", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cmd := testCommand(filepath.Join(repoRoot(t), "scripts", "go-test-package-rows"), writePackageRowsFile(t, "job.log", tt.log))
			out, err := cmd.Output()
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error %v", err, tt.wantErr)
			}
			if string(out) != tt.want {
				t.Fatalf("rows:\n%s\nwant:\n%s", out, tt.want)
			}
		})
	}
}

// TestFanOutPrintsPackageRowsBeforeEachJobResult covers what a reader of the
// shared output relies on: the package results of a job stand in one piece
// directly before its result line, for green and red jobs, and a record that
// cannot be read never changes a job's result.
func TestFanOutPrintsPackageRowsBeforeEachJobResult(t *testing.T) {
	record := writePackageRowsFile(t, "record.jsonl", packageRowsRecord)
	env := []string{"TEST_LOCAL_PACKAGE_ROWS=" + filepath.Join(repoRoot(t), "scripts", "go-test-package-rows")}
	named := "echo 'observable go test: log=" + record + "'"

	out, err := runFanOut(t, t.TempDir(), 3, []string{"a::" + named, "b::" + named, "c::" + named + "; exit 3"}, env)
	if err == nil {
		t.Fatalf("a failed job left the fan-out green:\n%s", out)
	}
	for _, result := range []string{"[a] ok\n", "[b] ok\n", "[c] FAILED (exit 3)"} {
		if !strings.Contains(string(out), packageRowsWant+result) {
			t.Errorf("no complete block directly before %q:\n%s", result, out)
		}
	}

	out, err = runFanOut(t, t.TempDir(), 1, []string{"gone::echo 'observable go test: log=" + record + ".gone'"}, env)
	if err != nil {
		t.Fatalf("an unreadable record made a green job fail: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "[gone] warning: package results incomplete") || !strings.Contains(string(out), "[gone] ok\n") {
		t.Errorf("want a warning and a green job:\n%s", out)
	}
}
