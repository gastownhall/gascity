package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	gcapi "github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/api/genclient"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/spf13/cobra"
)

type eventsAPIScope struct {
	apiURL             string
	cityName           string
	cityPath           string
	explicitAPI        bool
	localOnly          bool
	localSupervisorAPI bool
	// gen, when non-nil, is a pre-built AUTHENTICATED genclient for a remote
	// --context/--city-url city (bearer + TLS + 401 re-mint, backed by the
	// no-timeout stream client). client() returns it instead of the bare local
	// genclient so `gc events --context` streams from a hosted city.
	gen *genclient.ClientWithResponses
}

type eventsAPIError struct {
	statusCode int
	title      string
	detail     string
}

type eventsAPITransportError struct {
	err error
}

type cliWireEvent struct {
	Actor            string          `json:"actor"`
	Message          string          `json:"message,omitempty"`
	Payload          json.RawMessage `json:"payload,omitempty"`
	RunID            string          `json:"run_id,omitempty"`
	SessionID        string          `json:"session_id,omitempty"`
	StepID           string          `json:"step_id,omitempty"`
	DependsOnStepIDs *[]string       `json:"depends_on_step_ids,omitempty"`
	Seq              int64           `json:"seq"`
	Subject          string          `json:"subject,omitempty"`
	Ts               time.Time       `json:"ts"`
	Type             string          `json:"type"`
	OK               bool            `json:"ok"`
}

type cliWireTaggedEvent struct {
	Actor            string          `json:"actor"`
	City             string          `json:"city"`
	Message          string          `json:"message,omitempty"`
	Payload          json.RawMessage `json:"payload,omitempty"`
	RunID            string          `json:"run_id,omitempty"`
	SessionID        string          `json:"session_id,omitempty"`
	StepID           string          `json:"step_id,omitempty"`
	DependsOnStepIDs *[]string       `json:"depends_on_step_ids,omitempty"`
	Seq              int64           `json:"seq"`
	Subject          string          `json:"subject,omitempty"`
	Ts               time.Time       `json:"ts"`
	Type             string          `json:"type"`
	OK               bool            `json:"ok"`
}

type cliEventsRotateResponse struct {
	Rotated     bool                    `json:"rotated"`
	Reason      string                  `json:"reason,omitempty"`
	Archive     *cliEventsRotateArchive `json:"archive,omitempty"`
	AnchorEvent *cliEventsRotateAnchor  `json:"anchor_event,omitempty"`
	OK          bool                    `json:"ok"`
}

type cliEventsRotateArchive struct {
	Path              string `json:"path"`
	FirstSeq          uint64 `json:"first_seq"`
	LastSeq           uint64 `json:"last_seq"`
	CompressionStatus string `json:"compression_status"`
}

type cliEventsRotateAnchor struct {
	Seq  uint64    `json:"seq"`
	Type string    `json:"type"`
	Ts   time.Time `json:"ts"`
}

type cliEventEnvelope = cliWireEvent

type cliTaggedEventEnvelope = cliWireTaggedEvent

func (e *eventsAPIError) Error() string {
	if e == nil {
		return "request failed"
	}
	if e.detail != "" {
		return e.detail
	}
	if e.title != "" {
		return e.title
	}
	if e.statusCode == 0 {
		return "request failed"
	}
	return fmt.Sprintf("API returned HTTP %d", e.statusCode)
}

func (e *eventsAPITransportError) Error() string {
	if e == nil || e.err == nil {
		return "request failed"
	}
	return fmt.Sprintf("request failed: %v", e.err)
}

