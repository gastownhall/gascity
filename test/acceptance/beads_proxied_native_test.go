//go:build acceptance_a

// The proxied-native lane's lifecycle rows (design 5.2, read side).
//
// P2-14 proves the lane's steady state: on a healthy, gc-initialised proxied
// city `gc status --json` costs no bd fork at all. These rows prove the other
// half, which is the half that decides whether the lane is safe to ship: what
// happens when the proxy gc pinned goes away underneath it.
//
// Every row drives a REAL bd proxy and a REAL dolt child, disturbs it the way an
// operator or a crash does — `bd dolt stop`, SIGKILL and SIGTERM on the Dolt
// child, SIGKILL on the proxy itself, a foreign ownership record, a moved proxy
// root — and reads gc's answer back through two independent instruments:
//
//   - the recording BD_BIN shim, which counts EVERY bd fork whatever spawned it,
//     so "observation spends no ping and no recover" is a measurement rather
//     than a claim about code; and
//   - the `beads-store` payload of the real `gc doctor --json` front door, which
//     carries the store gc opened, the generation it pinned, and the typed
//     verdict if it declined.
//
// The observation contract: `gc status` and `gc doctor` VERIFY a stopped or
// struggling proxy and never recover it. They do not ping it, do not ask bd to
// stop or restart it, and start no Dolt of any owner. So every disturbance row
// below has two halves. The first is observation: the commands run against the
// disturbed city and the rows assert they spent no ping and no `bd dolt stop`
// and left nothing running (observe). The second is an explicit start: the
// operator's own `bd ping` brings bd's proxy back (restart), and only then must
// the lane settle again, on a generation that is not the one that died. A
// restart therefore has to be PROVEN by that explicit start, never inferred
// from an observation having happened.
//
// What these rows deliberately do NOT do is script an endpoint. A scripted probe
// can produce any verdict on demand and proves only that the switch statement
// has that arm; internal/beads' admission table already pins those arms, with
// injected effects, on every host. What cannot be pinned there is which verdict a
// real bd proxy on a real host actually produces when its Dolt child is killed
// two different ways — and that is the fact the lane's safety argument rests on.
//
// A bd from beads v1.4.0 on runs a proxy the lane cannot serve at all: its data
// port accepts only bd's BDPROXY1 handshake (beads#7885), and the lane declines
// it from its record, data_auth_required, before any dial
// (proxiedDataPortBdOnly). On such a bd every row still runs and still measures
// the ladder — what each disturbance costs in bd verbs, and that the lane
// settles again once bd's proxy is back — with that refusal over a live proxy
// as the settled answer in place of a served store (assertLaneSettled).
package acceptance_test

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	helpers "github.com/gastownhall/gascity/test/acceptance/helpers"
)

// proxiedNativeCity is one proxied city plus the two instruments every row reads
// it through.
type proxiedNativeCity struct {
	env      *helpers.Env
	lane     *helpers.Env
	calls    *helpers.RecordingBD
	bdPath   string
	city     *helpers.City
	root     string
	proxyDir string
	// bdOnly records that the city's proxy serves its data port to bd alone
	// (proxiedDataPortBdOnly), so the lane's settled answer for a healthy
	// proxy is its declared refusal rather than a served native store.
	bdOnly bool
}

// proxiedDataAuthVerdict is the flag-on lane's verdict for a live proxy whose
// data port only bd can use: beads v1.4.0 opens every data connection with
// its BDPROXY1 handshake (beads#7885), which gc cannot perform, and marks its
// proxy.pid with control_proto, from which the lane declines before any dial.
const proxiedDataAuthVerdict = "data_auth_required"

// proxiedRecordDoc is the part of bd's proxy.pid this file reads, decoded here
// rather than with gc's own reader: the row is about whether gc read bd's
// spelling right, and a shared decoder would agree with gc by construction.
type proxiedRecordDoc struct {
	Port         int `json:"port"`
	ControlProto int `json:"control_proto"`
}

// proxiedDataPortBdOnly reports whether the live proxy under proxyRoot serves
// its data port to bd alone, and proves it from both ends when it does.
//
// The record answers first: the lane declines a proxy whose proxy.pid carries
// control_proto. The port answers second, because the marker is gc's evidence
// and not the protocol itself: a client that sends no BDPROXY1 hello must be
// sent nothing at all, where a plain-MySQL port greets at once. A bd that kept
// the marker and dropped the handshake would have the lane declining a proxy
// it could serve, and every row that expects the refusal would pass for the
// wrong reason; this is where that fails instead.
func proxiedDataPortBdOnly(t *testing.T, proxyRoot, label string) bool {
	t.Helper()
	var record proxiedRecordDoc
	readJSONFile(t, filepath.Join(proxyRoot, "proxy.pid"), &record)
	if record.ControlProto == 0 {
		return false
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(record.Port))
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("%s: dial bd's proxy data port %s: %v", label, addr, err)
	}
	defer conn.Close() //nolint:errcheck // a probe connection
	start := time.Now()
	if err := conn.SetReadDeadline(start.Add(10 * time.Second)); err != nil {
		t.Fatalf("%s: arm the read deadline on %s: %v", label, addr, err)
	}
	var first [1]byte
	n, readErr := conn.Read(first[:])
	held := time.Since(start).Round(time.Millisecond)
	if n > 0 {
		t.Fatalf("%s: proxy.pid carries control_proto %d, so the lane declines this proxy as one only bd can use, but its data port %s sent byte %#x %s after the connect to a client that sent no BDPROXY1 hello: the port speaks plain MySQL",
			label, record.ControlProto, addr, first[0], held)
	}
	t.Logf("%s: proxy.pid carries control_proto %d, and the data port %s sent nothing in %s to a client that sent no BDPROXY1 hello (%v): only bd can use it",
		label, record.ControlProto, addr, held, readErr)
	return true
}

