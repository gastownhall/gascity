package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/mail"
	"github.com/gastownhall/gascity/internal/mail/beadmail"
)

// These tests are serial: run(), the invocation memos, cwd and composition
// counters are process-scoped. No message or store belongs to a live city.
type shortCommandFixture struct {
	city, rig, worktree, outside string
	message                      mail.Message
	mailProvider                 *beadmail.Provider
	store                        *beads.FileStore
}

const shortCommandRecipient = "human"

func shortCommandEnv(t *testing.T, values map[string]string) {
	t.Helper()
	for key, value := range values {
		t.Setenv(key, value)
	}
}

func shortCommandWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newShortCommandFixture(t *testing.T) shortCommandFixture {
	t.Helper()
	clearGCEnv(t)
	resetFlags(t)
	shortCommandEnv(t, map[string]string{
		"GC_BEADS": "file", "GC_SESSION": "fake", "GC_NO_API": "1",
		"GC_DOLT": "skip", "GC_BOOTSTRAP": "skip", "GC_DEBUG": "0",
	})
	f := shortCommandFixture{city: canonicalTestPath(t.TempDir()), outside: t.TempDir()}
	f.rig = filepath.Join(f.city, "rigs", "alpha")
	f.worktree = filepath.Join(f.city, ".gc", "worktrees", "alpha", "worker")
	for _, path := range []string{filepath.Join(f.city, ".gc"), filepath.Join(f.rig, ".gc"), f.worktree} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	shortCommandWrite(t, filepath.Join(f.worktree, ".beads", "redirect"), filepath.Join(f.rig, ".beads")+"\n")
	shortCommandWrite(t, filepath.Join(f.city, "city.toml"), `include = ["fragment.toml"]
[workspace]
[workspace.env]
CANARY = "untouched"
[session]
provider = "fake"
[beads]
provider = "file"
[[rigs]]
name = "alpha"
prefix = "al"
`)
	if err := config.PersistWorkspaceSiteBinding(fsys.OSFS{}, f.city, "short-command-city", "sc"); err != nil {
		t.Fatal(err)
	}
	if err := config.PersistRigSiteBindings(fsys.OSFS{}, f.city, []config.Rig{{Name: "alpha", Path: f.rig, Prefix: "al"}}); err != nil {
		t.Fatal(err)
	}
	shortCommandWrite(t, filepath.Join(f.city, "fragment.toml"), "[mail]\nprovider = \"\"\n")
	shortCommandWrite(t, filepath.Join(f.city, "agents", "worker", "agent.toml"), `[env]
NESTED_CANARY = "untouched"
`)
	writeBuiltinImportsFixture(t, f.city, "core")
	shortCommandEnv(t, map[string]string{"GC_CITY": f.city})
	setCwd(t, f.city)
	resetCLIStorageRoutes(t)
	// Warm the builtin assets and the ordinary loader before any count delta.
	if _, err := loadCityConfig(f.city, io.Discard); err != nil {
		t.Fatalf("warm composed fixture: %v", err)
	}
	var err error
	f.store, err = beads.OpenFileStore(fsys.OSFS{}, filepath.Join(f.city, ".gc", "beads.json"), beads.WithFileStoreIDPrefix("sc"))
	if err != nil {
		t.Fatal(err)
	}
	f.mailProvider = beadmail.NewWithStores(beads.MailStore{Store: f.store}, beads.SessionStore{Store: f.store})
	f.message, err = f.mailProvider.Send("fixture-sender", shortCommandRecipient, "fixture-only subject", "fixture-only body")
	if err != nil {
		t.Fatal(err)
	}
	return f
}

type shortCommandResult struct {
	code        int
	out, errout string
	loads       int64
	wall        time.Duration
}

// executeShortCommandControl constructs the same root (discovery included)
// and executes it without run()'s invocation-level scopes. Existing per-command
// scopes still run. This is the repeated-load boundary, not a second algorithm.
func executeShortCommandControl(args []string, stdout, stderr io.Writer) int {
	defer func() { _ = closeCLIStorageRoutes() }()
	previousCity, previousRig := cityFlag, rigFlag
	previousContext, previousURL, previousName := contextFlag, cityURLFlag, cityNameFlag
	cityFlag, rigFlag, contextFlag, cityURLFlag, cityNameFlag = "", "", "", "", ""
	defer func() {
		cityFlag, rigFlag = previousCity, previousRig
		contextFlag, cityURLFlag, cityNameFlag = previousContext, previousURL, previousName
	}()
	options := rootCommandOptionsForArgs(args)
	root := newRootCmdWithOptions(stdout, stderr, options)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	if options.discoverPackCommands {
		materializePackCommandTreeForArgs(root, args, stdout, stderr)
	}
	_, err := root.ExecuteC()
	if err != nil {
		return commandExitCode(err)
	}
	return 0
}