func (e *eventsAPITransportError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

var eventsControllerAliveHook = controllerAlive

func (s eventsAPIScope) isSupervisor() bool { return s.cityName == "" }

func (s eventsAPIScope) client() (*genclient.ClientWithResponses, error) {
	if s.gen != nil {
		return s.gen, nil // authenticated remote (--context/--city-url) client
	}
	httpClient := &http.Client{}
	return genclient.NewClientWithResponses(
		s.apiURL,
		genclient.WithHTTPClient(httpClient),
	)
}

func newEventsCmd(stdout, stderr io.Writer) *cobra.Command {
	var apiURL string
	var typeFilter string
	var sinceFlag string
	var watchFlag bool
	var followFlag bool
	var seqFlag bool
	var timeoutFlag string
	var afterFlag uint64
	var afterCursor string
	var payloadMatch []string
	var jsonFlagDeprecated bool

	cmd := &cobra.Command{
		Use:   "events",
		Short: "Show events from the GC API",
		Long: `Show events from the GC API with optional filtering.

The API is the source of truth for both city-scoped and supervisor-scoped
events. In a city directory (or with --city), this command reflects the
city's /v0/city/{cityName}/events and /stream endpoints. Without a city in
scope, it reflects the supervisor's /v0/events and /stream endpoints.

List, watch, and follow output are always JSON Lines. Each line is one API
DTO or SSE envelope.`,
		Example: `  gc events
  gc events --type bead.created --since 1h
  gc events --watch --type convoy.closed --timeout 5m
  gc events --follow
  gc events --seq
  gc events --follow --after-cursor city-a:12,city-b:9`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if afterFlag > 0 && strings.TrimSpace(afterCursor) != "" {
				fmt.Fprintln(stderr, "gc events: --after and --after-cursor are mutually exclusive") //nolint:errcheck
				return errExit
			}
			// --after/--after-cursor resume a stream; the plain list and --seq
			// paths do not consume them. Reject rather than silently ignore
			// (a dropped --after otherwise returns the newest tail, masquerading
			// as an events-after-N result). Time-bound a list with --since.
			if (afterFlag > 0 || strings.TrimSpace(afterCursor) != "") && !followFlag && !watchFlag {
				fmt.Fprintln(stderr, "gc events: --after/--after-cursor require --follow or --watch (they resume a stream); use --since to bound a list by time") //nolint:errcheck
				return errExit
			}
			if seqFlag {
				if cmdEventsSeq(apiURL, stdout, stderr) != 0 {
					return errExit
				}
				return nil
			}
			if followFlag {
				if cmdEventsFollow(apiURL, typeFilter, payloadMatch, afterFlag, afterCursor, stdout, stderr) != 0 {
					return errExit
				}
				return nil
			}
			if watchFlag {
				if cmdEventsWatch(apiURL, typeFilter, payloadMatch, afterFlag, afterCursor, timeoutFlag, stdout, stderr) != 0 {
					return errExit
				}
				return nil
			}
			if cmdEvents(apiURL, typeFilter, sinceFlag, payloadMatch, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&apiURL, "api", "", "GC API server URL override (auto-discovered by default)")
	cmd.Flags().StringVar(&typeFilter, "type", "", "Filter by event type (e.g. bead.created)")
	cmd.Flags().StringVar(&sinceFlag, "since", "", "Show events since duration ago (e.g. 1h, 30m)")
	cmd.Flags().BoolVar(&watchFlag, "watch", false, "Block until matching events arrive (exits after first match or buffered replay)")
	cmd.Flags().BoolVar(&followFlag, "follow", false, "Continuously stream events as they arrive")
	cmd.Flags().BoolVar(&seqFlag, "seq", false, "Print the current head cursor and exit")
	cmd.Flags().StringVar(&timeoutFlag, "timeout", "30s", "Max wait duration for --watch (e.g. 30s, 5m)")
	cmd.Flags().Uint64Var(&afterFlag, "after", 0, "Resume from this city event sequence number (city scope only)")
	cmd.Flags().StringVar(&afterCursor, "after-cursor", "", "Resume from this supervisor event cursor (supervisor scope only)")
	cmd.Flags().StringArrayVar(&payloadMatch, "payload-match", nil, "Filter by payload field (key=value or key.subkey=value, repeatable)")
	cmd.Flags().BoolVar(&jsonFlagDeprecated, "json", false, "Deprecated: output is always JSONL. Accepted for back-compat.")
	_ = cmd.Flags().MarkDeprecated("json", "output is always JSONL; the flag is now a no-op and will be removed in a future release")
	cmd.AddCommand(newEventsRotateCmd(stdout, stderr))
	cmd.AddCommand(newEventsReemitExecutionCmd(stdout, stderr))
	return cmd
}

func newEventsRotateCmd(stdout, stderr io.Writer) *cobra.Command {
	var apiURL string
	var wait bool
	cmd := &cobra.Command{
		Use:   "rotate",
		Short: "Force rotate the city event log",
		Long: `Force rotate the city event log through the running supervisor.

Output is one JSON line. Empty active logs are successful no-ops.`,
		Example: `  gc events rotate
  gc events rotate --wait
  gc --city /path/to/city events rotate --api http://127.0.0.1:8080`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if cmdEventsRotate(apiURL, wait, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&apiURL, "api", "", "GC API server URL override (auto-discovered by default)")
	cmd.Flags().BoolVar(&wait, "wait", false, "Wait for archive compression to complete before returning")
	return cmd
}

func cmdEvents(apiURLOverride, typeFilter, sinceFlag string, payloadMatchArgs []string, stdout, stderr io.Writer) int {
	if err := validateEventsSince(sinceFlag); err != nil {
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1
	}
	pm, err := parsePayloadMatch(payloadMatchArgs)
	if err != nil {
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1
	}
	scope, code := openEventsScope(apiURLOverride, stderr)
	if code != 0 {
		return code
	}
	return doEvents(scope, typeFilter, sinceFlag, pm, stdout, stderr)
}

func cmdEventsSeq(apiURLOverride string, stdout, stderr io.Writer) int {
	scope, code := openEventsScope(apiURLOverride, stderr)
	if code != 0 {
		return code
	}
	return doEventsSeq(scope, stdout, stderr)
}

func cmdEventsFollow(apiURLOverride, typeFilter string, payloadMatchArgs []string, afterSeq uint64, afterCursor string, stdout, stderr io.Writer) int {
	pm, err := parsePayloadMatch(payloadMatchArgs)
	if err != nil {
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1
	}
	scope, code := openEventsScope(apiURLOverride, stderr)
	if code != 0 {
		return code
	}
	if err := validateEventsCursor(scope, afterSeq, afterCursor); err != nil {
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1
	}
	return doEventsFollow(scope, typeFilter, pm, afterSeq, afterCursor, stdout, stderr)
}

func cmdEventsWatch(apiURLOverride, typeFilter string, payloadMatchArgs []string, afterSeq uint64, afterCursor, timeoutFlag string, stdout, stderr io.Writer) int {
	timeout, err := time.ParseDuration(timeoutFlag)
	if err != nil {
		fmt.Fprintf(stderr, "gc events: invalid --timeout %q: %v\n", timeoutFlag, err) //nolint:errcheck
		return 1
	}
	pm, err := parsePayloadMatch(payloadMatchArgs)
	if err != nil {
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1
	}
	scope, code := openEventsScope(apiURLOverride, stderr)
	if code != 0 {
		return code
	}
	if err := validateEventsCursor(scope, afterSeq, afterCursor); err != nil {
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1
	}
	return doEventsWatch(scope, typeFilter, pm, afterSeq, afterCursor, timeout, stdout, stderr)
}

func cmdEventsRotate(apiURLOverride string, wait bool, stdout, stderr io.Writer) int {
	scope, err := resolveEventsScope(apiURLOverride)
	if err != nil {
		fmt.Fprintln(stderr, "gc events: rotate requires a running supervisor; start it with 'gc supervisor start'") //nolint:errcheck
		return 1
	}
	return doEventsRotate(scope, wait, stdout, stderr)
}

func openEventsScope(apiURLOverride string, stderr io.Writer) (eventsAPIScope, int) {
	scope, err := resolveEventsScope(apiURLOverride)
	if err != nil {
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return eventsAPIScope{}, 1
	}
	return scope, 0
}

func resolveEventsScope(apiURLOverride string) (eventsAPIScope, error) {
	// --api is an alias of --city-url: both name a remote terminus and share the
	// flag tier, so combining them (or --api with --context) is a loud conflict
	// rather than a silent shadow (gate G3, Decision 4). A remote target set
	// WITHOUT --api is instead refused by the capability gate below, when
	// resolveDashboardContext -> resolveCity resolves it.
	if strings.TrimSpace(apiURLOverride) != "" && remoteFlagPresent() {
		return eventsAPIScope{}, fmt.Errorf("cannot combine --api with --city-url/--context: both select a remote city; use one")
	}
	if override := strings.TrimSpace(apiURLOverride); override != "" {
		localSupervisorAPI := matchesLocalSupervisorAPI(override)
		// Try local city context for display (soft fail — no-city and remote-
		// only scenarios must both work when --api is explicit).
		var cityPath, cityName string
		if cp, cfg, cityErr := resolveDashboardContext(); cityErr == nil {
			cityPath = cp
			cityName = resolvedEventsCityName(cp, cfg)
			if localSupervisorAPI {
				cityName = resolvedManagedEventsCityName(cp, cityName)
			}
		}
		return eventsAPIScope{
			apiURL:             strings.TrimRight(override, "/"),
			cityName:           cityName,
			cityPath:           cityPath,
			explicitAPI:        true,
			localSupervisorAPI: localSupervisorAPI,
		}, nil
	}

	// Remote target (--context/--city-url/env/sticky default): stream events from
	// the hosted city with its context auth. Intercept here, before the local
	// resolveDashboardContext path (which gates a remote target loudly). A
	// city-discovery "not in a city directory" error is NOT fatal — the local
	// path soft-fails it into the supervisor scope, so fall through instead of
	// breaking `gc events` run outside a city directory against a supervisor.
	rctx, rerr := resolveContextAllowRemote()
	if rerr != nil && !isCityDiscoveryNotFound(rerr) {
		return eventsAPIScope{}, rerr
	}
	if rerr == nil && rctx.Remote != nil {
		opts, oerr := remoteClientOptions(rctx.Remote)
		if oerr != nil {
			return eventsAPIScope{}, oerr
		}
		gen, gerr := gcapi.NewRemoteEventsClient(rctx.Remote.BaseURL, opts)
		if gerr != nil {
			return eventsAPIScope{}, gerr
		}
		return eventsAPIScope{
			apiURL:   strings.TrimRight(rctx.Remote.BaseURL, "/"),
			cityName: rctx.Remote.CityName,
			gen:      gen,
		}, nil
	}

	cityPath, cfg, err := resolveDashboardContext()
	if err != nil {
		return eventsAPIScope{}, err
	}

	cityName := resolvedEventsCityName(cityPath, cfg)

	if supervisorAliveHook() != 0 {
		cityName = resolvedManagedEventsCityName(cityPath, cityName)
		baseURL, err := supervisorAPIBaseURL()
		if err != nil {
			return eventsAPIScope{}, err
		}
		return eventsAPIScope{
			apiURL:   strings.TrimRight(baseURL, "/"),
			cityName: cityName,
			cityPath: cityPath,
		}, nil
	}

	if cityPath == "" {
		return eventsAPIScope{}, fmt.Errorf(
			"could not auto-discover the supervisor API; start the supervisor with %q or pass --api explicitly",
			"gc supervisor start",
		)
	}
	// Standalone-controller mode: the controller's API now serves
	// supervisor-shaped /v0/city/{cityName}/... routes, so `gc events`
	// can target it directly. Fall through to auto-discovery instead
	// of rejecting.
	if hasStandaloneDashboardAPI(cfg) {
		if eventsControllerAliveHook(cityPath) == 0 {
			return eventsAPIScope{
				cityName:  cityName,
				cityPath:  cityPath,
				localOnly: true,
			}, nil
		}
		return eventsAPIScope{
			apiURL:   strings.TrimRight(standaloneAPIBaseURL(cfg), "/"),
			cityName: cityName,
			cityPath: cityPath,
		}, nil
	}
	return eventsAPIScope{}, fmt.Errorf(
		"could not auto-discover the supervisor API for %q; start the supervisor with %q or pass --api explicitly",
		cityPath,
		"gc supervisor start",
	)
}

func matchesLocalSupervisorAPI(apiURLOverride string) bool {
	baseURL, err := supervisorAPIBaseURL()
	if err != nil {
		return false
	}
	return sameEventsAPIEndpoint(baseURL, apiURLOverride)
}

func sameEventsAPIEndpoint(a, b string) bool {
	left, err := url.Parse(strings.TrimSpace(a))
	if err != nil {
		return false
	}
	right, err := url.Parse(strings.TrimSpace(b))
	if err != nil {
		return false
	}
	if !strings.EqualFold(left.Scheme, right.Scheme) {
		return false
	}
	if normalizedURLPort(left) != normalizedURLPort(right) {
		return false
	}
	if !sameEventsAPIHost(left.Hostname(), right.Hostname()) {
		return false
	}
	return strings.TrimRight(left.EscapedPath(), "/") == strings.TrimRight(right.EscapedPath(), "/")
}

func normalizedURLPort(u *url.URL) string {
	if u == nil {
		return ""
	}
	if port := u.Port(); port != "" {
		return port
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	default:
		return "80"
	}
}

func sameEventsAPIHost(a, b string) bool {
	a = strings.ToLower(strings.Trim(a, "[]"))
	b = strings.ToLower(strings.Trim(b, "[]"))
	if a == b {
		return true
	}
	return isLoopbackEventsHost(a) && isLoopbackEventsHost(b)
}

func isLoopbackEventsHost(host string) bool {
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}

func resolvedManagedEventsCityName(cityPath, fallback string) string {
	if strings.TrimSpace(cityPath) == "" {
		return fallback
	}
	entry, registered, err := registeredCityEntry(cityPath)
	if err != nil || !registered {
		return fallback
	}
	if name := strings.TrimSpace(entry.EffectiveName()); name != "" {
		return name
	}
	return fallback
}

func resolvedEventsCityName(cityPath string, cfg *config.City) string {
	return loadedCityName(cfg, cityPath)
}

func validateEventsCursor(scope eventsAPIScope, afterSeq uint64, afterCursor string) error {
	if scope.isSupervisor() && afterSeq > 0 {
		return fmt.Errorf("--after is only valid when a city is in scope; use --after-cursor for supervisor events")
	}
	if !scope.isSupervisor() && strings.TrimSpace(afterCursor) != "" {
		return fmt.Errorf("--after-cursor is only valid in supervisor scope")
	}
	return nil
}

func validateEventsSince(sinceFlag string) error {
	if strings.TrimSpace(sinceFlag) == "" {
		return nil
	}
	if _, err := time.ParseDuration(sinceFlag); err != nil {
		return fmt.Errorf("invalid --since %q: %w", sinceFlag, err)
	}
	return nil
}

func doEvents(scope eventsAPIScope, typeFilter, sinceFlag string, payloadMatch map[string][]string, stdout, stderr io.Writer) int {
	if scope.localOnly {
		code, _ := printLocalCityEvents(scope, stoppedCityLocalFallbackError(scope), typeFilter, sinceFlag, payloadMatch, stdout, stderr)
		return code
	}

	client, err := scope.client()
	if err != nil {
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1
	}

	if scope.isSupervisor() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		items, err := fetchSupervisorEvents(ctx, client, typeFilter, sinceFlag)
		if err != nil {
			fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
			return 1
		}
		items = filterSupervisorEvents(items, typeFilter, payloadMatch)
		return printJSONLines(items, stdout, stderr)
	}

	// The city list drains a --since window across as many pages as it takes.
	// The walk stays bounded in aggregate -- an unbounded walk would trade a
	// fast failure for a hang -- but running out of budget now truncates the
	// window and says so, instead of discarding every page already fetched.
	ctx, cancel := context.WithTimeout(context.Background(), cityEventsWalkBudget)
	defer cancel()

	items, err := fetchCityEvents(ctx, client, scope.cityName, typeFilter, sinceFlag, stderr)
	if err != nil {
		if code, ok := printLocalCityEvents(scope, err, typeFilter, sinceFlag, payloadMatch, stdout, stderr); ok {
			return code
		}
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1
	}
	items = filterCityEvents(items, 0, typeFilter, payloadMatch)
	return printJSONLines(items, stdout, stderr)
}

func doEventsSeq(scope eventsAPIScope, stdout, stderr io.Writer) int {
	if scope.localOnly {
		fallback, _, fallbackErr := readLocalCityHeadIndex(scope, stoppedCityLocalFallbackError(scope))
		if fallbackErr != nil {
			fmt.Fprintf(stderr, "gc events: %v\n", fallbackErr) //nolint:errcheck
			return 1
		}
		fmt.Fprintln(stdout, fallback) //nolint:errcheck
		return 0
	}

	client, err := scope.client()
	if err != nil {
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if scope.isSupervisor() {
		cursor, err := fetchSupervisorHeadCursor(ctx, client)
		if err != nil {
			fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
			return 1
		}
		if cursor == "" {
			cursor = "0"
		}
		fmt.Fprintln(stdout, cursor) //nolint:errcheck
		return 0
	}

	index, err := fetchCityHeadIndex(ctx, client, scope.cityName)
	if err != nil {
		if fallback, ok, fallbackErr := readLocalCityHeadIndex(scope, err); ok {
			if fallbackErr != nil {
				fmt.Fprintf(stderr, "gc events: %v\n", fallbackErr) //nolint:errcheck
				return 1
			}
			fmt.Fprintln(stdout, fallback) //nolint:errcheck
			return 0
		}
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1
	}
	fmt.Fprintln(stdout, index) //nolint:errcheck
	return 0
}

func readLocalCityEvents(scope eventsAPIScope, apiErr error, typeFilter, sinceFlag string, warningWriter io.Writer) ([]cliWireEvent, bool, error) {
	items := []cliWireEvent{}
	ok, err := eachLocalCityEvent(scope, apiErr, typeFilter, sinceFlag, warningWriter, func(item cliWireEvent) error {
		items = append(items, item)
		return nil
	})
	if !ok || err != nil {
		return nil, ok, err
	}
	return items, true, nil
}

// printLocalCityEvents prints the local fallback's events, filtered as the API
// path filters them, as eachLocalCityEvent reads them. handled is false when
// the fallback does not apply.
func printLocalCityEvents(scope eventsAPIScope, apiErr error, typeFilter, sinceFlag string, payloadMatch map[string][]string, stdout, stderr io.Writer) (code int, handled bool) {
	var writeErr error
	ok, err := eachLocalCityEvent(scope, apiErr, typeFilter, sinceFlag, stderr, func(item cliWireEvent) error {
		if len(filterCityEvents([]cliWireEvent{item}, 0, typeFilter, payloadMatch)) == 0 {
			return nil
		}
		writeErr = writeJSONLValue(stdout, item)
		return writeErr
	})
	switch {
	case !ok:
		return 0, false
	case writeErr != nil:
		fmt.Fprintf(stderr, "gc events: marshal: %v\n", writeErr) //nolint:errcheck
		return 1, true
	case err != nil:
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1, true
	}
	return 0, true
}

// eachLocalCityEvent is readLocalCityEvents for a caller that takes each event
// as it is read. A --since window is streamed from the log, oldest first,
// instead of being collected, so its size does not bound memory. It returns
// fn's first error as is.
func eachLocalCityEvent(scope eventsAPIScope, apiErr error, typeFilter, sinceFlag string, warningWriter io.Writer, fn func(cliWireEvent) error) (bool, error) {
	if !shouldUseLocalCityEventsFallback(scope, apiErr) {
		return false, nil
	}
	if err := refuseLocalEventsOnWorkerSite(scope); err != nil {
		return true, err
	}
	filter := events.Filter{Type: strings.TrimSpace(typeFilter)}
	if cutoff, err := eventsSinceCutoff(sinceFlag); err != nil {
		return true, err
	} else if !cutoff.IsZero() {
		filter.Since = cutoff
	}

	path := filepath.Join(scope.cityPath, ".gc", "events.jsonl")

	// Mirror fetchCityEvents' bound. A --since read is a time window and is
	// returned whole; an unfiltered read means "recent activity" and is capped
	// at the newest page. Without the cap this scanned the entire history and
	// returned it oldest-first, which on a long-lived city both contradicted
	// the answer a running city gives and paid a full-file scan to do it.
	//
	// The tail read covers the active log only, so a city that rotated moments
	// ago can hold fewer than a page there and report fewer events than a
	// running city would (ga-gm2o). The "older events were omitted" notice
	// below fires whenever matching events older than the returned window
	// exist — whether the page cap cut them off or they live in a rotated
	// archive the tail read cannot see — and the window never invents events
	// that are not in it.
	if filter.Since.IsZero() {
		all, err := events.ReadFilteredTail(path, filter, int(cityEventsPageLimit))
		if err != nil {
			return true, fmt.Errorf("reading local city events: %w", err)
		}
		if localCityEventsHaveOlderMatches(path, filter, all) {
			fmt.Fprintf(warningWriter, "gc events: showing the newest %d events; older matching events were omitted. Use --since <duration> to fetch a full time window.\n", len(all)) //nolint:errcheck
		}
		for _, item := range localWireEvents(all, warningWriter) {
			if err := fn(item); err != nil {
				return true, err
			}
		}
		return true, nil
	}

	var fnErr error
	err := events.ReadFilteredEach(context.Background(), path, filter, func(e events.Event) error {
		fnErr = fn(localWireEvent(e, warningWriter))
		return fnErr
	})
	if fnErr != nil {
		return true, fnErr
	}
	if err != nil {
		return true, fmt.Errorf("reading local city events: %w", err)
	}
	return true, nil
}

// localCityEventsHaveOlderMatches reports whether matching events older than
// the returned window exist. ReadFilteredTail covers the ACTIVE log only and
// stops at the page cap, so older matches sit either below the cap or in a
// rotated archive the tail read cannot see. A Limit-1 probe below the window's
// oldest seq is archive-aware and answers both cases, and it stays quiet on a
// log holding exactly one page with nothing older — which the previous
// len(all) >= cityEventsPageLimit test reported as truncation. An empty window
// probes without a seq bound, so a rotated city whose --type matches live only
// in an archive still gets the notice instead of a silent empty result.
// Best-effort: if the probe itself fails, fall back to the page-cap test rather
// than failing a read the user asked for.
func localCityEventsHaveOlderMatches(path string, filter events.Filter, window []events.Event) bool {
	probe := filter
	probe.Limit = 1
	if len(window) > 0 {
		probe.BeforeSeq = window[0].Seq
	}
	older, err := events.ReadFiltered(path, probe)
	if err != nil {
		return int64(len(window)) >= cityEventsPageLimit
	}
	return len(older) > 0
}

// localWireEvents converts a read slice into the CLI wire shape, preserving
// the chronological order both read paths return.
func localWireEvents(all []events.Event, warningWriter io.Writer) []cliWireEvent {
	items := make([]cliWireEvent, 0, len(all))
	for _, item := range all {
		items = append(items, localWireEvent(item, warningWriter))
	}
	return items
}

func readLocalCityHeadIndex(scope eventsAPIScope, apiErr error) (string, bool, error) {
	if !shouldUseLocalCityEventsFallback(scope, apiErr) {
		return "", false, nil
	}
	if err := refuseLocalEventsOnWorkerSite(scope); err != nil {
		return "", true, err
	}
	seq, err := events.ReadLatestSeq(filepath.Join(scope.cityPath, ".gc", "events.jsonl"))
	if err != nil {
		return "", true, fmt.Errorf("reading local city event head: %w", err)
	}
	return strconv.FormatUint(seq, 10), true, nil
}

// refuseLocalEventsOnWorkerSite refuses the local fallback in a box: its
// events.jsonl holds only what this box wrote, not the city's events, so
// reading it as the city's log would answer with the wrong history.
func refuseLocalEventsOnWorkerSite(scope eventsAPIScope) error {
	if onWorkerSite(scope.cityPath) {
		return errWorkerSiteLocalState{what: "events"}
	}
	return nil
}

func shouldUseLocalCityEventsFallback(scope eventsAPIScope, apiErr error) bool {
	if strings.TrimSpace(scope.cityPath) == "" || apiErr == nil {
		return false
	}
	if scope.explicitAPI && !scope.localSupervisorAPI {
		return false
	}
	var problem *eventsAPIError
	if errors.As(apiErr, &problem) {
		switch problem.statusCode {
		case http.StatusNotFound:
			return gcapi.IsCityNotFoundOrNotRunningDetail(problem.detail)
		case http.StatusServiceUnavailable:
			// A city that is still starting has no API yet either; its
			// on-disk event log is readable, as it was when this answered 404.
			return gcapi.IsCityStartingDetail(problem.detail)
		}
		return false
	}
	if scope.explicitAPI && scope.localSupervisorAPI {
		var transport *eventsAPITransportError
		return errors.As(apiErr, &transport)
	}
	return false
}

func printStreamingCityAPIRequirement(mode string, stderr io.Writer) {
	_, _ = fmt.Fprintf(
		stderr,
		"gc events: %s requires a running city API; local fallback only supports `gc events` and `gc events --seq` when the city is stopped\n",
		mode,
	)
}

func requireStreamingCityAPI(ctx context.Context, client *genclient.ClientWithResponses, scope eventsAPIScope, mode string, stderr io.Writer) (string, bool) {
	head, err := fetchCityHeadIndex(ctx, client, scope.cityName)
	if err == nil {
		return head, true
	}
	if shouldUseLocalCityEventsFallback(scope, err) {
		printStreamingCityAPIRequirement(mode, stderr)
		return "", false
	}
	fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
	return "", false
}

func requireStreamingCityEventsReachable(ctx context.Context, client *genclient.ClientWithResponses, scope eventsAPIScope, mode string, stderr io.Writer) bool {
	if err := probeCityEventsReachable(ctx, client, scope.cityName); err != nil {
		if shouldUseLocalCityEventsFallback(scope, err) {
			printStreamingCityAPIRequirement(mode, stderr)
			return false
		}
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return false
	}
	return true
}

func stoppedCityLocalFallbackError(scope eventsAPIScope) error {
	return &eventsAPIError{
		statusCode: http.StatusNotFound,
		detail:     gcapi.CityNotFoundOrNotRunningDetail(scope.cityName),
	}
}

func eventsSinceCutoff(sinceFlag string) (time.Time, error) {
	sinceFlag = strings.TrimSpace(sinceFlag)
	if sinceFlag == "" {
		return time.Time{}, nil
	}
	d, err := time.ParseDuration(sinceFlag)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid --since %q: %w", sinceFlag, err)
	}
	return time.Now().Add(-d), nil
}

func localWireEvent(e events.Event, _ io.Writer) cliWireEvent {
	item := cliWireEvent{
		Actor:            e.Actor,
		Seq:              int64(e.Seq),
		Ts:               e.Ts,
		Type:             e.Type,
		RunID:            e.RunID,
		SessionID:        e.SessionID,
		StepID:           e.StepID,
		DependsOnStepIDs: cloneCLIEventStepDependencies(e.DependsOnStepIDs),
		OK:               true,
	}
	if e.Subject != "" {
		item.Subject = e.Subject
	}
	if e.Message != "" {
		item.Message = e.Message
	}
	if len(e.Payload) > 0 && string(e.Payload) != "null" {
		item.Payload = append(json.RawMessage(nil), e.Payload...)
	}
	return item
}

func cloneCLIEventStepDependencies(dependencies *[]string) *[]string {
	if dependencies == nil {
		return nil
	}
	clone := make([]string, len(*dependencies))
	copy(clone, *dependencies)
	return &clone
}

func cityWireEventFromTyped(item genclient.TypedEventStreamEnvelope) (cliWireEvent, error) {
	data, err := json.Marshal(item)
	if err != nil {
		return cliWireEvent{}, err
	}
	var out cliWireEvent
	if err := json.Unmarshal(data, &out); err != nil {
		return cliWireEvent{}, err
	}
	out.OK = true
	return out, nil
}

func supervisorWireEventFromTyped(item genclient.TypedTaggedEventStreamEnvelope) (cliWireTaggedEvent, error) {
	data, err := json.Marshal(item)
	if err != nil {
		return cliWireTaggedEvent{}, err
	}
	var out cliWireTaggedEvent
	if err := json.Unmarshal(data, &out); err != nil {
		return cliWireTaggedEvent{}, err
	}
	out.OK = true
	return out, nil
}

func doEventsFollow(scope eventsAPIScope, typeFilter string, payloadMatch map[string][]string, afterSeq uint64, afterCursor string, stdout, stderr io.Writer) int {
	if scope.localOnly {
		printStreamingCityAPIRequirement("--follow", stderr)
		return 1
	}

	client, err := scope.client()
	if err != nil {
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1
	}

	ctx := context.Background()
	if scope.isSupervisor() {
		cursor := strings.TrimSpace(afterCursor)
		if cursor == "" {
			cursor, err = fetchSupervisorHeadCursor(ctx, client)
			if err != nil {
				fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
				return 1
			}
		}
		return streamSupervisorEvents(ctx, client, cursor, typeFilter, payloadMatch, false, stdout, stderr)
	}

	resumeSeq := afterSeq
	if resumeSeq == 0 {
		head, ok := requireStreamingCityAPI(ctx, client, scope, "--follow", stderr)
		if !ok {
			return 1
		}
		resumeSeq, err = strconv.ParseUint(head, 10, 64)
		if err != nil {
			fmt.Fprintf(stderr, "gc events: invalid X-GC-Index %q\n", head) //nolint:errcheck
			return 1
		}
	} else if !requireStreamingCityEventsReachable(ctx, client, scope, "--follow", stderr) {
		return 1
	}
	return streamCityEvents(ctx, client, scope.cityName, resumeSeq, typeFilter, payloadMatch, false, stdout, stderr)
}

func doEventsWatch(scope eventsAPIScope, typeFilter string, payloadMatch map[string][]string, afterSeq uint64, afterCursor string, timeout time.Duration, stdout, stderr io.Writer) int {
	if scope.localOnly {
		printStreamingCityAPIRequirement("--watch", stderr)
		return 1
	}

	client, err := scope.client()
	if err != nil {
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if scope.isSupervisor() {
		cursor := strings.TrimSpace(afterCursor)
		if cursor != "" {
			items, err := fetchSupervisorEvents(ctx, client, "", "")
			if err != nil {
				fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
				return 1
			}
			matches := filterSupervisorEventsAfterCursor(items, cursor, typeFilter, payloadMatch)
			if len(matches) > 0 {
				return printJSONLines(taggedEnvelopesFor(matches), stdout, stderr)
			}
		} else {
			cursor, err = fetchSupervisorHeadCursor(ctx, client)
			if err != nil {
				fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
				return 1
			}
		}
		return streamSupervisorEvents(ctx, client, cursor, typeFilter, payloadMatch, true, stdout, stderr)
	}

	resumeSeq := afterSeq
	if resumeSeq > 0 {
		items, err := fetchCityEventsAfterSeq(ctx, client, scope.cityName, resumeSeq)
		if err != nil {
			if shouldUseLocalCityEventsFallback(scope, err) {
				printStreamingCityAPIRequirement("--watch", stderr)
				return 1
			}
			fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
			return 1
		}
		matches := filterCityEvents(items, resumeSeq, typeFilter, payloadMatch)
		if len(matches) > 0 {
			return printJSONLines(cityEnvelopesFor(matches), stdout, stderr)
		}
	} else {
		head, ok := requireStreamingCityAPI(ctx, client, scope, "--watch", stderr)
		if !ok {
			return 1
		}
		resumeSeq, err = strconv.ParseUint(head, 10, 64)
		if err != nil {
			fmt.Fprintf(stderr, "gc events: invalid X-GC-Index %q\n", head) //nolint:errcheck
			return 1
		}
	}

	return streamCityEvents(ctx, client, scope.cityName, resumeSeq, typeFilter, payloadMatch, true, stdout, stderr)
}

func doEventsRotate(scope eventsAPIScope, wait bool, stdout, stderr io.Writer) int {
	if scope.localOnly || strings.TrimSpace(scope.apiURL) == "" {
		printEventsRotateSupervisorRequired(stderr)
		return 1
	}
	if scope.isSupervisor() {
		fmt.Fprintln(stderr, "gc events: rotate requires a city in scope; run from a city directory or pass --city") //nolint:errcheck
		return 1
	}
	// rotate is a MUTATION (POST /events/rotate). The remote events client is
	// read-only (no city-write grant), so a hardened city would 401 even with a
	// configured grant_command. Refuse it clearly rather than route a mutation
	// through the read lane; the read events subcommands still stream remotely.
	if scope.gen != nil {
		fmt.Fprintln(stderr, "gc events rotate: not supported for a remote city (it mutates the events log; run it from the city's own host)") //nolint:errcheck
		return 1
	}

	client, err := scope.client()
	if err != nil {
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	resp, err := rotateCityEvents(ctx, client, scope.cityName, wait)
	if err != nil {
		printEventsRotateError(scope, err, stderr)
		return 1
	}
	if wait && resp.Rotated && resp.Archive != nil && resp.Archive.CompressionStatus != "complete" {
		_, _ = fmt.Fprintf(
			stderr,
			"gc events: rotation succeeded but compression did not complete within 30s; archive_path=%s; check disk space and retry\n",
			resp.Archive.Path,
		)
		return 1
	}
	return printJSONLines(resp, stdout, stderr)
}

func rotateCityEvents(ctx context.Context, client *genclient.ClientWithResponses, cityName string, wait bool) (cliEventsRotateResponse, error) {
	params := &genclient.RotateEventsParams{XGCRequest: "true"}
	if wait {
		params.Wait = &wait
	}
	resp, err := client.RotateEventsWithResponse(ctx, cityName, params)
	if err != nil {
		return cliEventsRotateResponse{}, &eventsAPITransportError{err: err}
	}
	if err := eventsListError(resp.StatusCode(), resp.Body); err != nil {
		return cliEventsRotateResponse{}, err
	}
	if resp.JSON200 == nil {
		return cliEventsRotateResponse{}, fmt.Errorf("empty rotate response")
	}
	return cliRotateResponseFromGen(*resp.JSON200)
}

func cliRotateResponseFromGen(item genclient.EventRotateResponse) (cliEventsRotateResponse, error) {
	data, err := json.Marshal(item)
	if err != nil {
		return cliEventsRotateResponse{}, err
	}
	var out cliEventsRotateResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return cliEventsRotateResponse{}, err
	}
	out.OK = true
	return out, nil
}

func printEventsRotateError(scope eventsAPIScope, err error, stderr io.Writer) {
	if isEventsRotateSupervisorRequired(err) {
		printEventsRotateSupervisorRequired(stderr)
		return
	}

	var apiErr *eventsAPIError
	if errors.As(err, &apiErr) {
		msg := strings.TrimSpace(apiErr.Error())
		if apiErr.statusCode == http.StatusNotFound && gcapi.IsCityNotFoundOrNotRunningDetail(apiErr.detail) {
			fmt.Fprintf(stderr, "gc events: city '%s' not found; run 'gc supervisor cities' to list registered cities\n", scope.cityName) //nolint:errcheck
			return
		}
		if apiErr.statusCode == http.StatusMethodNotAllowed && strings.HasPrefix(msg, "rotation is only supported") {
			msg = "rotate" + strings.TrimPrefix(msg, "rotation")
		}
		fmt.Fprintf(stderr, "gc events: %s\n", msg) //nolint:errcheck
		return
	}

	fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
}

func isEventsRotateSupervisorRequired(err error) bool {
	var transport *eventsAPITransportError
	return errors.As(err, &transport)
}

func printEventsRotateSupervisorRequired(stderr io.Writer) {
	fmt.Fprintln(stderr, "gc events: rotate requires a running supervisor; start it with 'gc supervisor start'") //nolint:errcheck
}

func probeCityEventsReachable(ctx context.Context, client *genclient.ClientWithResponses, cityName string) error {
	limit := int64(1)
	resp, err := client.GetV0CityByCityNameEventsWithResponse(ctx, cityName, &genclient.GetV0CityByCityNameEventsParams{
		Limit: &limit,
	})
	if err != nil {
		return &eventsAPITransportError{err: err}
	}
	return eventsListError(resp.StatusCode(), resp.Body)
}

// cityEventsPageLimit bounds one page of the city event list. The endpoint
// serves seq-DESC pages and mints next_cursor when more matching rows exist
// strictly below the page's oldest seq (#4194).
const cityEventsPageLimit = int64(500)

// The city event list is drained under two separate budgets, because a
// --since window is walked across however many pages it takes (#4385) and the
// two failures they catch are not the same failure:
//
//   - cityEventsPageTimeout bounds ONE page request, so a walk is bounded per
//     request rather than in aggregate.
//   - cityEventsWalkBudget bounds the WHOLE walk. It is the ceiling on how
//     long `gc events --since ...` may run, so that a wide window degrades
//     instead of hanging.
//
// Both default to 30s, and the page context is derived from the walk context,
// so today the page bound coincides with the walk bound: it is a per-request
// floor that becomes independently live if either value is retuned. The walk
// budget is what bites in the shipped configuration.
//
// A single budget cannot do both jobs. Charging the whole walk to one
// per-request deadline is what made a wide window fail on its size rather
// than on server health -- and fail having discarded every page it had
// already fetched. Hitting the walk budget is therefore a truncation, not an
// error: fetchCityEvents returns the pages it has and labels them.
//
// Both are vars so tests can exercise the walk without real-time waits.
var (
	cityEventsPageTimeout = 30 * time.Second
	cityEventsWalkBudget  = 30 * time.Second
)

// fetchCityEventsPage issues a single page request under its own deadline, so
// that a multi-page walk is bounded per request rather than in aggregate.
func fetchCityEventsPage(ctx context.Context, client *genclient.ClientWithResponses, cityName string, params *genclient.GetV0CityByCityNameEventsParams) (*genclient.GetV0CityByCityNameEventsResponse, error) {
	pageCtx, cancel := context.WithTimeout(ctx, cityEventsPageTimeout)
	defer cancel()
	resp, err := client.GetV0CityByCityNameEventsWithResponse(pageCtx, cityName, params)
	if err != nil {
		return nil, &eventsAPITransportError{err: err}
	}
	return resp, nil
}

// fetchCityEvents fetches city events matching the type/since filter and
// returns them chronologically (ascending seq). The endpoint is a keyset,
// seq-DESC (newest first) paginated list; a truncated page carries a
// next_cursor pointing strictly below the page's oldest seq.
//
// A bounded --since window is drained across pages so the requested window is
// reported in full — otherwise any window holding more than one page of events
// silently under-reports (the bug this fixes). Without --since the request is
// unbounded, so the fetch stays a single page: gc events means "recent
// activity", and a full descending drain of a 100 MB+ event history would blow
// the command timeout for no user benefit. In that single-page case, when the
// server signals more via next_cursor, an explicit truncation notice is written
// to warn rather than silently dropping the older matches.
func fetchCityEvents(ctx context.Context, client *genclient.ClientWithResponses, cityName, typeFilter, sinceFlag string, warn io.Writer) ([]cliWireEvent, error) {
	paginate := strings.TrimSpace(sinceFlag) != ""
	var all []cliWireEvent
	cursor := ""
	for {
		limit := cityEventsPageLimit
		params := &genclient.GetV0CityByCityNameEventsParams{
			Limit: &limit,
		}
		if strings.TrimSpace(typeFilter) != "" {
			params.Type = &typeFilter
		}
		if strings.TrimSpace(sinceFlag) != "" {
			params.Since = &sinceFlag
		}
		if cursor != "" {
			params.Cursor = &cursor
		}
		resp, err := fetchCityEventsPage(ctx, client, cityName, params)
		if err != nil {
			// Out of walk budget mid-drain. Every page already fetched is
			// good data, and throwing it away is strictly worse than a short
			// window the caller can see is short -- so report the truncation
			// the same way the single-page cap below does, and return.
			if paginate && len(all) > 0 && ctx.Err() != nil {
				fmt.Fprintf(warn, "gc events: showing the newest %d events in the window; the walk ran out of time before reaching the older end. Use a narrower --since to fetch a full window.\n", len(all)) //nolint:errcheck
				break
			}
			return nil, err
		}
		if err := eventsListError(resp.StatusCode(), resp.Body); err != nil {
			return nil, err
		}
		if resp.JSON200 == nil || resp.JSON200.Items == nil {
			break
		}
		for _, item := range *resp.JSON200.Items {
			wire, err := cityWireEventFromTyped(item)
			if err != nil {
				return nil, fmt.Errorf("decoding city event list item: %w", err)
			}
			all = append(all, wire)
		}
		next := ""
		if resp.JSON200.NextCursor != nil {
			next = strings.TrimSpace(*resp.JSON200.NextCursor)
		}
		if next == "" {
			break // window (or the whole history) exhausted
		}
		if !paginate {
			fmt.Fprintf(warn, "gc events: showing the newest %d events; older matching events were omitted. Use --since <duration> to fetch a full time window.\n", len(all)) //nolint:errcheck
			break
		}
		if next == cursor {
			// Defensive: a conforming server advances the keyset boundary
			// strictly downward each page, so the cursor never repeats. Bail
			// rather than spin forever on a misbehaving server.
			break
		}
		cursor = next
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Seq < all[j].Seq })
	return all, nil
}

// fetchCityEventsAfterSeq returns every city event with Seq > afterSeq in
// ascending seq order, walking the seq-DESC keyset list (#4194) from the head
// and following next_cursor until a page descends to afterSeq (or the history
// is exhausted). Unlike fetchCityEvents this paginates: the --watch buffered
// replay needs the whole gap since the resume seq, and a single newest page
// would silently drop events whenever more than one page arrived since afterSeq.
// The walk is bounded by (head - afterSeq); --watch resumes are normally recent.
func fetchCityEventsAfterSeq(ctx context.Context, client *genclient.ClientWithResponses, cityName string, afterSeq uint64) ([]cliWireEvent, error) {
	var all []cliWireEvent
	cursor := ""
	for {
		limit := int64(500)
		params := &genclient.GetV0CityByCityNameEventsParams{
			Limit: &limit,
		}
		if cursor != "" {
			params.Cursor = &cursor
		}
		resp, err := client.GetV0CityByCityNameEventsWithResponse(ctx, cityName, params)
		if err != nil {
			return nil, &eventsAPITransportError{err: err}
		}
		if err := eventsListError(resp.StatusCode(), resp.Body); err != nil {
			return nil, err
		}
		if resp.JSON200 == nil || resp.JSON200.Items == nil {
			break
		}
		// Collect every event above the resume seq; note if this page reached
		// down to or below it. Order-agnostic: a page that already spans the
		// resume seq needs no older page, whichever way its rows are ordered.
		reachedFloor := false
		for _, item := range *resp.JSON200.Items {
			wire, err := cityWireEventFromTyped(item)
			if err != nil {
				return nil, fmt.Errorf("decoding city event list item: %w", err)
			}
			if wire.Seq <= int64(afterSeq) {
				reachedFloor = true
				continue
			}
			all = append(all, wire)
		}
		if reachedFloor {
			break // the page descended past the resume seq — history below is covered
		}
		next := ""
		if resp.JSON200.NextCursor != nil {
			next = strings.TrimSpace(*resp.JSON200.NextCursor)
		}
		if next == "" || next == cursor {
			break // history exhausted (or a non-advancing cursor — bail rather than spin)
		}
		cursor = next
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Seq < all[j].Seq })
	return all, nil
}

func fetchCityHeadIndex(ctx context.Context, client *genclient.ClientWithResponses, cityName string) (string, error) {
	limit := int64(1)
	resp, err := client.GetV0CityByCityNameEventsWithResponse(ctx, cityName, &genclient.GetV0CityByCityNameEventsParams{
		Limit: &limit,
	})
	if err != nil {
		return "", &eventsAPITransportError{err: err}
	}
	if err := eventsListError(resp.StatusCode(), resp.Body); err != nil {
		return "", err
	}
	if resp.HTTPResponse == nil {
		return "0", nil
	}
	index := strings.TrimSpace(resp.HTTPResponse.Header.Get("X-GC-Index"))
	if index == "" {
		return "", fmt.Errorf("missing X-GC-Index header")
	}
	return index, nil
}

func fetchSupervisorEvents(ctx context.Context, client *genclient.ClientWithResponses, typeFilter, sinceFlag string) ([]cliWireTaggedEvent, error) {
	return fetchSupervisorEventsWithLimit(ctx, client, typeFilter, sinceFlag, 0)
}

// fetchSupervisorEventsWithLimit is like fetchSupervisorEvents but applies
// a server-side result cap when limit > 0. The supervisor returns the
// most recent `limit` events. Used by fetchSupervisorHeadCursor so
// computing the head cursor is a cheap round-trip instead of downloading
// every event in the supervisor's history.
func fetchSupervisorEventsWithLimit(ctx context.Context, client *genclient.ClientWithResponses, typeFilter, sinceFlag string, limit int64) ([]cliWireTaggedEvent, error) {
	params := &genclient.GetV0EventsParams{}
	if strings.TrimSpace(typeFilter) != "" {
		params.Type = &typeFilter
	}
	if strings.TrimSpace(sinceFlag) != "" {
		params.Since = &sinceFlag
	}
	if limit > 0 {
		params.Limit = &limit
	}
	resp, err := client.GetV0EventsWithResponse(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	if err := eventsListError(resp.StatusCode(), resp.Body); err != nil {
		return nil, err
	}
	if resp.JSON200 == nil || resp.JSON200.Items == nil {
		return []cliWireTaggedEvent{}, nil
	}
	items := make([]cliWireTaggedEvent, 0, len(*resp.JSON200.Items))
	for _, item := range *resp.JSON200.Items {
		wire, err := supervisorWireEventFromTyped(item)
		if err != nil {
			return nil, fmt.Errorf("decoding supervisor event list item: %w", err)
		}
		items = append(items, wire)
	}
	return items, nil
}

// fetchSupervisorHeadCursor asks the supervisor for its current head
// cursor. The cursor is composite: `{city: max_seq, ...}` — one seq per
// city. To compute it correctly we need at least one event per city, so
// fetching with Limit=1 would be wrong (it would only yield the single
// most recent event, dropping every other city from the cursor).
//
// Until the supervisor exposes a dedicated head-cursor endpoint, we
// fetch events with a modest tail limit and let supervisorCursorFor
// extract per-city maxima. The tail bound keeps the bootstrap cheap on
// long-running supervisors without losing the per-city cursor coverage
// needed for reconnects. Callers that cannot tolerate missing a city
// that has been quiet for the tail window should rely on the composite
// cursor's forward-only semantics — the supervisor stream will replay
// that city's events from seq 0 on a reconnect.
const supervisorHeadCursorLimit = 256

func fetchSupervisorHeadCursor(ctx context.Context, client *genclient.ClientWithResponses) (string, error) {
	items, err := fetchSupervisorEventsWithLimit(ctx, client, "", "", supervisorHeadCursorLimit)
	if err != nil {
		return "", err
	}
	return supervisorCursorFor(items), nil
}

// eventsListError converts a non-2xx events response into a typed
// eventsAPIError. It reads the problem+json body directly from the raw
// response bytes rather than a generated per-status field: the events ops
// enumerate their error statuses (no catch-all `default` response), so the
// populated field varies by status, but the body is always an ErrorModel.
func eventsListError(statusCode int, body []byte) error {
	if statusCode >= 200 && statusCode < 300 {
		return nil
	}

	err := &eventsAPIError{statusCode: statusCode}
	var problem genclient.ErrorModel
	if len(body) > 0 && json.Unmarshal(body, &problem) == nil {
		if problem.Detail != nil {
			err.detail = strings.TrimSpace(*problem.Detail)
		}
		if problem.Title != nil {
			err.title = strings.TrimSpace(*problem.Title)
		}
	}
	return err
}

func printJSONLines(items any, stdout, stderr io.Writer) int {
	switch typed := items.(type) {
	case []cliWireEvent:
		for _, item := range typed {
			if err := writeJSONLValue(stdout, item); err != nil {
				fmt.Fprintf(stderr, "gc events: marshal: %v\n", err) //nolint:errcheck
				return 1
			}
		}
	case []cliWireTaggedEvent:
		for _, item := range typed {
			if err := writeJSONLValue(stdout, item); err != nil {
				fmt.Fprintf(stderr, "gc events: marshal: %v\n", err) //nolint:errcheck
				return 1
			}
		}
	case []genclient.EventStreamEnvelope:
		for _, item := range typed {
			if err := writeJSONLValue(stdout, item); err != nil {
				fmt.Fprintf(stderr, "gc events: marshal: %v\n", err) //nolint:errcheck
				return 1
			}
		}
	case []genclient.TaggedEventStreamEnvelope:
		for _, item := range typed {
			if err := writeJSONLValue(stdout, item); err != nil {
				fmt.Fprintf(stderr, "gc events: marshal: %v\n", err) //nolint:errcheck
				return 1
			}
		}
	default:
		if err := writeJSONLValue(stdout, typed); err != nil {
			fmt.Fprintf(stderr, "gc events: marshal: %v\n", err) //nolint:errcheck
			return 1
		}
	}
	return 0
}

func writeJSONLValue(stdout io.Writer, value any) error {
	data, err := json.Marshal(withDefaultSuccessOK(value))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, string(data))
	return err
}

func filterCityEvents(items []cliWireEvent, afterSeq uint64, typeFilter string, payloadMatch map[string][]string) []cliWireEvent {
	if len(items) == 0 {
		return []cliWireEvent{}
	}
	out := make([]cliWireEvent, 0, len(items))
	for _, item := range items {
		if uint64(item.Seq) <= afterSeq {
			continue
		}
		if typeFilter != "" && item.Type != typeFilter {
			continue
		}
		if !matchPayload(item.Payload, payloadMatch) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func filterSupervisorEvents(items []cliWireTaggedEvent, typeFilter string, payloadMatch map[string][]string) []cliWireTaggedEvent {
	if len(items) == 0 {
		return []cliWireTaggedEvent{}
	}
	out := make([]cliWireTaggedEvent, 0, len(items))
	for _, item := range items {
		if typeFilter != "" && item.Type != typeFilter {
			continue
		}
		if !matchPayload(item.Payload, payloadMatch) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func filterSupervisorEventsAfterCursor(items []cliWireTaggedEvent, cursor, typeFilter string, payloadMatch map[string][]string) []cliWireTaggedEvent {
	cursors := events.ParseCursor(cursor)
	out := make([]cliWireTaggedEvent, 0, len(items))
	for _, item := range items {
		if uint64(item.Seq) <= cursors[item.City] {
			continue
		}
		if typeFilter != "" && item.Type != typeFilter {
			continue
		}
		if !matchPayload(item.Payload, payloadMatch) {
			continue
		}
		out = append(out, item)
	}
	return out
}

// Reconnect backoff schedule for --follow streams. Short enough to
// resume quickly after a supervisor restart, capped so repeated
// failures do not DOS the server from many clients at once. The
// schedule resets after a stream session that delivered at least
// one frame.
const (
	streamReconnectInitial = 1 * time.Second
	streamReconnectMax     = 30 * time.Second
)

// streamResetFrame is the SSE event name of the frame an event stream sends
// when it cannot resume after the requested cursor and resumes elsewhere.
const streamResetFrame = "stream_reset"

// streamReconnectBackoff returns the next delay given the current
// attempt count (0 = first retry). Doubles up to streamReconnectMax.
func streamReconnectBackoff(attempt int) time.Duration {
	d := streamReconnectInitial
	for i := 0; i < attempt; i++ {
		d *= 2
		if d >= streamReconnectMax {
			return streamReconnectMax
		}
	}
	return d
}

// streamRetry is the decision for a non-200 SSE response: whether to reconnect,
// an explicit backoff floor from a Retry-After header, and whether the failure
// was a credential rejection (401) that a re-auth could recover.
type streamRetry struct {
	reconnect bool          // retry the connection (a transient server condition)
	delay     time.Duration // Retry-After floor; 0 => use the caller's exponential backoff
	reauth    bool          // 401 — the presented credential was rejected
}

// classifyStreamStatus maps a non-200 SSE status to a retry decision, shared by
// the city and supervisor streams so both react identically. 429 (rate limited)
// and 503 (server priming/unavailable) are transient → reconnect, honoring a
// Retry-After header. 401 is a credential rejection → reauth (recoverable only
// with a fresh credential, which the remote-events path supplies). 403/404/421
// and any other status are permanent → no reconnect.
func classifyStreamStatus(statusCode int, retryAfter string) streamRetry {
	switch statusCode {
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return streamRetry{reconnect: true, delay: parseRetryAfter(retryAfter)}
	case http.StatusUnauthorized:
		return streamRetry{reauth: true}
	default:
		return streamRetry{}
	}
}

// parseRetryAfter parses a Retry-After header value. Only the delta-seconds form
// is honored (an HTTP-date is over-precise for a client backoff and is ignored);
// the result is bounded so a hostile server cannot pin a client offline.
func parseRetryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	secs, err := strconv.Atoi(v)
	if err != nil || secs < 0 {
		return 0
	}
	d := time.Duration(secs) * time.Second
	if maxDelay := streamReconnectMax * 4; d > maxDelay {
		d = maxDelay
	}
	return d
}

// waitForReconnectDelay sleeps for delay honoring ctx cancellation. It returns
// false when ctx was canceled during the wait (the caller should stop). A zero
// delay returns true immediately, leaving the caller's own backoff to apply.
func waitForReconnectDelay(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(delay):
		return true
	}
}

// handleStreamNon200 decides what a non-200 SSE response means for a follow/
// watch stream, shared by the city and supervisor streams. A transient status
// (429/503) reconnects after any Retry-After floor; a 401 is a terminal
// credential rejection on this (unauthenticated) local path — the remote-events
// path re-invokes the credential command instead; anything else prints the
// server's error. --watch (stopAfterMatch) never reconnects: it is bounded by
// its own timeout and exits on any setup failure, matching the connect-failed
// path. Returns (exitCode, reconnect).
func handleStreamNon200(ctx context.Context, resp *http.Response, stopAfterMatch bool, stderr io.Writer) (int, bool) {
	class := classifyStreamStatus(resp.StatusCode, resp.Header.Get("Retry-After"))
	if class.reauth {
		resp.Body.Close()                                                                            //nolint:errcheck
		fmt.Fprintln(stderr, "gc events: unauthorized (401); the presented credential was rejected") //nolint:errcheck
		return 1, false
	}
	if class.reconnect && !stopAfterMatch {
		resp.Body.Close()                                                                    //nolint:errcheck
		fmt.Fprintf(stderr, "gc events: transient HTTP %d, reconnecting\n", resp.StatusCode) //nolint:errcheck
		if !waitForReconnectDelay(ctx, class.delay) {
			return 0, false
		}
		return 0, true
	}
	return printStreamError(resp, stderr), false
}

func streamCityEvents(ctx context.Context, client *genclient.ClientWithResponses, cityName string, afterSeq uint64, typeFilter string, payloadMatch map[string][]string, stopAfterMatch bool, stdout, stderr io.Writer) int {
	resumeSeq := afterSeq
	attempt := 0
	for {
		exitCode, newSeq, reconnect := streamCityEventsOnce(ctx, client, cityName, resumeSeq, typeFilter, payloadMatch, stopAfterMatch, stdout, stderr)
		if !reconnect {
			return exitCode
		}
		// Delivered a frame or reset this session? Adopt its cursor (a
		// stream_reset can lower it) and reset backoff so a long-lived
		// connection that finally drops retries quickly, not at max.
		if newSeq != resumeSeq {
			resumeSeq = newSeq
			attempt = 0
		}
		// Clean EOF in follow mode → reconnect with the latest seq,
		// backing off exponentially so we don't DOS a down supervisor.
		delay := streamReconnectBackoff(attempt)
		attempt++
		select {
		case <-ctx.Done():
			return 0
		case <-time.After(delay):
		}
	}
}

// streamCityEventsOnce runs one connection lifetime of the city events
// stream. Returns (exitCode, lastSeenSeq, reconnect). When reconnect is
// true, the caller should retry with lastSeenSeq. reconnect is true only
// when stopAfterMatch is false and the stream ended cleanly (EOF).
func streamCityEventsOnce(ctx context.Context, client *genclient.ClientWithResponses, cityName string, afterSeq uint64, typeFilter string, payloadMatch map[string][]string, stopAfterMatch bool, stdout, stderr io.Writer) (int, uint64, bool) {
	after := strconv.FormatUint(afterSeq, 10)
	resp, err := client.StreamEvents(ctx, cityName, &genclient.StreamEventsParams{AfterSeq: &after})
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return 0, afterSeq, false
		}
		// In follow mode, a transient setup failure (supervisor restart,
		// brief network blip) should loop through the outer backoff
		// rather than exiting status=1. --watch is bounded by its own
		// timeout so stopAfterMatch=true still exits on setup failure.
		if !stopAfterMatch {
			fmt.Fprintf(stderr, "gc events: connect failed, retrying: %v\n", err) //nolint:errcheck
			return 0, afterSeq, true
		}
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1, afterSeq, false
	}
	if resp.StatusCode != http.StatusOK {
		exit, reconnect := handleStreamNon200(ctx, resp, stopAfterMatch, stderr)
		return exit, afterSeq, reconnect
	}
	defer resp.Body.Close() //nolint:errcheck

	lastSeq := afterSeq
	decoder := newSSEDecoder(resp.Body)
	for {
		frame, err := decoder.Next()
		if err != nil {
			if ctx.Err() == context.DeadlineExceeded {
				return 0, lastSeq, false
			}
			if errors.Is(err, io.EOF) {
				if stopAfterMatch {
					fmt.Fprintln(stderr, "gc events: stream ended before a matching event arrived") //nolint:errcheck
					return 1, lastSeq, false
				}
				// Follow mode: reconnect with lastSeq.
				return 0, lastSeq, true
			}
			fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
			return 1, lastSeq, false
		}
		if frame.Event == "heartbeat" || strings.TrimSpace(frame.Data) == "" {
			continue
		}
		if frame.Event == streamResetFrame {
			var reset genclient.EventStreamResetEvent
			if err := json.Unmarshal([]byte(frame.Data), &reset); err != nil {
				fmt.Fprintf(stderr, "gc events: decode stream reset: %v\n", err) //nolint:errcheck
				return 1, lastSeq, false
			}
			// The server's resume position replaces the cursor even
			// when lower: the city's event log was recreated.
			lastSeq = uint64(reset.ResumeSeq)
			fmt.Fprintf(stderr, "gc events: stream reset (%s): requested after %d, head %d; resuming after %d\n", //nolint:errcheck
				reset.Reason, reset.RequestedSeq, reset.HeadSeq, reset.ResumeSeq)
			continue
		}
		if frame.Event != "" && frame.Event != "event" {
			continue
		}

		var envelope genclient.EventStreamEnvelope
		if err := json.Unmarshal([]byte(frame.Data), &envelope); err != nil {
			fmt.Fprintf(stderr, "gc events: decode: %v\n", err) //nolint:errcheck
			return 1, lastSeq, false
		}
		if envelope.Seq > 0 && uint64(envelope.Seq) > lastSeq {
			lastSeq = uint64(envelope.Seq)
		}
		if typeFilter != "" && envelope.Type != typeFilter {
			continue
		}
		if !matchPayload(envelope.Payload, payloadMatch) {
			continue
		}
		if err := writeJSONLValue(stdout, envelope); err != nil {
			fmt.Fprintf(stderr, "gc events: marshal: %v\n", err) //nolint:errcheck
			return 1, lastSeq, false
		}
		if stopAfterMatch {
			return 0, lastSeq, false
		}
	}
}

func streamSupervisorEvents(ctx context.Context, client *genclient.ClientWithResponses, afterCursor, typeFilter string, payloadMatch map[string][]string, stopAfterMatch bool, stdout, stderr io.Writer) int {
	cursor := afterCursor
	attempt := 0
	for {
		exitCode, newCursor, reconnect := streamSupervisorEventsOnce(ctx, client, cursor, typeFilter, payloadMatch, stopAfterMatch, stdout, stderr)
		if !reconnect {
			return exitCode
		}
		// Reset backoff when we advanced the cursor this session.
		if newCursor != "" && newCursor != cursor {
			cursor = newCursor
			attempt = 0
		}
		delay := streamReconnectBackoff(attempt)
		attempt++
		select {
		case <-ctx.Done():
			return 0
		case <-time.After(delay):
		}
	}
}

func streamSupervisorEventsOnce(ctx context.Context, client *genclient.ClientWithResponses, afterCursor, typeFilter string, payloadMatch map[string][]string, stopAfterMatch bool, stdout, stderr io.Writer) (int, string, bool) {
	params := &genclient.StreamSupervisorEventsParams{}
	if strings.TrimSpace(afterCursor) != "" {
		params.AfterCursor = &afterCursor
	}
	resp, err := client.StreamSupervisorEvents(ctx, params)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return 0, afterCursor, false
		}
		// Follow mode: transient connect failures loop through the
		// outer backoff. --watch (stopAfterMatch=true) is bounded by
		// its own timeout and still exits on setup failure.
		if !stopAfterMatch {
			fmt.Fprintf(stderr, "gc events: connect failed, retrying: %v\n", err) //nolint:errcheck
			return 0, afterCursor, true
		}
		fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
		return 1, afterCursor, false
	}
	if resp.StatusCode != http.StatusOK {
		exit, reconnect := handleStreamNon200(ctx, resp, stopAfterMatch, stderr)
		return exit, afterCursor, reconnect
	}
	defer resp.Body.Close() //nolint:errcheck

	lastCursor := afterCursor
	cursors := events.ParseCursor(lastCursor)
	decoder := newSSEDecoder(resp.Body)
	for {
		frame, err := decoder.Next()
		if err != nil {
			if ctx.Err() == context.DeadlineExceeded {
				return 0, lastCursor, false
			}
			if errors.Is(err, io.EOF) {
				if stopAfterMatch {
					fmt.Fprintln(stderr, "gc events: stream ended before a matching event arrived") //nolint:errcheck
					return 1, lastCursor, false
				}
				return 0, lastCursor, true
			}
			fmt.Fprintf(stderr, "gc events: %v\n", err) //nolint:errcheck
			return 1, lastCursor, false
		}
		if frame.Event == "heartbeat" || strings.TrimSpace(frame.Data) == "" {
			// Reconnect SSE ID carries composite cursor updates, preserved via frame.ID.
			if strings.TrimSpace(frame.ID) != "" {
				lastCursor = frame.ID
				cursors = events.ParseCursor(lastCursor)
			}
			continue
		}
		if frame.Event == streamResetFrame {
			var reset genclient.TaggedEventStreamResetEvent
			if err := json.Unmarshal([]byte(frame.Data), &reset); err != nil {
				fmt.Fprintf(stderr, "gc events: decode stream reset: %v\n", err) //nolint:errcheck
				return 1, lastCursor, false
			}
			// The frame's composite id carries the city's resume
			// position, lower than before: its event log was recreated.
			if strings.TrimSpace(frame.ID) != "" {
				cursors = events.ParseCursor(frame.ID)
			} else {
				if cursors == nil {
					cursors = map[string]uint64{}
				}
				cursors[reset.City] = uint64(reset.ResumeSeq)
			}
			lastCursor = events.FormatCursor(cursors)
			fmt.Fprintf(stderr, "gc events: stream reset for city %s (%s): requested after %d, head %d; resuming after %d\n", //nolint:errcheck
				reset.City, reset.Reason, reset.RequestedSeq, reset.HeadSeq, reset.ResumeSeq)
			continue
		}
		if frame.Event != "" && frame.Event != "tagged_event" {
			continue
		}

		var envelope genclient.TaggedEventStreamEnvelope
		if err := json.Unmarshal([]byte(frame.Data), &envelope); err != nil {
			fmt.Fprintf(stderr, "gc events: decode: %v\n", err) //nolint:errcheck
			return 1, lastCursor, false
		}
		// Track per-city seq in the composite cursor so reconnects resume
		// exactly where we left off.
		if envelope.City != "" && envelope.Seq > 0 {
			if cursors == nil {
				cursors = map[string]uint64{}
			}
			if uint64(envelope.Seq) > cursors[envelope.City] {
				cursors[envelope.City] = uint64(envelope.Seq)
			}
			lastCursor = events.FormatCursor(cursors)
		}
		if typeFilter != "" && envelope.Type != typeFilter {
			continue
		}
		if !matchPayload(envelope.Payload, payloadMatch) {
			continue
		}
		if err := writeJSONLValue(stdout, envelope); err != nil {
			fmt.Fprintf(stderr, "gc events: marshal: %v\n", err) //nolint:errcheck
			return 1, lastCursor, false
		}
		if stopAfterMatch {
			return 0, lastCursor, false
		}
	}
}