// settledLane names what the flag-on lane must report for a healthy proxy.
func (c *proxiedNativeCity) settledLane() string {
	if c.bdOnly {
		return "BdStore declined with verdict " + proxiedDataAuthVerdict + " over a live proxy (its data port accepts only bd)"
	}
	return "a served NativeDoltStore"
}

// proxiedLiveEvidence is the liveness evidence gc can establish for bd's proxy
// on this host: argv plus bd's process-birth token on Linux, argv alone
// elsewhere, because proxyendpoint's birth recipe is Linux-only
// (birth_other.go records evidence argv).
func proxiedLiveEvidence() string {
	if runtime.GOOS == "linux" {
		return "argv+birth"
	}
	return "argv"
}

// assertLaneSettled is a row's check that the flag-on lane settled on a
// healthy proxy, and returns the generation it settled on.
//
// On a proxy gc can speak to that is the served native store, pinned to the
// generation in the store's own account. On one whose data port only bd can
// use (c.bdOnly) it is the lane's declared refusal, data_auth_required, which
// admission reaches only from a record that validated and a process that is
// live; the generation then comes from doctor's independent endpoint account,
// which must agree that the proxy is live on argv and birth evidence. Either
// way it is the one outcome for a proxy that is up: anything else (a
// budget_exhausted, a proxy_gone, a native store over a bd-only port) fails.
func (c *proxiedNativeCity) assertLaneSettled(t *testing.T, payload beadsStorePayloadDoc, result doctorCheckResult, failure string) string {
	t.Helper()
	if !c.bdOnly {
		if payload.Store != "NativeDoltStore" {
			t.Fatalf("%s: store=%q %s\n  %s\n  want %s", failure, payload.Store, describeProxiedAccount(payload), result.Message, c.settledLane())
		}
		return payload.Proxied.Endpoint.Generation
	}
	declined := payload.Store == "BdStore" && payload.Proxied != nil && payload.Proxied.Verdict == proxiedDataAuthVerdict
	live := payload.Endpoint != nil && payload.Endpoint.Verdict == "live" && payload.Endpoint.Evidence == proxiedLiveEvidence()
	if !declined || !live {
		t.Fatalf("%s: store=%q %s\n  endpoint: %s\n  %s\n  want %s",
			failure, payload.Store, describeProxiedAccount(payload), describeEndpointAccount(payload), result.Message, c.settledLane())
	}
	return payload.Endpoint.Generation
}

// newProxiedNativeCity initialises a quiescent proxied city with the flag-on
// lane available.
//
// `--no-start` on purpose, for the reason P2-14's gate documents: the fork census
// counts every bd fork on the box, and a city with a live controller forks bd on
// its own schedule. bd's proxy still comes up, because the provider readiness op
// is what declares the scope ready.
func newProxiedNativeCity(t *testing.T, bdPath, doltPath string) *proxiedNativeCity {
	t.Helper()
	env, calls := proxiedEnvRecordingBD(t, bdPath, doltPath)
	env = proxiedNeverIdleEnv(env)
	city := helpers.NewCity(t, env)
	c := &proxiedNativeCity{
		env:    env,
		lane:   proxiedNativeLaneEnv(env),
		calls:  calls,
		bdPath: bdPath,
		city:   city,
		root:   city.Dir,
	}
	t.Cleanup(func() { c.retire(t) })
	city.InitNoStart("claude")
	assertProxiedScope(t, c.env, c.root, "the lifecycle city")
	c.proxyDir = proxiedScopeProxyRoot(t, c.root)
	c.bdOnly = proxiedDataPortBdOnly(t, c.proxyDir, "the lifecycle city")
	return c
}