func measureShortCommand(t *testing.T, f shortCommandFixture, args []string, control bool) shortCommandResult {
	t.Helper()
	var out, errout bytes.Buffer
	previousStderr := cliStorageStderr
	cliStorageStderr = &errout
	defer func() { cliStorageStderr = previousStderr }()
	if err := closeCLIStorageRoutes(); err != nil {
		t.Fatal(err)
	}
	before := config.ComposedLoadCount()
	start := time.Now()
	code := 0
	if control {
		code = executeShortCommandControl(args, &out, &errout)
	} else {
		code = run(args, &out, &errout)
	}
	result := shortCommandResult{code: code, out: out.String(), errout: errout.String(), loads: config.ComposedLoadCount() - before, wall: time.Since(start)}
	// Only generated fixture identity/time fields and temp paths differ
	// between sacrificial arms; preserve every other byte of the answers.
	replacer := strings.NewReplacer(f.city, "<city>", filepath.ToSlash(f.city), "<city>", f.outside, "<outside>", filepath.ToSlash(f.outside), "<outside>", f.message.ID, "<message>", f.message.ThreadID, "<thread>", f.message.CreatedAt.Format(time.RFC3339Nano), "2000-01-01T00:00:00Z")
	result.out, result.errout = replacer.Replace(result.out), replacer.Replace(result.errout)
	t.Logf("control=%v args=%q compositions=%d wall=%s code=%d", control, args, result.loads, result.wall, result.code)
	if currentInvocationConfigMemo() != nil {
		t.Error("command returned with its config memo scope still open")
	}
	return result
}

func shortCommandArgs(verb string, f shortCommandFixture) []string {
	switch verb {
	case "read":
		return []string{"mail", "read", f.message.ID, "--json"}
	case "session":
		return []string{"session", "list", "--json"}
	default:
		return []string{"mail", verb, shortCommandRecipient, "--json"}
	}
}

func assertShortCommandAnswer(t *testing.T, verb string, result shortCommandResult) {
	t.Helper()
	if !json.Valid([]byte(result.out)) {
		t.Fatalf("command did not return JSON: %+v", result)
	}
	switch verb {
	case "count":
		var answer mailCountJSONResult
		if err := json.Unmarshal([]byte(result.out), &answer); err != nil {
			t.Fatal(err)
		}
		if answer.Recipient != shortCommandRecipient || answer.Total != 1 || answer.Unread != 1 {
			t.Errorf("wrong fixture mailbox: %+v", answer)
		}
	case "read":
		var answer mailMessageJSONResult
		if err := json.Unmarshal([]byte(result.out), &answer); err != nil {
			t.Fatal(err)
		}
		if answer.Message.To != shortCommandRecipient || answer.Message.Subject != "fixture-only subject" || !answer.Message.Read {
			t.Errorf("wrong read result: %+v", answer)
		}
	case "inbox":
		var answer mailInboxJSONResult
		if err := json.Unmarshal([]byte(result.out), &answer); err != nil {
			t.Fatal(err)
		}
		if answer.Recipient != shortCommandRecipient || len(answer.Messages) != 1 || answer.Messages[0].Subject != "fixture-only subject" {
			t.Errorf("wrong fixture inbox: %+v", answer)
		}
	case "session":
		if !strings.Contains(result.out, `"sessions":[]`) {
			t.Errorf("empty fixture session list changed: %s", result.out)
		}
	}
}