func printStreamError(resp *http.Response, stderr io.Writer) int {
	defer resp.Body.Close() //nolint:errcheck
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		fmt.Fprintf(stderr, "gc events: HTTP %d\n", resp.StatusCode) //nolint:errcheck
		return 1
	}
	if strings.Contains(resp.Header.Get("Content-Type"), "json") {
		var problem genclient.ErrorModel
		if err := json.Unmarshal(body, &problem); err == nil {
			if problem.Detail != nil && strings.TrimSpace(*problem.Detail) != "" {
				fmt.Fprintf(stderr, "gc events: %s\n", strings.TrimSpace(*problem.Detail)) //nolint:errcheck
				return 1
			}
		}
	}
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	fmt.Fprintf(stderr, "gc events: %s\n", msg) //nolint:errcheck
	return 1
}

type sseFrame struct {
	Data  string
	Event string
	ID    string
}

type sseDecoder struct {
	scanner *bufio.Scanner
}

func newSSEDecoder(r io.Reader) *sseDecoder {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	return &sseDecoder{scanner: scanner}
}

func (d *sseDecoder) Next() (sseFrame, error) {
	var frame sseFrame
	var sawField bool

	for d.scanner.Scan() {
		line := d.scanner.Text()
		if line == "" {
			if sawField {
				return frame, nil
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}

		field, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			frame.Event = value
			sawField = true
		case "id":
			frame.ID = value
			sawField = true
		case "data":
			if frame.Data != "" {
				frame.Data += "\n"
			}
			frame.Data += value
			sawField = true
		}
	}

	if err := d.scanner.Err(); err != nil {
		return sseFrame{}, err
	}
	if sawField {
		return frame, nil
	}
	return sseFrame{}, io.EOF
}

