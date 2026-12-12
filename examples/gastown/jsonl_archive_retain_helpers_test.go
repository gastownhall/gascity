//go:build unix

package gastown_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

const retainDay int64 = 86400

type retainHistoryFixture struct {
	repo, stateDir, state, bin, log string
	now                             int64
	ids                             []string
	times                           []int64
	env                             map[string]string
	extraRoots                      []string
	unset                           []string
}

type retainGitCall struct {
	Args      []string          `json:"args"`
	Env       map[string]string `json:"env"`
	Forbidden bool              `json:"forbidden"`
}

type retainResult struct {
	stdout, stderr string
	code           int
	calls          []retainGitCall
}

func newRetainHistory(t *testing.T, ages ...int64) *retainHistoryFixture {
	t.Helper()
	f := &retainHistoryFixture{repo: filepath.Join(t.TempDir(), "archive with spaces"), stateDir: t.TempDir(), bin: t.TempDir(), log: filepath.Join(t.TempDir(), "git.jsonl"), now: time.Now().Unix()}
	f.state = filepath.Join(f.stateDir, "jsonl-export-state.json")
	f.env = map[string]string{
		"GC_JSONL_ARCHIVE_REPO": f.repo, "GC_PACK_STATE_DIR": f.stateDir,
		"GC_JSONL_ARCHIVE_BRANCH": "main", "GC_JSONL_LOCAL_HISTORY_DAYS": "7", "GC_JSONL_LOCAL_HISTORY_SEAL": "none",
		"RETAIN_NOW": fmt.Sprint(f.now), "RETAIN_GIT_LOG": f.log, "RETAIN_GIT_FAIL": "",
		"PATH":                f.bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_TERMINAL_PROMPT": "0",
		"GIT_DIR": "", "GIT_WORK_TREE": "", "GIT_INDEX_FILE": "", "GIT_OBJECT_DIRECTORY": "", "GIT_ALTERNATE_OBJECT_DIRECTORIES": "",
	}
	f.git(t, 0, "", "init", "-q", "-b", "main", f.repo)
	f.git(t, 0, "", "-C", f.repo, "config", "user.name", "Retention fixture")
	f.git(t, 0, "", "-C", f.repo, "config", "user.email", "retention@example.invalid")
	for i, age := range ages {
		f.commit(t, f.now-age, fmt.Sprintf("snapshot-%d", i))
	}
	writeExecutable(t, filepath.Join(f.bin, "git"), strings.ReplaceAll(retainGitSpy, "REAL_GIT_PATH", fmt.Sprintf("%q", lookPathGit(t))))
	datePath, err := exec.LookPath("date")
	if err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(f.bin, "date"), `#!/bin/sh
if [ "$#" = 1 ] && [ "$1" = '+%s' ]; then printf '%s\n' "$RETAIN_NOW"; exit 0; fi
exec `+fmt.Sprintf("%q", datePath)+` "$@"
`)
	return f
}

func newDueRetainHistory(t *testing.T) *retainHistoryFixture {
	t.Helper()
	return newRetainHistory(t, 12*retainDay, 10*retainDay, 7*retainDay, 0)
}

// git is the sole new process construction site: dated commits and literal
// commit objects require real Git, not a model of its object database.
func (f *retainHistoryFixture) git(t *testing.T, epoch int64, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command(lookPathGit(t), args...)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0")
	if epoch != 0 {
		stamp := fmt.Sprintf("@%d +0000", epoch)
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
	}
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *retainHistoryFixture) commit(t *testing.T, epoch int64, title string) {
	t.Helper()
	path := filepath.Join(f.repo, "beads", "issues.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(fmt.Sprintf("{\"id\":%q,\"title\":%q}\n", title, title)), 0o600); err != nil {
		t.Fatal(err)
	}
	f.git(t, 0, "", "-C", f.repo, "add", "--", "beads/issues.jsonl")
	f.git(t, epoch, "", "-C", f.repo, "-c", "maintenance.auto=false", "-c", "gc.auto=0", "commit", "-qm", title)
	f.ids = append(f.ids, f.git(t, 0, "", "-C", f.repo, "rev-parse", "HEAD"))
	f.times = append(f.times, epoch)
}