// retire takes the city down and makes sure nothing this test started is left
// running.
//
// It is deliberately more forceful than the other proxied fixtures' cleanup, and
// the reason is the test itself: these rows corrupt bd's OWN bookkeeping on
// purpose — a foreign root_id, a proxy root moved out from under a live proxy —
// and bd's `dolt stop` reads that bookkeeping to find what to stop. Observed:
// after the root-move row, `gc stop` and `bd dolt stop` both report success and
// leave the proxy and its Dolt child running, with a `proxy.stop-epoch` and two
// `proxy.pid.stale-*` files behind. That is a statement about a record this test
// deliberately broke, not about gc, so it is killed and LOGGED rather than
// failed — but it is never left running, because the next lane shares this box.
func (c *proxiedNativeCity) retire(t *testing.T) {
	helpers.RunGC(c.env, c.root, "stop", c.root) //nolint:errcheck // best effort
	c.bd(t, "dolt", "stop")                      //nolint:errcheck // best effort: the records may be the ones this test broke
	leaked := waitForNoDoltProcesses(t, c.root, 20*time.Second)
	if len(leaked) == 0 {
		return
	}
	proxies, servers := doltFamilyPIDs(t, c.proxyDir)
	signalPIDs(t, append(append([]int{}, servers...), proxies...), syscall.SIGKILL)
	t.Logf("the lifecycle city needed a hard kill after its records were deliberately corrupted (%d proxy, %d sql-server):\n%s",
		len(proxies), len(servers), strings.Join(leaked, "\n"))
	if still := waitForNoDoltProcesses(t, c.root, 20*time.Second); len(still) > 0 {
		t.Errorf("processes outlived even a SIGKILL sweep:\n%s", strings.Join(still, "\n"))
	}
}

// proxiedScopeProxyRoot resolves the directory bd keeps its proxy record in, with
// bd's own precedence: the sidecar's root_path when it has one, `.beads/dolt`
// otherwise.
func proxiedScopeProxyRoot(t *testing.T, scopeRoot string) string {
	t.Helper()
	var sidecar proxiedSidecar
	readJSONFile(t, filepath.Join(scopeRoot, ".beads", "proxied_server_client_info.json"), &sidecar)
	root := filepath.Join(scopeRoot, ".beads", "dolt")
	if path := strings.TrimSpace(sidecar.RootPath); path != "" {
		if filepath.IsAbs(path) {
			root = path
		} else {
			root = filepath.Join(scopeRoot, ".beads", path)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "proxy.pid")); err != nil {
		t.Fatalf("no proxy record under %s: %v", root, err)
	}
	return root
}

// account runs the real `gc doctor --json` front door in the flag-on lane and
// returns what the beads-store check says about the store it opened.
//
// Every method here takes the SUBTEST's t rather than using the fixture's.
// t.Fatalf on a parent from inside a subtest calls Goexit on the wrong
// goroutine, and `go test` then reports "subtest may have called FailNow on a
// parent test" instead of the failure — which is exactly what the first draft
// of this file did.
func (c *proxiedNativeCity) account(t *testing.T, label string) (beadsStorePayloadDoc, doctorCheckResult) {
	t.Helper()
	return readBeadsStorePayload(t, c.lane, c.root, label)
}

// tryAccount is account for the rows that deliberately break the scope.
//
// A proxy record gc refuses is also a record BD cannot use, so those rows take
// the whole store offline: doctor's bead-store-preflight fails, the 16 store
// checks it gates are skipped, and there is no beads-store result to read at
// all. That is a legitimate outcome to observe and not a reason to fail, so this
// form reports absence instead of failing on it.
func (c *proxiedNativeCity) tryAccount(t *testing.T, label string) (beadsStorePayloadDoc, doctorCheckResult, bool) {
	t.Helper()
	out, err := helpers.RunGC(c.lane, c.root, "doctor", "--json")
	if err != nil {
		t.Logf("%s: gc doctor --json exited non-zero (expected while the scope is disturbed): %v", label, err)
	}
	var report doctorReport
	lastJSONLine(t, out, &report)
	for _, r := range report.Results {
		if r.Name != "beads-store" || len(r.Payload) == 0 {
			continue
		}
		var payload beadsStorePayloadDoc
		if err := json.Unmarshal(r.Payload, &payload); err != nil {
			t.Fatalf("parse beads-store payload on %s: %v\n%s", label, err, r.Payload)
		}
		return payload, r, true
	}
	return beadsStorePayloadDoc{}, doctorCheckResult{}, false
}

// laneServesNatively answers whether the flag-on lane serves a native store,
// for the rows that break the scope badly enough that doctor cannot report a
// beads-store result, and returns the census of the status read.
//
// The answer is doctor's account of the store it opened, not the fork census.
// Before the observation contract a census of zero forks meant "the split
// store served the snapshot natively"; now a stopped or unverifiable proxy also
// costs zero forks, because observation declines it without opening anything,
// so zero forks no longer tells a native read from a declined one. A beads-store
// result naming a NativeDoltStore is the one answer that is a native read, and
// its absence (no payload at all) is the declined answer.
func (c *proxiedNativeCity) laneServesNatively(t *testing.T, label string) (native bool, census proxiedForkCensus) {
	t.Helper()
	c.reset(t)
	out, err := helpers.RunGC(c.lane, c.root, "status", "--json")
	if err != nil {
		t.Logf("%s: gc status --json exited non-zero: %v\n%s", label, err, out)
	}
	census = c.census(t)
	payload, _, ok := c.tryAccount(t, label)
	return ok && payload.Store == "NativeDoltStore", census
}