func supervisorCursorFor(items []cliWireTaggedEvent) string {
	if len(items) == 0 {
		return ""
	}
	cursors := make(map[string]uint64, len(items))
	for _, item := range items {
		if uint64(item.Seq) > cursors[item.City] {
			cursors[item.City] = uint64(item.Seq)
		}
	}
	return events.FormatCursor(cursors)
}

// cityEnvelopesFor wraps list-endpoint WireEvents into stream-shape
// envelopes so `gc events --list` and `gc events --follow` produce
// identical JSONL output. The only structural difference between the
// two shapes is the optional Workflow projection that the stream
// attaches to bead events; list results omit it.
func cityEnvelopesFor(items []cliWireEvent) []cliEventEnvelope {
	out := make([]cliEventEnvelope, 0, len(items))
	return append(out, items...)
}

// taggedEnvelopesFor is the supervisor-scope analog of cityEnvelopesFor,
// preserving the City tag for the aggregated events stream.
func taggedEnvelopesFor(items []cliWireTaggedEvent) []cliTaggedEventEnvelope {
	out := make([]cliTaggedEventEnvelope, 0, len(items))
	return append(out, items...)
}

func matchPayload(payload any, payloadMatch map[string][]string) bool {
	if len(payloadMatch) == 0 {
		return true
	}
	if payload == nil {
		return false
	}

	switch typed := payload.(type) {
	case json.RawMessage:
		var obj map[string]any
		if err := json.Unmarshal(typed, &obj); err != nil {
			return false
		}
		return matchPayloadObject(obj, payloadMatch)
	case map[string]any:
		return matchPayloadObject(typed, payloadMatch)
	default:
		data, err := json.Marshal(typed)
		if err != nil {
			return false
		}
		var obj map[string]any
		if err := json.Unmarshal(data, &obj); err != nil {
			return false
		}
		return matchPayloadObject(obj, payloadMatch)
	}
}