// TestShortCommandsBoundRealCompositions catches repeated full composition in
// the actual CLI entry, including root construction and file-store prefixes.
func TestShortCommandsBoundRealCompositions(t *testing.T) {
	for _, verb := range []string{"count", "read", "inbox", "session"} {
		t.Run(verb, func(t *testing.T) {
			var control, optimized shortCommandResult
			for _, arm := range []bool{true, false} {
				t.Run(fmt.Sprintf("control=%v", arm), func(t *testing.T) {
					f := newShortCommandFixture(t)
					previous := openStoreFactoryForCity
					t.Cleanup(func() { openStoreFactoryForCity = previous })
					openStoreFactoryForCity = func(ctx context.Context, opts beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
						if !samePath(opts.CityPath, f.city) {
							t.Errorf("store opened for city %q, want %q", opts.CityPath, f.city)
						}
						if got := currentInvocationConfigMemo() != nil; got == arm {
							t.Errorf("config scope at store open = %v, want %v", got, !arm)
						}
						return previous(ctx, opts)
					}
					result := measureShortCommand(t, f, shortCommandArgs(verb, f), arm)
					if result.code != 0 {
						t.Fatalf("command failed: stdout=%s stderr=%s", result.out, result.errout)
					}
					assertShortCommandAnswer(t, verb, result)
					if arm {
						control = result
						if result.loads <= 2 {
							t.Errorf("negative control composed %d times; fixture must exercise the repeated-load defect", result.loads)
						}
					} else {
						optimized = result
						if result.loads > 2 {
							t.Errorf("short command composed city config %d times, want at most 2 real compositions", result.loads)
						}
					}
				})
			}
			if control.code != optimized.code || control.out != optimized.out || control.errout != optimized.errout {
				t.Errorf("optimization changed command result:\ncontrol=%+v\noptimized=%+v", control, optimized)
			}
		})
	}
}

func configureShortCommandContext(t *testing.T, f shortCommandFixture, mode string) []string {
	t.Helper()
	switch mode {
	case "rig":
		setCwd(t, f.rig)
	case "worktree":
		setCwd(t, f.worktree)
	case "explicit-city":
		setCwd(t, f.outside)
		shortCommandEnv(t, map[string]string{"GC_CITY": ""})
		return []string{"--city", f.city}
	case "outside-env":
		setCwd(t, f.outside)
	case "gc-dir-fallback":
		setCwd(t, f.rig)
		shortCommandEnv(t, map[string]string{"GC_DIR": f.outside})
	case "site-binding":
		if err := config.PersistRigSiteBindings(fsys.OSFS{}, f.city, []config.Rig{{Name: "alpha", Path: f.outside, Prefix: "al"}}); err != nil {
			t.Fatal(err)
		}
		setCwd(t, f.outside)
	case "rig-flag":
		return []string{"--rig", "alpha"}
	}
	return nil
}

func TestShortCommandsPreserveContextAndAnswers(t *testing.T) {
	for _, row := range []struct{ mode, verb string }{
		{"rig", "count"},
		{"worktree", "inbox"},
		{"explicit-city", "read"},
		{"outside-env", "session"},
		{"gc-dir-fallback", "count"},
		{"site-binding", "inbox"},
		{"rig-flag", "count"},
	} {
		t.Run(row.mode, func(t *testing.T) {
			var results []shortCommandResult
			for _, control := range []bool{true, false} {
				t.Run(fmt.Sprintf("control=%v", control), func(t *testing.T) {
					f := newShortCommandFixture(t)
					args := append(configureShortCommandContext(t, f, row.mode), shortCommandArgs(row.verb, f)...)
					// Resolve the row independently, before the measured entry.
					// The test-binary ambient-city guard remains in force; GC_CITY
					// pins only our temp city while cwd/GC_DIR select its rig.
					if row.mode == "explicit-city" {
						cityFlag = f.city
					}
					if row.mode == "rig-flag" {
						rigFlag = "alpha"
					}
					ctx, err := resolveCommandContext(nil)
					cityFlag, rigFlag = "", ""
					if err != nil || !samePath(ctx.CityPath, f.city) {
						t.Fatalf("fixture context = %+v, %v; want city %s", ctx, err, f.city)
					}
					wantRig := "alpha"
					if row.mode == "explicit-city" || row.mode == "outside-env" {
						wantRig = ""
					}
					if ctx.RigName != wantRig {
						t.Fatalf("context rig = %q, want %q", ctx.RigName, wantRig)
					}
					result := measureShortCommand(t, f, args, control)
					results = append(results, result)
					if result.code != 0 {
						t.Fatalf("context command failed: stdout=%s stderr=%s", result.out, result.errout)
					}
					assertShortCommandAnswer(t, row.verb, result)
					if !control && result.loads > 2 {
						t.Errorf("%s composed %d times, want at most 2", row.mode, result.loads)
					}
				})
			}
			if len(results) == 2 && (results[0].code != results[1].code || results[0].out != results[1].out || results[0].errout != results[1].errout) {
				t.Errorf("context answer changed: control=%+v optimized=%+v", results[0], results[1])
			}
		})
	}
}