func (f *retainHistoryFixture) writeState(t *testing.T, suffix, body string) {
	t.Helper()
	if err := os.WriteFile(f.state+suffix, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *retainHistoryFixture) calls(t *testing.T) []retainGitCall {
	t.Helper()
	body, err := os.ReadFile(f.log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var calls []retainGitCall
	for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		var call retainGitCall
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, call)
	}
	return calls
}

func (f *retainHistoryFixture) snapshot(t *testing.T) map[string]string {
	t.Helper()
	result := map[string]string{}
	for _, root := range append([]string{f.repo, f.stateDir}, f.extraRoots...) {
		if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			result[path] = entry.Type().String()
			if entry.Type().IsRegular() {
				body, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				result[path] += fmt.Sprintf(" %x", sha256.Sum256(body))
			} else if entry.Type()&os.ModeSymlink != 0 {
				target, err := os.Readlink(path)
				if err != nil {
					return err
				}
				result[path] += " " + target
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	return result
}

func (f *retainHistoryFixture) invoke(t *testing.T, args ...string) retainResult {
	t.Helper()
	before, count := f.snapshot(t), len(f.calls(t))
	cmd := scriptCmd("", coreScriptPath("jsonl-archive-retain.sh"), f.env)
	cmd.Args = append(cmd.Args, args...)
	for _, key := range f.unset {
		filtered := cmd.Env[:0]
		for _, entry := range cmd.Env {
			if !strings.HasPrefix(entry, key+"=") {
				filtered = append(filtered, entry)
			}
		}
		cmd.Env = filtered
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("planner CLI could not execute: %v", err)
		}
		code = exitErr.ExitCode()
	}
	if !reflect.DeepEqual(before, f.snapshot(t)) {
		t.Error("read-only planner changed archive/worktree/state bytes or created an entry")
	}
	calls := f.calls(t)[count:]
	for _, call := range calls {
		found := false
		for i, arg := range call.Args {
			if arg == "-C" && i+1 < len(call.Args) && call.Args[i+1] == f.repo {
				found = true
			}
		}
		if !found || len(call.Env) != 0 || call.Forbidden {
			t.Error("planner Git call did not isolate the explicit archive and ambient Git controls")
		}
	}
	return retainResult{stdout: stdout.String(), stderr: stderr.String(), code: code, calls: calls}
}

func (f *retainHistoryFixture) plan(t *testing.T, status, reason string, args ...string) map[string]any {
	t.Helper()
	r := f.invoke(t, args...)
	if r.code != 0 {
		t.Fatalf("planner exit=%d, want0\n%s", r.code, r.stderr)
	}
	d := json.NewDecoder(strings.NewReader(r.stdout))
	var body map[string]any
	if err := d.Decode(&body); err != nil {
		t.Fatalf("planner stdout must be one JSON object: %v", err)
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		t.Fatal("planner stdout has extra JSON or human output")
	}
	if body["status"] != status || body["reason"] != reason {
		t.Fatalf("planner status/reason=%v/%v, want%s/%s\nstderr:%s", body["status"], body["reason"], status, reason, r.stderr)
	}
	if status != "disabled" {
		value := f.env["GC_JSONL_LOCAL_HISTORY_DAYS"]
		for i, arg := range args {
			if arg == "--days" && i+1 < len(args) {
				value = args[i+1]
			}
		}
		days, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			t.Fatal("invalid expected DAYS fixture", err)
		}
		retainNumber(t, body, "days", days)
		// An unborn branch can be recognized before reading the clock. Other
		// not-due results and late skips necessarily computed the window.
		windowKnown := status == "planned" || (status == "not-due" && len(f.ids) > 0) || reason == "tip-outside-window" || reason == "unreplayable-commit"
		if windowKnown || reason == "clock-behind-tip" {
			now, err := strconv.ParseInt(f.env["RETAIN_NOW"], 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			retainNumber(t, body, "now_epoch", now)
			if windowKnown {
				retainNumber(t, body, "cutoff_epoch", now-days*retainDay)
			}
		}
	}
	return body
}

func (f *retainHistoryFixture) usageError(t *testing.T, message string, args ...string) retainResult {
	t.Helper()
	r := f.invoke(t, args...)
	if r.code != 2 || strings.TrimSpace(r.stdout) != "" || !strings.Contains(r.stderr, message) {
		t.Errorf("bad invocation: exit=%d, want2 and diagnostic containing%q; stdout=%q stderr=%q", r.code, message, r.stdout, r.stderr)
	}
	if len(r.calls) != 0 {
		t.Error("invocation validation must finish before any Git command")
	}
	return r
}

func (f *retainHistoryFixture) extraHeader(t *testing.T, index int, header string) {
	t.Helper()
	f.rewriteCommit(t, index, func(body string) string {
		return strings.Replace(body, "\n\n", "\n"+header+"\n\n", 1)
	})
}

func (f *retainHistoryFixture) rewriteCommit(t *testing.T, index int, transform func(string) string) {
	t.Helper()
	old := append([]string(nil), f.ids...)
	for i := index; i < len(old); i++ {
		body := f.git(t, 0, "", "-C", f.repo, "cat-file", "commit", old[i]) + "\n"
		if i == index {
			body = transform(body)
		} else {
			body = strings.Replace(body, "parent "+old[i-1]+"\n", "parent "+f.ids[i-1]+"\n", 1)
		}
		f.ids[i] = f.git(t, 0, body, "-C", f.repo, "hash-object", "--literally", "-t", "commit", "-w", "--stdin")
	}
	f.git(t, 0, "", "-C", f.repo, "update-ref", "refs/heads/main", f.ids[len(f.ids)-1])
}

// The spy records actual argv/env, passes all read probes to real Git and
// refuses writes before they could contact any remote or change the fixture.
const retainGitSpy = `#!/usr/bin/env python3
import json, os, sys
args=sys.argv[1:]
names=['GIT_DIR','GIT_WORK_TREE','GIT_INDEX_FILE','GIT_OBJECT_DIRECTORY','GIT_ALTERNATE_OBJECT_DIRECTORIES','GIT_CONFIG_COUNT','GIT_CONFIG_PARAMETERS']
env={k:v for k,v in os.environ.items() if k in names or k.startswith(('GIT_CONFIG_KEY_','GIT_CONFIG_VALUE_'))}
at=0
while at<len(args):
    if args[at] in ['-C','-c','--git-dir','--work-tree']: at+=2
    elif args[at].startswith('-'): at+=1
    else: break
verb=args[at] if at<len(args) else ''
tail=args[at+1:]
read_verbs={'rev-parse','for-each-ref','rev-list','log','cat-file','show','show-ref','ls-files','ls-tree','diff-tree','diff-index','describe','name-rev','count-objects'}
forbidden=verb not in read_verbs
if verb=='symbolic-ref':
    flags=[a for a in tail if a.startswith('-')]
    forbidden=len([a for a in tail if not a.startswith('-')])!=1 or any(a not in ['-q','--quiet','--short','--recurse','--no-recurse'] for a in flags)
if verb=='remote': forbidden=bool(tail) and not all(a in ['-v','--verbose'] for a in tail) and tail[0]!='get-url'
if verb=='worktree': forbidden=not tail or tail[0]!='list'
if verb in ['tag','branch']:
    read_flags=['--show-current','--list','-l','--contains','--merged','-a','-r']
    write_flags=['-d','-D','--delete','-m','-M','--move','-c','-C','--copy','-f','--force','-s','--sign','--annotate']
    if verb=='tag': write_flags.append('-a')
    forbidden=bool(tail) and (not any(a in read_flags or a.startswith('--format=') for a in tail) or any(a in write_flags for a in tail))
if verb=='config':
    forbidden=not any(a in ['get','list','--get','--get-all','--get-regexp','--list','-l'] for a in tail) or any(a in ['set','unset','edit','--add','--replace-all','--unset','--unset-all','--edit','-e','--rename-section','--remove-section'] for a in tail)
if any(a=='--output' or a.startswith('--output=') for a in tail): forbidden=True
with open(os.environ['RETAIN_GIT_LOG'],'a') as log: log.write(json.dumps({'args':args,'env':env,'forbidden':forbidden})+'\n')
if forbidden: sys.exit('fixture blocked mutating Git command')
if os.environ.get('RETAIN_GIT_FAIL') in ['all',verb]:
    print('fixture unreadable Git probe',file=sys.stderr)
    sys.exit(128)
os.execv(REAL_GIT_PATH,[REAL_GIT_PATH]+args)
`