func matchPayloadObject(obj map[string]any, payloadMatch map[string][]string) bool {
	for key, wants := range payloadMatch {
		value, ok := lookupPayloadKey(obj, key)
		if !ok {
			return false
		}
		got := payloadValueString(value)
		matched := false
		for _, want := range wants {
			if got == want {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// lookupPayloadKey resolves a key against a payload object, supporting
// dotted paths into nested map[string]any values. A flat key like "type"
// looks up at the top level; "bead.issue_type" walks obj["bead"]["issue_type"].
//
// This allows --payload-match to filter nested event payloads such as
// bead.closed (where the actually-filterable fields live under
// payload.bead.*). At each object level, an exact match for the remaining
// key wins before walking another segment, so literal dotted keys such as
// "gc.root_bead_id" under bead.metadata remain filterable.
//
// Returns (value, true) if the path resolves; (nil, false) if any segment
// is missing or an intermediate value is not an object.
func lookupPayloadKey(obj map[string]any, key string) (any, bool) {
	if value, ok := obj[key]; ok {
		return value, true
	}
	if !strings.Contains(key, ".") {
		return nil, false
	}
	parts := strings.Split(key, ".")
	current := obj
	for i, part := range parts {
		remaining := strings.Join(parts[i:], ".")
		if value, ok := current[remaining]; ok {
			return value, true
		}
		value, ok := current[part]
		if !ok {
			return nil, false
		}
		if i == len(parts)-1 {
			return value, true
		}
		next, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		current = next
	}
	return nil, false
}

func payloadValueString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		if typed == float64(int64(typed)) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	case nil:
		return "null"
	default:
		data, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprint(typed)
		}
		return string(data)
	}
}

func parsePayloadMatch(args []string) (map[string][]string, error) {
	if len(args) == 0 {
		return nil, nil
	}
	m := make(map[string][]string, len(args))
	for _, arg := range args {
		i := strings.IndexByte(arg, '=')
		if i < 1 {
			return nil, fmt.Errorf("invalid --payload-match %q: expected key=value", arg)
		}
		key, value := arg[:i], arg[i+1:]
		m[key] = append(m[key], value)
	}
	return m, nil
}