func TestShortCommandFilePrefixesReuseComposition(t *testing.T) {
	f := newShortCommandFixture(t)
	defer beginInvocationConfigMemo()()
	if _, _, err := loadComposedCityConfig(fsys.OSFS{}, filepath.Join(f.city, "city.toml"), invocationMemoLoadOptions); err != nil {
		t.Fatal(err)
	}
	before := config.ComposedLoadCount()
	if got := effectiveFileStorePrefix(f.city, f.city); got != "sc" {
		t.Errorf("city prefix = %q, want sc", got)
	}
	if got := effectiveFileStorePrefix(f.rig, f.city); got != "al" {
		t.Errorf("rig prefix = %q, want al", got)
	}
	if got := config.ComposedLoadCount() - before; got != 0 {
		t.Errorf("prefix reads performed %d extra full compositions inside the memo, want 0", got)
	}
}

func TestShortCommandsDoNotMutateSharedConfig(t *testing.T) {
	for _, verb := range []string{"count", "read", "inbox", "session"} {
		t.Run(verb, func(t *testing.T) {
			f := newShortCommandFixture(t)
			end := beginInvocationConfigMemo()
			t.Cleanup(end)
			var out, errout bytes.Buffer
			if code := run(shortCommandArgs(verb, f), &out, &errout); code != 0 {
				t.Fatalf("command exit=%d: %s", code, errout.String())
			}
			memo := currentInvocationConfigMemo()
			if memo == nil || len(memo.entries) == 0 {
				t.Fatal("outer memo did not capture any config; mutation canary is vacuous")
			}
			for path, entry := range memo.entries {
				fresh, prov, err := config.LoadWithIncludesOptions(fsys.OSFS{}, path, invocationMemoLoadOptions)
				if err != nil {
					t.Fatal(err)
				}
				again, againProv, err := config.LoadWithIncludesOptions(fsys.OSFS{}, path, invocationMemoLoadOptions)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(fresh, again) || !reflect.DeepEqual(prov, againProv) {
					t.Fatal("two fresh compositions differ; mutation canary cannot establish equality")
				}
				if !reflect.DeepEqual(entry.cfg, fresh) || !reflect.DeepEqual(entry.prov, prov) {
					t.Errorf("%s wrote through shared config or Provenance for %s", verb, path)
				}
			}
		})
	}
}

func TestShortCommandsCloseScopeOnStoreErrors(t *testing.T) {
	for _, verb := range []string{"count", "read", "inbox", "session"} {
		t.Run(verb, func(t *testing.T) {
			f := newShortCommandFixture(t)
			previous := openStoreFactoryForCity
			t.Cleanup(func() { openStoreFactoryForCity = previous })
			observed := false
			openStoreFactoryForCity = func(context.Context, beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
				observed = true
				if currentInvocationConfigMemo() == nil {
					t.Error("one-shot command did not open an invocation config memo")
				}
				return beads.StoreOpenResult{}, fmt.Errorf("fixture store unavailable")
			}
			result := measureShortCommand(t, f, shortCommandArgs(verb, f), false)
			if !observed || result.code == 0 {
				t.Errorf("store error was hidden: opened=%v code=%d stdout=%q stderr=%q", observed, result.code, result.out, result.errout)
			}
		})
	}
}

func TestShortSessionAPIStillBoundsComposition(t *testing.T) {
	f := newShortCommandFixture(t)
	shortCommandEnv(t, map[string]string{"GC_NO_API": ""})
	handler := okSessionsHandler(t)
	requests := 0
	client := api.NewCityScopedClientWithHTTPClient("http://fixture.invalid", "short-command-city", &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		return recorder.Result(), nil
	})})
	previousIdentity, previousClient, previousGrants := apiRouteControllerIdentityHook, apiRouteSupervisorClientHook, apiRouteSupervisorGrantsHook
	t.Cleanup(func() {
		apiRouteControllerIdentityHook, apiRouteSupervisorClientHook, apiRouteSupervisorGrantsHook = previousIdentity, previousClient, previousGrants
	})
	apiRouteControllerIdentityHook = func(string) controllerIdentityReply {
		return controllerIdentityReply{PID: 4242, HostingMode: controllerHostingSupervisor}
	}
	apiRouteSupervisorClientHook = func(city string) *api.Client {
		if !samePath(city, f.city) {
			t.Errorf("API resolved city %q, want %q", city, f.city)
		}
		return client
	}
	apiRouteSupervisorGrantsHook = func() bool { return false }
	control := measureShortCommand(t, f, shortCommandArgs("session", f), true)
	result := measureShortCommand(t, f, shortCommandArgs("session", f), false)
	if result.code != 0 || control.code != 0 || requests < 2 || !strings.Contains(result.out, "gc-abc") {
		t.Fatalf("session API path not exercised: requests=%d result=%+v", requests, result)
	}
	if control.out != result.out || control.errout != result.errout {
		t.Errorf("session API answer changed: control=%+v optimized=%+v", control, result)
	}
	if result.loads > 2 {
		t.Errorf("session API invocation performed %d compositions, want at most 2", result.loads)
	}
}