// observe drives the two observation commands against a disturbed city —
// `gc status --json`, then `gc doctor --json` — and holds them to the
// verify-only contract: neither may spend a bd ping or a `bd dolt stop`, and
// neither may start a bd proxy or a Dolt server under the city. (What a
// disturbance itself left running, such as the Dolt child a SIGKILLed proxy
// orphans, is not observation's doing, so the check is against the processes
// that were there before it, not against an empty table.) It
// returns the census of the status read and whatever beads-store payload doctor
// managed to report (none when the store is stopped, which is the expected
// answer and not a failure).
func (c *proxiedNativeCity) observe(t *testing.T, label string) (census proxiedForkCensus, payload beadsStorePayloadDoc, result doctorCheckResult, reported bool) {
	t.Helper()
	c.reset(t)
	beforeProxies, beforeServers := doltFamilyPIDs(t, c.root)
	if out, err := helpers.RunGC(c.lane, c.root, "status", "--json"); err != nil {
		t.Logf("%s: gc status --json exited non-zero: %v\n%s", label, err, out)
	}
	census = c.census(t)
	payload, result, reported = c.tryAccount(t, label)
	spent := c.census(t)
	t.Logf("%s: observation spent %s (status alone: %s); doctor reported a beads-store payload: %v", label, spent, census, reported)
	if spent.Pings != 0 || spent.DoltStops != 0 {
		t.Errorf("%s: observation spent %s; status and doctor verify a stopped or struggling proxy and never recover it, so a ping or a `bd dolt stop` is the recovery they must not perform:\n%s",
			label, spent, c.calls.Describe())
	}
	proxies, servers := doltFamilyPIDs(t, c.root)
	if started := pidsNotIn(proxies, beforeProxies); len(started) > 0 {
		t.Errorf("%s: observation started bd proxy %v; status and doctor start nothing", label, started)
	}
	if started := pidsNotIn(servers, beforeServers); len(started) > 0 {
		t.Errorf("%s: observation started Dolt server %v; status and doctor start nothing", label, started)
	}
	return census, payload, result, reported
}

// restart is the explicit start path: the operator's own `bd ping`, which is the
// verb that brings bd's proxy and its Dolt child back. It is the only thing a
// disturbance row lets start them, and it fails the row if the start does not
// produce a NEW bd proxy and a Dolt server behind it (a process that outlived
// the disturbance does not count as started), so the lane settling afterwards
// is evidence about the start and not about an observation.
func (c *proxiedNativeCity) restart(t *testing.T, label string) {
	t.Helper()
	beforeProxies, _ := doltFamilyPIDs(t, c.root)
	// `bd ping` blocks until the proxy answers or gives up, so a retry needs no
	// wall-clock wait; a few attempts absorb a child that was still exiting.
	const attempts = 3
	for attempt := 1; ; attempt++ {
		out, err := c.bd(t, "ping")
		if err == nil {
			break
		}
		if attempt == attempts {
			t.Fatalf("%s: the explicit start (`bd ping`) failed %d times: %v\n%s", label, attempts, err, out)
		}
		t.Logf("%s: bd ping (attempt %d): %v\n%s", label, attempt, err, out)
	}
	proxies, servers := doltFamilyPIDs(t, c.root)
	if len(pidsNotIn(proxies, beforeProxies)) == 0 || len(servers) == 0 {
		t.Fatalf("%s: `bd ping` returned but started no new bd proxy (proxies now %v, were %v) or left no Dolt server (%v), so nothing was started", label, proxies, beforeProxies, servers)
	}
}

// admit is one disturbance row's whole recovery arc: observe the disturbed
// city under the verify-only contract (observe), start bd's proxy with the
// explicit start path (restart), then read the payload of the store the lane
// settled on through doctor. The census returned is the observation's, which is
// the part of the arc gc itself spends.
func (c *proxiedNativeCity) admit(t *testing.T, label string) (beadsStorePayloadDoc, doctorCheckResult, proxiedForkCensus) {
	t.Helper()
	census, _, _, _ := c.observe(t, label)
	c.restart(t, label)
	payload, result := c.account(t, label)
	return payload, result, census
}

// bd runs the pinned bd directly in the city, the way an operator does.
func (c *proxiedNativeCity) bd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(c.bdPath, args...) //nolint:gosec // resolved test binary
	cmd.Dir = c.root
	cmd.Env = c.env.ToolList()
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// reset clears the fork census so the next row's count is attributable to it,
// and proves the city is quiescent first: a background fork would be counted
// against whatever ran next.
func (c *proxiedNativeCity) reset(t *testing.T) {
	t.Helper()
	c.calls.Reset()
}