func TestShortCommandsObserveEditsAndRepairsBetweenInvocations(t *testing.T) {
	f := newShortCommandFixture(t)
	for _, provider := range []string{"fake", "fail", "fake"} {
		shortCommandWrite(t, filepath.Join(f.city, "fragment.toml"), fmt.Sprintf("[mail]\nprovider = %q\n", provider))
		result := measureShortCommand(t, f, []string{"mail", "inbox", shortCommandRecipient, "--json"}, false)
		if (result.code == 0) != (provider == "fake") {
			t.Errorf("next invocation ignored mail provider edit to %s: %+v", provider, result)
		}
	}
	// A malformed storage fragment is an unknown route, so the existing
	// routing refusal must survive memoization rather than look like no rows.
	shortCommandWrite(t, filepath.Join(f.city, "fragment.toml"), "[storage")
	if !cityMayRelocateClasses(f.city) {
		t.Fatal("broken fixture did not exercise the existing storage-route refusal")
	}
	// Use mail read's existing load-error path, in human mode so run()'s
	// JSON-error envelope is not part of the config-reuse comparison. Both
	// arms fail before consuming the sacrificial message.
	brokenArgs := []string{"mail", "read", f.message.ID}
	brokenControl := measureShortCommand(t, f, brokenArgs, true)
	broken := measureShortCommand(t, f, brokenArgs, false)
	if broken.code == 0 || brokenControl.code == 0 {
		t.Errorf("broken include became a successful empty answer: %+v", broken)
	}
	if broken.code != brokenControl.code || broken.out != brokenControl.out || broken.errout != brokenControl.errout {
		t.Errorf("broken-include diagnostic changed: control=%+v optimized=%+v", brokenControl, broken)
	}
	shortCommandWrite(t, filepath.Join(f.city, "fragment.toml"), "[mail]\nprovider = \"fake\"\n")
	repaired := measureShortCommand(t, f, []string{"mail", "inbox", shortCommandRecipient, "--json"}, false)
	if repaired.code != 0 || !json.Valid([]byte(repaired.out)) {
		t.Errorf("repaired include was not observed: %+v", repaired)
	}
}