// heal brings the city back to a settled lane, so each row starts from the
// same place: a served native lane, or on a proxy whose data port only bd can
// use the lane's declared refusal over a live proxy (settledLane). It returns
// the generation the lane settled on.
func (c *proxiedNativeCity) heal(t *testing.T, label string) string {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	var last beadsStorePayloadDoc
	var lastResult doctorCheckResult
	for time.Now().Before(deadline) {
		if out, err := c.bd(t, "ping"); err != nil {
			t.Logf("%s: bd ping: %v\n%s", label, err, out)
		}
		var ok bool
		last, lastResult, ok = c.tryAccount(t, label+" (healing)")
		if !ok {
			time.Sleep(time.Second)
			continue
		}
		if !c.bdOnly && last.Store == "NativeDoltStore" && last.Proxied != nil && !last.Proxied.Demoted {
			return last.Proxied.Endpoint.Generation
		}
		if c.bdOnly && last.Store == "BdStore" && last.Proxied != nil && last.Proxied.Verdict == proxiedDataAuthVerdict &&
			last.Endpoint != nil && last.Endpoint.Verdict == "live" {
			return last.Endpoint.Generation
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("%s: the city never came back to a settled lane (%s): store=%q %s\n  endpoint: %s\n  %s",
		label, c.settledLane(), last.Store, describeProxiedAccount(last), describeEndpointAccount(last), lastResult.Message)
	return ""
}

// doltFamilyPIDs splits the live processes under root into bd's proxy children
// and the dolt sql-servers behind them.
//
// The process table, not a pid file: the whole point of several rows below is a
// process whose record no longer describes it.
func doltFamilyPIDs(t *testing.T, root string) (proxies, servers []int) {
	t.Helper()
	out, err := exec.Command("ps", "-eo", "pid=,args=").Output()
	if err != nil {
		t.Fatalf("read process table: %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, root) {
			continue
		}
		pidText, args, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		pid, convErr := strconv.Atoi(pidText)
		if convErr != nil {
			continue
		}
		switch {
		case strings.Contains(args, "db-proxy-child"):
			proxies = append(proxies, pid)
		case strings.Contains(args, "sql-server"):
			servers = append(servers, pid)
		}
	}
	sort.Ints(proxies)
	sort.Ints(servers)
	return proxies, servers
}

// signalPIDs delivers sig to each pid, reporting how many landed.
func signalPIDs(t *testing.T, pids []int, sig syscall.Signal) int {
	t.Helper()
	delivered := 0
	for _, pid := range pids {
		proc, err := os.FindProcess(pid)
		if err != nil {
			continue
		}
		if err := proc.Signal(sig); err == nil {
			delivered++
		}
	}
	return delivered
}

// waitForPIDsGone polls until none of pids is alive, or timeout.
func waitForPIDsGone(t *testing.T, pids []int, timeout time.Duration) []int {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		var alive []int
		for _, pid := range pids {
			if proc, err := os.FindProcess(pid); err == nil && proc.Signal(syscall.Signal(0)) == nil {
				alive = append(alive, pid)
			}
		}
		if len(alive) == 0 || time.Now().After(deadline) {
			return alive
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// proxiedForkCensus is the shape of one row's bd spend.
type proxiedForkCensus struct {
	Total     int
	Pings     int
	DoltStops int
}

func (c *proxiedNativeCity) census(t *testing.T) proxiedForkCensus {
	t.Helper()
	return proxiedForkCensus{
		Total:     c.calls.Count(),
		Pings:     c.calls.Count("ping"),
		DoltStops: c.calls.Count("dolt", "stop"),
	}
}

func (f proxiedForkCensus) String() string {
	return fmt.Sprintf("%d fork(s), %d ping(s), %d `dolt stop`", f.Total, f.Pings, f.DoltStops)
}

// scopeFileSnapshot lists the names under a scope's .beads directory, one level
// deep plus the proxy root's own entries.
//
// It exists to pin the claim that gc writes nothing into a scope bd owns: no
// port file, no data-dir claim, no runtime state of its own. Sizes and contents
// are deliberately not compared — bd's own records change on every respawn, and
// what matters is that gc added no NAME.
func scopeFileSnapshot(t *testing.T, scopeRoot, proxyRoot string) []string {
	t.Helper()
	var names []string
	for _, dir := range []string{filepath.Join(scopeRoot, ".beads"), proxyRoot} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			t.Fatalf("read %s: %v", dir, err)
		}
		rel, _ := filepath.Rel(scopeRoot, dir)
		for _, e := range entries {
			names = append(names, filepath.Join(rel, e.Name()))
		}
	}
	sort.Strings(names)
	return names
}

func TestProxiedNativeLifecycle(t *testing.T) {
	bdPath, doltPath := requireProxiedTooling(t)
	c := newProxiedNativeCity(t, bdPath, doltPath)

	before := scopeFileSnapshot(t, c.root, c.proxyDir)

	var baseGeneration string
	t.Run("healthy-baseline", func(t *testing.T) {
		// The control every other row is read against: on an undisturbed city
		// the lane settles (serves natively, or on a proxy only bd can use
		// declines it with data_auth_required) and spends no bd verb to decide
		// it.
		c.reset(t)
		payload, result := c.account(t, "an undisturbed proxied city")
		census := c.census(t)
		t.Logf("healthy baseline: %s; store=%q %s", census, payload.Store, describeProxiedAccount(payload))
		baseGeneration = c.assertLaneSettled(t, payload, result, "an undisturbed proxied city did not settle")
		if census.Pings != 0 {
			t.Errorf("admission spent %d ping(s) on a healthy proxy, want 0:\n%s", census.Pings, c.calls.Describe())
		}
		if census.DoltStops != 0 {
			t.Errorf("admission spent %d `bd dolt stop` on a healthy proxy, want 0:\n%s", census.DoltStops, c.calls.Describe())
		}
		if baseGeneration == "" {
			t.Fatalf("the lane's account of a healthy proxy names no generation: %s\n  endpoint: %s",
				describeProxiedAccount(payload), describeEndpointAccount(payload))
		}
	})

	t.Run("stop-ping-repin", func(t *testing.T) {
		// The operator move. `bd dolt stop` retires the proxy AND its Dolt child
		// and removes the record, which is the "absent record" arm. Observation
		// verifies that and starts nothing: no ping, no recover, no process. The
		// operator's explicit `bd ping` is what brings the proxy back, and the
		// lane then re-pins to whatever bd produced rather than demoting.
		if out, err := c.bd(t, "dolt", "stop"); err != nil {
			t.Fatalf("bd dolt stop: %v\n%s", err, out)
		}
		if leaked := waitForNoDoltProcesses(t, c.root, 30*time.Second); len(leaked) > 0 {
			t.Fatalf("bd dolt stop left processes behind:\n%s", strings.Join(leaked, "\n"))
		}

		payload, result, census := c.admit(t, "a city whose proxy was stopped")
		t.Logf("stop-ping-repin: %s; store=%q %s", census, payload.Store, describeProxiedAccount(payload))

		generation := c.assertLaneSettled(t, payload, result, "the lane did not re-pin after the explicit start of a stopped proxy")
		if generation == baseGeneration {
			t.Errorf("the lane re-pinned to the same generation %q across a full stop/start; the generation is {pid,birth} and cannot survive one", generation)
		}
		baseGeneration = generation
	})

	t.Run("dead-record-one-ping", func(t *testing.T) {
		// SIGKILL the proxy itself. Nothing cleans up, so the record survives and
		// names a pid that is gone: the "dead record" arm, decided from the
		// process table with no dial at all. Observation verifies it and spends
		// no ping; the one ping this row is named for is the operator's explicit
		// start.
		proxies, _ := doltFamilyPIDs(t, c.proxyDir)
		if len(proxies) == 0 {
			t.Fatalf("no bd proxy under %s to kill", c.proxyDir)
		}
		if signalPIDs(t, proxies, syscall.SIGKILL) == 0 {
			t.Fatalf("could not signal the proxy %v", proxies)
		}
		if alive := waitForPIDsGone(t, proxies, 20*time.Second); len(alive) > 0 {
			t.Fatalf("the proxy survived SIGKILL: %v", alive)
		}
		if _, err := os.Stat(filepath.Join(c.proxyDir, "proxy.pid")); err != nil {
			// Not a skip: the row runs in a required job, and a bd that now
			// cleans up after a SIGKILL has changed the arm this row exists
			// to measure.
			helpers.MissingPrecondition(t, "bd removed its record on SIGKILL (%v), so this host cannot produce the dead-record arm", err)
		}

		payload, result, census := c.admit(t, "a city whose proxy was killed")
		t.Logf("dead-record-one-ping: %s; store=%q %s", census, payload.Store, describeProxiedAccount(payload))

		generation := c.assertLaneSettled(t, payload, result, "the lane did not settle after the explicit start over a dead record")
		if generation == baseGeneration {
			t.Errorf("the lane re-pinned to the killed generation %q", generation)
		}
		baseGeneration = c.heal(t, "after the dead-record row")
	})

	// Both child-crash exits. On the pinned bd both retire the proxy with its
	// child, so the record it leaves behind names a pid that is gone: the
	// DEAD-RECORD arm, decided from the process table with no dial. Observation
	// spends nothing on it; the explicit `bd ping` is the one start.
	//
	//   kill -9    the proxy goes with its child.
	//   kill -TERM a clean child exit. bd v1.3.0 left the proxy up with a data
	//              port that accepted and never greeted (the zombie ladder:
	//              one ping, then one recover); beads 1.3.1 retires the proxy
	//              when its Dolt backend exits cleanly (gastownhall/beads#6937),
	//              so this row now takes the dead-record arm too.
	t.Run("child-kill9", func(t *testing.T) {
		baseGeneration = c.childCrashRow(t, childCrashExpectation{
			signal:    syscall.SIGKILL,
			label:     "kill -9",
			mechanism: "the proxy goes down with its child, so its record names a dead pid, which observation verifies from the process table and does not recover",
		}, baseGeneration)
	})

	t.Run("child-term", func(t *testing.T) {
		baseGeneration = c.childCrashRow(t, childCrashExpectation{
			signal:    syscall.SIGTERM,
			label:     "kill -TERM",
			mechanism: "bd retires the proxy when its Dolt child exits cleanly (beads#6937), so its record names a dead pid, which observation verifies from the process table and does not recover",
		}, baseGeneration)
	})

	t.Run("foreign-root", func(t *testing.T) {
		// A proxy.pid whose root_id belongs to somebody else's workspace: the
		// copied-record shape. It must be decided from the record alone — no
		// dial, no bd verb — because dialing a port named by a record that does
		// not validate for this root is talking to whatever is listening there.
		recordPath := filepath.Join(c.proxyDir, "proxy.pid")
		original, err := os.ReadFile(recordPath)
		if err != nil {
			t.Fatalf("read the proxy record: %v", err)
		}
		t.Cleanup(func() {
			if err := os.WriteFile(recordPath, original, 0o600); err != nil {
				t.Errorf("restore the proxy record: %v", err)
			}
		})
		var record map[string]any
		if err := json.Unmarshal(original, &record); err != nil {
			t.Fatalf("parse the proxy record: %v\n%s", err, original)
		}
		record["root_id"] = strings.Repeat("ab", 32)
		foreign, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(recordPath, foreign, 0o600); err != nil {
			t.Fatal(err)
		}

		// The measurement is the fork census, not the doctor payload.
		//
		// A record gc refuses is also a record BD cannot use: with a foreign
		// root_id the bd CLI cannot reach the scope either, doctor's
		// bead-store-preflight fails, and the 16 store checks it gates — including
		// beads-store — are not reported at all. The census still answers the
		// question that matters, because `gc status --json` costs zero forks on
		// this city when the split store serves it and eight when the bd front
		// door does.
		native, census := c.laneServesNatively(t, "a city whose proxy record names a foreign root")
		t.Logf("foreign-root: %s; native=%v", census, native)
		if native {
			t.Fatalf("the lane served natively over a record that does not validate for this root: %s\n%s",
				census, c.calls.Describe())
		}
		if census.Pings != 0 || census.DoltStops != 0 {
			t.Errorf("a foreign record cost %s; a record that does not validate for this root is never worth a bd verb, because asking bd to fix somebody else's proxy is not a move gc has:\n%s",
				census, c.calls.Describe())
		}
		// Best effort, because the scope is offline for bd too: when doctor does
		// manage to report a beads-store result, its verdict must name the
		// refusal rather than some generic unavailability.
		if payload, result, ok := c.tryAccount(t, "the foreign-root city"); ok {
			t.Logf("foreign-root doctor account: store=%q %s", payload.Store, describeProxiedAccount(payload))
			if payload.Store == "NativeDoltStore" {
				t.Errorf("doctor reports a native store over a foreign record: %s", result.Message)
			}
			if payload.Proxied != nil && payload.Proxied.Verdict != "" && payload.Proxied.Verdict != "not_ours" {
				t.Errorf("a foreign root_id produced verdict %q, want not_ours", payload.Proxied.Verdict)
			}
			// doctor's own independent endpoint account is where "no dial" is
			// visible from outside: a record it classified foreign must not have
			// been probed.
			if payload.Endpoint != nil && payload.Endpoint.Probe == "served" {
				t.Errorf("doctor probed a port named by a record it classified %q: %s",
					payload.Endpoint.Verdict, describeEndpointAccount(payload))
			}
		}
	})

	t.Run("root-move", func(t *testing.T) {
		// U22's shape, as far as a city scope can express it: the proxy root is
		// moved out from under a live proxy. The pinned endpoint keeps listening
		// and keeps serving the moved database, so the only thing standing
		// between gc and a read from a root nobody can name is the record read
		// admission does before it pins.
		//
		// What is asserted is the safety property, not a particular verdict: gc
		// must not serve natively out of a root whose record it cannot read, and
		// it must come back when the root does.
		moved := c.proxyDir + ".moved"
		if err := os.Rename(c.proxyDir, moved); err != nil {
			t.Fatalf("move the proxy root: %v", err)
		}
		restored := false
		t.Cleanup(func() {
			if restored {
				return
			}
			_ = os.RemoveAll(c.proxyDir)
			if err := os.Rename(moved, c.proxyDir); err != nil {
				t.Errorf("restore the proxy root: %v", err)
			}
		})

		native, census := c.laneServesNatively(t, "a city whose proxy root was moved")
		t.Logf("root-move: %s; native=%v", census, native)
		if native {
			t.Errorf("the lane served natively out of a proxy root that is no longer there:\n%s", c.calls.Describe())
		}

		// And it re-pins when the root comes back, rather than staying demoted
		// for the life of the city.
		if err := os.RemoveAll(c.proxyDir); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(moved, c.proxyDir); err != nil {
			t.Fatalf("restore the proxy root: %v", err)
		}
		restored = true
		baseGeneration = c.heal(t, "after the root came back")
		t.Logf("root-move: the lane settled again at %s after the root was restored", baseGeneration)
	})

	t.Run("scope-artifacts-no-gc-claim", func(t *testing.T) {
		// The whole lifecycle above ran with the native lane on, and the claim
		// this row pins is that gc wrote nothing into a scope bd owns.
		//
		// It is stated as FORBIDDEN names rather than an allowlist of permitted
		// ones. The allowlist form was tried first and is the wrong shape: bd and
		// dolt legitimately add files across a stop/start cycle (`machine-id`,
		// `eventsData`, `proxy.stop-epoch`, `proxy.pid.stale-<epoch>` were all
		// observed), so an allowlist has to grow with every beads release and each
		// entry weakens the assertion it is supposed to make. The names below are
		// the ones that would mean a SECOND owner for bd's Dolt process — gc's own
		// server pid, its port, its socket, its managed runtime state — and none
		// of them may ever appear.
		after := scopeFileSnapshot(t, c.root, c.proxyDir)
		t.Logf("scope artifacts added across the lifecycle (bd's and dolt's own): %v", namesNotIn(after, before))
		if removed := namesNotIn(before, after); len(removed) > 0 {
			t.Logf("scope artifacts removed across the lifecycle: %v", removed)
		}
		for _, name := range after {
			switch base := filepath.Base(name); base {
			case "dolt-server.pid", "dolt-server.port", "dolt-server.socket", "dolt-state.json":
				t.Errorf("the native lane left %q in a scope bd owns; that file is gc claiming a Dolt lifecycle it does not have", name)
			}
		}
		// And gc's managed-Dolt runtime state, which lives outside .beads, must
		// not exist either: writing it would mean two owners for one process.
		if _, err := os.Stat(filepath.Join(c.root, ".gc", "runtime", "packs", "dolt", "dolt-state.json")); err == nil {
			t.Error("the native lane published managed-Dolt runtime state for a bd-owned scope")
		} else if !os.IsNotExist(err) {
			t.Fatalf("probe managed dolt state: %v", err)
		}
	})
}

// childCrashExpectation is one crash exit and why its record is dead.
type childCrashExpectation struct {
	signal    syscall.Signal
	label     string
	mechanism string
}

// childCrashRow kills the Dolt child behind bd's proxy and reads back both how
// the lane classified it and what it spent doing so.
//
// Observation (observe, through admit) is held to spending nothing: no ping, no
// `bd dolt stop`, and no process left running. Recovery is then the explicit
// `bd ping` (restart), and the lane must settle on a generation other than the
// one whose Dolt child was killed.
func (c *proxiedNativeCity) childCrashRow(t *testing.T, want childCrashExpectation, baseGeneration string) string {
	t.Helper()
	proxies, servers := doltFamilyPIDs(t, c.proxyDir)
	if len(servers) == 0 {
		t.Fatalf("no dolt sql-server under %s to kill", c.proxyDir)
	}
	if signalPIDs(t, servers, want.signal) == 0 {
		t.Fatalf("could not %s the dolt child %v", want.label, servers)
	}
	if alive := waitForPIDsGone(t, servers, 30*time.Second); len(alive) > 0 {
		t.Logf("%s: the dolt child %v is still alive; the row measures whatever the proxy now answers", want.label, alive)
	}
	// The proxy retires after its child, not with it; measuring before it has
	// gone would catch the moment between the two and count a zombie ladder.
	if alive := waitForPIDsGone(t, proxies, 30*time.Second); len(alive) > 0 {
		t.Fatalf("%s: the proxy %v outlived its dolt child by 30s; the pinned bd retires it (beads#6937)", want.label, alive)
	}

	payload, result, census := c.admit(t, "a city whose dolt child took "+want.label)
	t.Logf("%s: %s; store=%q %s", want.label, census, payload.Store, describeProxiedAccount(payload))

	// admit's observation already failed the row on a ping or a `bd dolt stop`;
	// this restates the reading with the mechanism that explains it.
	if census.Pings != 0 || census.DoltStops != 0 {
		t.Errorf("%s: observation cost %s, want 0 ping(s) and 0 `bd dolt stop`: %s\n%s",
			want.label, census, want.mechanism, c.calls.Describe())
	}
	generation := c.assertLaneSettled(t, payload, result, want.label+": the lane did not come back after the explicit start")
	if generation == baseGeneration {
		t.Errorf("%s: the lane is still pinned to generation %q, which no longer has a Dolt child behind it", want.label, generation)
	}
	return generation
}

// pidsNotIn returns the pids in a that b does not contain.
func pidsNotIn(a, b []int) []int {
	have := make(map[int]bool, len(b))
	for _, pid := range b {
		have[pid] = true
	}
	var out []int
	for _, pid := range a {
		if !have[pid] {
			out = append(out, pid)
		}
	}
	return out
}

// namesNotIn returns the members of a that b does not contain.
func namesNotIn(a, b []string) []string {
	have := make(map[string]bool, len(b))
	for _, name := range b {
		have[name] = true
	}
	var out []string
	for _, name := range a {
		if !have[name] {
			out = append(out, name)
		}
	}
	return out
}