func TestShortCommandsPreserveAlternateProviders(t *testing.T) {
	for _, provider := range []string{"bd", "fake", "exec"} {
		t.Run(provider, func(t *testing.T) {
			var results []shortCommandResult
			for _, control := range []bool{true, false} {
				t.Run(fmt.Sprintf("control=%v", control), func(t *testing.T) {
					f := newShortCommandFixture(t)
					switch provider {
					case "bd":
						shortCommandEnv(t, map[string]string{"GC_BEADS": "bd"})
						fixture := &fixtureBd{rows: []fixtureBdRow{{
							ID: "sc-1", Title: "fixture-only subject", IssueType: "message", Status: "open",
							Assignee: shortCommandRecipient, Ephemeral: true, Metadata: map[string]string{"mail.read": "false"},
						}}}
						previous := openStoreFactoryForCity
						t.Cleanup(func() { openStoreFactoryForCity = previous })
						openStoreFactoryForCity = func(_ context.Context, opts beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
							if opts.Provider != "bd" || !samePath(opts.CityPath, f.city) {
								t.Errorf("wrong provider/city selected: provider=%s city=%s", opts.Provider, opts.CityPath)
							}
							return beads.StoreOpenResult{Store: beads.NewBdStoreWithPrefix(opts.ScopeRoot, fixture.run, "sc")}, nil
						}
					case "fake":
						shortCommandWrite(t, filepath.Join(f.city, "fragment.toml"), "[mail]\nprovider = \"fake\"\n")
					case "exec":
						// The real exec adapter reads a fixed protocol response; no
						// executable or mail recipient outside this fixture is used.
						dir := t.TempDir()
						response, err := json.Marshal([]mail.Message{f.message})
						if err != nil {
							t.Fatal(err)
						}
						shortCommandWrite(t, filepath.Join(dir, "response.json"), string(response))
						counts, err := json.Marshal(mailCountJSONResult{Total: 1, Unread: 1})
						if err != nil {
							t.Fatal(err)
						}
						shortCommandWrite(t, filepath.Join(dir, "count.json"), string(counts))
						script := filepath.Join(dir, "mail-provider")
						body := "#!/bin/sh\ncase \"$1\" in\nensure-running) exit 0;;\ncount) cat \"${0%/*}/count.json\";;\ninbox|list) cat \"${0%/*}/response.json\";;\n*) exit 2;;\nesac\n"
						if goruntime.GOOS == "windows" {
							script += ".cmd"
							body = "@echo off\r\nif \"%~1\"==\"ensure-running\" exit /b 0\r\nif \"%~1\"==\"count\" goto count\r\nif \"%~1\"==\"inbox\" goto inbox\r\nif \"%~1\"==\"list\" goto inbox\r\nexit /b 2\r\n:count\r\ntype \"%~dp0count.json\"\r\nexit /b 0\r\n:inbox\r\ntype \"%~dp0response.json\"\r\nexit /b 0\r\n"
						}
						shortCommandWrite(t, script, body)
						if err := os.Chmod(script, 0o755); err != nil {
							t.Fatal(err)
						}
						shortCommandWrite(t, filepath.Join(f.city, "fragment.toml"), fmt.Sprintf("[mail]\nprovider = %q\n", "exec:"+script))
					}
					result := measureShortCommand(t, f, shortCommandArgs("count", f), control)
					results = append(results, result)
					if result.code != 0 {
						t.Fatalf("provider failed: %+v", result)
					}
					if !control && result.loads > 2 {
						t.Errorf("%s mail count composed %d times, want at most 2", provider, result.loads)
					}
				})
			}
			if len(results) == 2 && (results[0].code != results[1].code || results[0].out != results[1].out || results[0].errout != results[1].errout) {
				t.Errorf("provider answer changed: control=%+v optimized=%+v", results[0], results[1])
			}
		})
	}
}

func TestShortCommandsDoNotShareSnapshotsBetweenCities(t *testing.T) {
	first := newShortCommandFixture(t)
	second := newShortCommandFixture(t)
	shortCommandWrite(t, filepath.Join(second.city, "fragment.toml"), "[mail]\nprovider = \"fake\"\n")
	for _, f := range []shortCommandFixture{first, second, first} {
		shortCommandEnv(t, map[string]string{"GC_CITY": f.city})
		result := measureShortCommand(t, f, shortCommandArgs("count", f), false)
		if result.code != 0 {
			t.Fatalf("city read failed: %+v", result)
		}
		var answer mailCountJSONResult
		if err := json.Unmarshal([]byte(result.out), &answer); err != nil {
			t.Fatal(err)
		}
		want := 1
		if f.city == second.city {
			want = 0
		}
		if answer.Total != want || answer.Unread != want {
			t.Errorf("city snapshot leaked: total=%d unread=%d want=%d result=%+v", answer.Total, answer.Unread, want, result)
		}
	}
}

func TestShortCommandMemoDoesNotExtendToPollers(t *testing.T) {
	f := newShortCommandFixture(t)
	previous := openStoreFactoryForCity
	t.Cleanup(func() { openStoreFactoryForCity = previous })
	opened := false
	openStoreFactoryForCity = func(context.Context, beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		opened = true
		if currentInvocationConfigMemo() != nil {
			t.Error("long-lived nudge poll opened a one-shot config memo")
		}
		// Fail resolving the target, before the poller can acquire a lease or
		// enter its loop. There is no background process to stop.
		return beads.StoreOpenResult{}, fmt.Errorf("fixture target unavailable")
	}
	result := measureShortCommand(t, f, []string{"nudge", "poll", "fixture-session-does-not-exist"}, false)
	if result.code == 0 || !opened {
		t.Errorf("poller did not exercise the target-resolution failure: opened=%v result=%+v", opened, result)
	}
}
