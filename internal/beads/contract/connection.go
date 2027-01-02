// Package contract owns canonical beads/Dolt config and connection resolution.
package contract

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/pidutil"
)

// ManagedCityHostEnv lets deployments override the host used to reach a
// managed-city Dolt server. Default is loopback; containerised callers
// (MCP servers, proxies on Docker Desktop) set this to e.g.
// "host.docker.internal" because 127.0.0.1 inside the container is the
// container's own loopback, not the Dolt-hosting machine.
//
// Name matches gc's existing GC_DOLT_HOST convention; the bd-side env
// (BEADS_DOLT_SERVER_HOST) is already derived from GC_DOLT_HOST by
// cmd/gc/bd_env.go#mirrorBeadsDoltEnv, so a single env var serves both
// the gc-internal direct connection (this helper) and bd subprocesses.
// Ambient GC_DOLT_HOST redirects managed-city targets too; unset it when
// default managed loopback behavior is desired.
const ManagedCityHostEnv = "GC_DOLT_HOST"

// managedCityHost returns the host to use for managed-city Dolt
// connections. Honors GC_DOLT_HOST as an override so containerised
// callers can redirect away from loopback.
func managedCityHost() string {
	if host := strings.TrimSpace(os.Getenv(ManagedCityHostEnv)); host != "" {
		return host
	}
	return "127.0.0.1"
}

// DoltHostIsLocal reports whether host names the caller's local network
// namespace for managed Dolt process ownership decisions.
func DoltHostIsLocal(host string) bool {
	host = strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if host == "" || host == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return addr.IsLoopback() || addr.IsUnspecified()
}

func managedCityHostRequiresLocalPID(host string) bool {
	// Non-local host aliases can point at a host namespace whose PIDs are not
	// meaningful to this process, so those deployments rely on port reachability.
	return DoltHostIsLocal(host)
}

// DefaultDoltDatabase is the database a scope's Dolt target names when its
// .beads/metadata.json pins none: bd's own default.
const DefaultDoltDatabase = "beads"

// DoltConnectionTarget is the resolved connection info for a beads scope.
type DoltConnectionTarget struct {
	Host string
	Port string
	// Socket is a Unix-domain socket path. It is mutually exclusive with Host/Port.
	Socket   string
	Database string
	User     string
	// DoltMode records the beads storage mode. proxied-server targets are
	// intentionally returned without a direct host/port because beads owns
	// the proxy and child Dolt lifecycle.
	DoltMode       string
	EndpointOrigin EndpointOrigin
	EndpointStatus EndpointStatus
	External       bool
}

// ScopeConfigResolutionKind describes how a scope config was resolved.
type ScopeConfigResolutionKind string

// Scope config resolution kinds.
const (
	ScopeConfigMissing       ScopeConfigResolutionKind = "missing"
	ScopeConfigLegacyMinimal ScopeConfigResolutionKind = "legacy_minimal"
	ScopeConfigAuthoritative ScopeConfigResolutionKind = "authoritative"
)

// ScopeConfigResolution reports the authoritative-state resolution for a scope.
type ScopeConfigResolution struct {
	Kind  ScopeConfigResolutionKind
	State ConfigState
}

// InvalidCanonicalConfigError reports invalid canonical scope config.
type InvalidCanonicalConfigError struct {
	Path string
	Err  error
}

// ErrManagedRuntimeUnavailable reports that canonical config expects managed
// Dolt runtime state, but no live runtime state could be resolved.
var ErrManagedRuntimeUnavailable = errors.New("dolt runtime state unavailable")

// IsManagedRuntimeUnavailable reports whether err indicates missing or stale
// managed Dolt runtime state.
func IsManagedRuntimeUnavailable(err error) bool {
	return errors.Is(err, ErrManagedRuntimeUnavailable)
}

func (e *InvalidCanonicalConfigError) Error() string {
	return fmt.Sprintf("invalid canonical endpoint state in %s: %v", e.Path, e.Err)
}

func (e *InvalidCanonicalConfigError) Unwrap() error {
	return e.Err
}

// ResolveDoltConnectionTarget returns the effective Dolt target for a scope.
func ResolveDoltConnectionTarget(fs fsys.FS, cityRoot, scopeRoot string) (DoltConnectionTarget, error) {
	return resolveDoltConnectionTarget(fs, cityRoot, scopeRoot, contractPortReachable)
}

func resolveDoltConnectionTarget(
	fs fsys.FS,
	cityRoot,
	scopeRoot string,
	portReachable func(host, port string) bool,
) (DoltConnectionTarget, error) {
	cfgPath := filepath.Join(scopeRoot, ".beads", "config.yaml")
	cfg, ok, err := ReadConfigState(fs, cfgPath)
	if err != nil {
		return DoltConnectionTarget{}, err
	}
	if ok {
		if err := ValidateCanonicalConfigState(fs, cityRoot, scopeRoot, cfg); err != nil {
			return DoltConnectionTarget{}, err
		}
	} else {
		cfg = ConfigState{}
	}
	// Whether the scope's own config.yaml literally carries gc's
	// `gc.endpoint_origin: managed_city` marker, read before
	// deriveLegacyConnectionConfig synthesizes an origin for a bd-shaped config
	// that has none. Only gc writes that key, and gc never writes it into a
	// scope bd owns — so it is the discriminator the bd-owned fallbacks below
	// need. See the EndpointOriginManagedCity arm below.
	gcCanonicalManagedCity := ok && cfg.EndpointOrigin == EndpointOriginManagedCity
	// The same discriminator for a rig. gc writes `gc.endpoint_origin:
	// inherited_city` only into a rig whose endpoint it resolves from the city
	// it manages; a rig bd owns keeps bd's own config.yaml. See
	// resolveInheritedCityConnectionTarget for what it decides.
	gcCanonicalInheritedRig := ok && cfg.EndpointOrigin == EndpointOriginInheritedCity
	cfg = deriveLegacyConnectionConfig(fs, cityRoot, scopeRoot, cfg)
	if err := ValidateConnectionConfigState(fs, cityRoot, scopeRoot, cfg); err != nil {
		return DoltConnectionTarget{}, err
	}

	target := DoltConnectionTarget{
		EndpointOrigin: cfg.EndpointOrigin,
		EndpointStatus: cfg.EndpointStatus,
		Database:       DefaultDoltDatabase,
		User:           strings.TrimSpace(cfg.DoltUser),
	}
	if db, ok, err := ReadDoltDatabase(fs, filepath.Join(scopeRoot, ".beads", "metadata.json")); err != nil {
		return DoltConnectionTarget{}, err
	} else if ok && strings.TrimSpace(db) != "" {
		target.Database = strings.TrimSpace(db)
	}
	mode, err := authoritativeScopeDoltMode(fs, scopeRoot, cfg.DoltMode)
	if err != nil {
		return DoltConnectionTarget{}, err
	}
	target.DoltMode = mode
	// Beads persists externally-owned proxied upstreams in its provider
	// sidecar. This authority applies to city and inherited rig scopes alike;
	// do not force inherited scopes through the city's managed runtime path.
	if strings.EqualFold(target.DoltMode, "proxied-server") {
		if sidecar, ok, err := readProxiedClientInfo(fs, filepath.Join(scopeRoot, ".beads", "proxied_server_client_info.json")); err != nil {
			return DoltConnectionTarget{}, err
		} else if ok {
			target.Host, target.Port, target.Socket, target.User = sidecar.External.Host, strconv.Itoa(sidecar.External.Port), sidecar.External.Socket, sidecar.External.User
			target.External = true
			target.EndpointStatus = EndpointStatusVerified
			if sameScope(scopeRoot, cityRoot) {
				target.EndpointOrigin = EndpointOriginCityCanonical
			} else {
				target.EndpointOrigin = EndpointOriginExplicit
			}
			return target, nil
		}
	}

	switch cfg.EndpointOrigin {
	case EndpointOriginManagedCity:
		if strings.EqualFold(strings.TrimSpace(target.DoltMode), "proxied-server") {
			if strings.TrimSpace(cfg.DoltSocket) != "" || strings.TrimSpace(cfg.DoltHost) != "" || strings.TrimSpace(cfg.DoltPort) != "" {
				return populateExternalTarget(target, cfg)
			}
			return target, nil
		}
		port, err := readManagedRuntimePort(fs, cityRoot, portReachable)
		if err != nil {
			// No runtime state of gc's own. A scope whose store bd owns never
			// has one: bd records the server it started, or the upstream it was
			// pointed at, in the scope itself. Reading those records is the
			// difference between the documented direct topologies working and
			// every command on them reporting the store as down.
			//
			// Only for a scope gc did not claim, though. The discriminator the
			// fallbacks rest on is "a live .beads/dolt-server.pid beside a
			// reachable .beads/dolt-server.port", and gc's own lifecycle writes
			// only the port — but a bd auto-started standalone server writes
			// exactly that pair, over the same .beads/dolt a GC-managed city
			// owns. That is the condition dolt_standalone_conflict.go exists to
			// reject: adopting it would have gc read and write through a process
			// the next `gc start` refuses to coexist with, and doctor bless it.
			// A gc-canonical managed_city scope keeps failing closed.
			if IsManagedRuntimeUnavailable(err) && !gcCanonicalManagedCity {
				if bdPort, ok := readProviderOwnedServerPort(fs, scopeRoot); ok {
					return localServerTarget(target, bdPort), nil
				}
				if resolved, ok, bindErr := bdExternalBindingTarget(fs, cityRoot, scopeRoot, target); bindErr != nil {
					return DoltConnectionTarget{}, bindErr
				} else if ok {
					return resolved, nil
				}
			}
			return DoltConnectionTarget{}, err
		}
		target.Host = managedCityHost()
		target.Port = port
		return target, nil
	case EndpointOriginCityCanonical, EndpointOriginExplicit:
		return populateExternalTarget(target, cfg)
	case EndpointOriginInheritedCity:
		return resolveInheritedCityConnectionTarget(
			fs,
			cityRoot,
			scopeRoot,
			target,
			cfg,
			gcCanonicalInheritedRig,
			portReachable,
		)
	default:
		return DoltConnectionTarget{}, fmt.Errorf("unsupported endpoint origin %q for %s", cfg.EndpointOrigin, cfgPath)
	}
}

type proxiedClientInfo struct {
	External *struct {
		Host   string `json:"host"`
		Port   int    `json:"port"`
		Socket string `json:"socket"`
		User   string `json:"user"`
	} `json:"external"`
}

func readProxiedClientInfo(fs fsys.FS, path string) (proxiedClientInfo, bool, error) {
	b, err := fs.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return proxiedClientInfo{}, false, nil
		}
		return proxiedClientInfo{}, false, err
	}
	var info proxiedClientInfo
	if err := json.Unmarshal(b, &info); err != nil {
		return proxiedClientInfo{}, false, fmt.Errorf("read proxied client info: %w", err)
	}
	if info.External == nil {
		// Managed-local proxied scopes persist the same sidecar with only
		// proxy lifecycle fields. The absence of an external block is valid and
		// means Beads owns the upstream locally.
		return proxiedClientInfo{}, false, nil
	}
	e := info.External
	if strings.TrimSpace(e.Socket) != "" {
		if e.Host != "" || e.Port != 0 || !filepath.IsAbs(e.Socket) {
			return proxiedClientInfo{}, false, fmt.Errorf("invalid proxied client info socket target")
		}
	} else if e.Host == "" || e.Port < 1 || e.Port > 65535 {
		return proxiedClientInfo{}, false, fmt.Errorf("invalid proxied client info host/port target")
	}
	return proxiedClientInfo{External: e}, true, nil
}

// ValidateCanonicalConfigState validates canonical scope config invariants.
func ValidateCanonicalConfigState(fs fsys.FS, cityRoot, scopeRoot string, cfg ConfigState) error {
	if err := ValidateConnectionConfigState(fs, cityRoot, scopeRoot, cfg); err != nil {
		return err
	}

	if sameScope(scopeRoot, cityRoot) {
		switch cfg.EndpointOrigin {
		case "":
			return nil
		case EndpointOriginCityCanonical:
			if strings.TrimSpace(cfg.DoltSocket) != "" {
				return validateSocketTarget(cfg.DoltSocket, cfg.DoltHost, cfg.DoltPort)
			}
			if strings.TrimSpace(cfg.DoltHost) == "" || strings.TrimSpace(cfg.DoltPort) == "" {
				return fmt.Errorf("canonical %s config requires both dolt.host and dolt.port", cfg.EndpointOrigin)
			}
		}
		return nil
	}

	switch cfg.EndpointOrigin {
	case "":
		return nil
	case EndpointOriginExplicit:
		if strings.TrimSpace(cfg.DoltSocket) != "" {
			return validateSocketTarget(cfg.DoltSocket, cfg.DoltHost, cfg.DoltPort)
		}
		if strings.TrimSpace(cfg.DoltHost) == "" || strings.TrimSpace(cfg.DoltPort) == "" {
			return fmt.Errorf("canonical explicit rig config requires both dolt.host and dolt.port")
		}
	case EndpointOriginInheritedCity:
		cityResolved, err := ResolveScopeConfigState(fs, cityRoot, cityRoot, "")
		if err != nil {
			return err
		}
		if cityResolved.Kind != ScopeConfigAuthoritative {
			return nil
		}
		cityState := cityResolved.State
		switch cityState.EndpointOrigin {
		case EndpointOriginManagedCity:
			if configTracksEndpoint(cfg) {
				return fmt.Errorf("inherited rig under managed city must not track dolt.host, dolt.port, or dolt.user")
			}
		case EndpointOriginCityCanonical:
			if strings.TrimSpace(cfg.DoltSocket) != "" || strings.TrimSpace(cityState.DoltSocket) != "" {
				if err := validateSocketTarget(cfg.DoltSocket, cfg.DoltHost, cfg.DoltPort); err != nil {
					return err
				}
				if strings.TrimSpace(cityState.DoltSocket) != strings.TrimSpace(cfg.DoltSocket) {
					return fmt.Errorf("canonical inherited rig config must mirror the city endpoint")
				}
				return nil
			}
			if strings.TrimSpace(cfg.DoltHost) == "" || strings.TrimSpace(cfg.DoltPort) == "" {
				return fmt.Errorf("canonical inherited rig config requires both dolt.host and dolt.port")
			}
			if !sameExternalEndpoint(cityState, cfg) {
				return fmt.Errorf("canonical inherited rig config must mirror the city endpoint")
			}
		default:
			return fmt.Errorf("invalid city endpoint origin %q for inherited rig config", cityState.EndpointOrigin)
		}
	}
	return nil
}

// authoritativeScopeDoltMode reports the Dolt mode a scope is actually in.
//
// metadata.json is the topology authority (D1): bd persists the mode only
// there, and it is the only file bd rewrites when a mode migration commits.
// config.yaml's dolt.mode is a legacy gc-owned mirror bd never updates, so it
// answers only for scopes whose metadata predates the field — reading it first
// shadows a migrated scope with its pre-migration mode, which sends a proxied
// scope down the managed-runtime path and fails on the dolt-state.json gc no
// longer publishes.
func authoritativeScopeDoltMode(fs fsys.FS, scopeRoot, configMode string) (string, error) {
	mode, ok, err := ReadDoltMode(fs, filepath.Join(scopeRoot, ".beads", "metadata.json"))
	if err != nil {
		return "", err
	}
	if ok && strings.TrimSpace(mode) != "" {
		return strings.TrimSpace(mode), nil
	}
	return strings.TrimSpace(configMode), nil
}

// ResolveAuthoritativeConfigState returns a normalized authoritative scope config when present.
func ResolveAuthoritativeConfigState(fs fsys.FS, cityRoot, scopeRoot, issuePrefix string) (ConfigState, bool, error) {
	existing, ok, err := ReadConfigState(fs, filepath.Join(scopeRoot, ".beads", "config.yaml"))
	if err != nil || !ok {
		return ConfigState{}, ok, err
	}
	existing.IssuePrefix = issuePrefix
	if err := ValidateCanonicalConfigState(fs, cityRoot, scopeRoot, existing); err != nil {
		return ConfigState{}, false, err
	}
	// The mode this scope is authoritatively in is metadata.json's answer, not
	// config.yaml's — same rule as ResolveDoltConnectionTarget. Without this,
	// the state gc canonicalises from is the pre-migration one, and every
	// canonical write would reinstate the stale `dolt.mode: server` a migrated
	// scope just had removed.
	if existing.DoltMode, err = authoritativeScopeDoltMode(fs, scopeRoot, existing.DoltMode); err != nil {
		return ConfigState{}, false, err
	}

	port := strings.TrimSpace(existing.DoltPort)
	rawHost := strings.TrimSpace(existing.DoltHost)
	host := canonicalExternalHost(existing.DoltHost, port)
	if sameScope(scopeRoot, cityRoot) {
		switch existing.EndpointOrigin {
		case EndpointOriginManagedCity:
			existing.EndpointStatus = EndpointStatusVerified
			existing.DoltHost = ""
			existing.DoltPort = ""
			existing.DoltUser = ""
			return existing, true, nil
		case EndpointOriginCityCanonical:
			existing.DoltHost = host
			existing.DoltPort = port
			if existing.EndpointStatus == "" {
				existing.EndpointStatus = EndpointStatusUnverified
			}
			return existing, true, nil
		case "":
			if host == "" && port == "" {
				return ConfigState{}, false, nil
			}
			existing.EndpointOrigin = EndpointOriginCityCanonical
			existing.EndpointStatus = EndpointStatusUnverified
			existing.DoltHost = host
			existing.DoltPort = port
			return existing, true, nil
		default:
			return ConfigState{}, false, nil
		}
	}

	switch existing.EndpointOrigin {
	case EndpointOriginExplicit:
		existing.DoltHost = host
		existing.DoltPort = port
		if existing.EndpointStatus == "" {
			existing.EndpointStatus = EndpointStatusUnverified
		}
		return existing, true, nil
	case EndpointOriginInheritedCity:
		cityResolved, err := ResolveScopeConfigState(fs, cityRoot, cityRoot, "")
		if err != nil {
			return ConfigState{}, false, err
		}
		if cityResolved.Kind == ScopeConfigAuthoritative {
			return inheritedAuthoritativeRigConfigState(issuePrefix, cityResolved.State), true, nil
		}
		existing.DoltHost = host
		existing.DoltPort = port
		if host == "" && port == "" {
			existing.DoltUser = ""
			if existing.EndpointStatus == "" {
				existing.EndpointStatus = EndpointStatusVerified
			}
			return existing, true, nil
		}
		if existing.EndpointStatus == "" {
			existing.EndpointStatus = EndpointStatusUnverified
		}
		return existing, true, nil
	case "":
		if rawHost == "" && port == "" {
			return ConfigState{}, false, nil
		}
		if rawHost == "" && port != "" {
			cityResolved, err := ResolveScopeConfigState(fs, cityRoot, cityRoot, "")
			if err != nil {
				return ConfigState{}, false, err
			}
			if cityResolved.Kind == ScopeConfigAuthoritative && cityResolved.State.EndpointOrigin == EndpointOriginCityCanonical {
				return ConfigState{}, false, nil
			}
			return ConfigState{IssuePrefix: issuePrefix, EndpointOrigin: EndpointOriginInheritedCity, EndpointStatus: EndpointStatusVerified}, true, nil
		}
		cityResolved, err := ResolveScopeConfigState(fs, cityRoot, cityRoot, "")
		if err != nil {
			return ConfigState{}, false, err
		}
		if cityResolved.Kind == ScopeConfigAuthoritative && cityResolved.State.EndpointOrigin == EndpointOriginCityCanonical && sameExternalEndpoint(cityResolved.State, existing) {
			return inheritedAuthoritativeRigConfigState(issuePrefix, cityResolved.State), true, nil
		}
		existing.EndpointOrigin = EndpointOriginExplicit
		existing.EndpointStatus = EndpointStatusUnverified
		existing.DoltHost = host
		existing.DoltPort = port
		return existing, true, nil
	}
	return ConfigState{}, false, nil
}

// ScopeUsesExplicitEndpoint reports whether a scope owns an explicit endpoint.
func ScopeUsesExplicitEndpoint(fs fsys.FS, cityRoot, scopeRoot string) (bool, error) {
	resolved, err := ResolveScopeConfigState(fs, cityRoot, scopeRoot, "")
	if err != nil {
		return false, err
	}
	return resolved.Kind == ScopeConfigAuthoritative && resolved.State.EndpointOrigin == EndpointOriginExplicit, nil
}

// AllowsInvalidInheritedCityFallback reports whether inherited-city fallback is permitted.
func AllowsInvalidInheritedCityFallback(fs fsys.FS, cityRoot, scopeRoot string) (bool, error) {
	cfg, ok, err := ReadConfigState(fs, filepath.Join(scopeRoot, ".beads", "config.yaml"))
	if err != nil || !ok {
		return false, err
	}
	if cfg.EndpointOrigin != EndpointOriginInheritedCity {
		return false, nil
	}
	cityResolved, err := ResolveScopeConfigState(fs, cityRoot, cityRoot, "")
	if err != nil {
		return false, nil
	}
	return cityResolved.Kind == ScopeConfigAuthoritative && cityResolved.State.EndpointOrigin == EndpointOriginCityCanonical, nil
}

// ValidateInheritedCityEndpointMirror checks that an inherited rig mirrors the city endpoint.
func ValidateInheritedCityEndpointMirror(fs fsys.FS, cityRoot, scopeRoot string) error {
	resolved, err := ResolveScopeConfigState(fs, cityRoot, scopeRoot, "")
	if err != nil {
		return err
	}
	if resolved.Kind != ScopeConfigAuthoritative || resolved.State.EndpointOrigin != EndpointOriginInheritedCity {
		return nil
	}
	rigCfg := resolved.State
	cityTarget, err := ResolveDoltConnectionTarget(fs, cityRoot, cityRoot)
	if err != nil {
		return nil
	}
	if cityTarget.EndpointOrigin != EndpointOriginCityCanonical {
		return nil
	}
	if strings.TrimSpace(rigCfg.DoltHost) != strings.TrimSpace(cityTarget.Host) || strings.TrimSpace(rigCfg.DoltPort) != strings.TrimSpace(cityTarget.Port) || strings.TrimSpace(rigCfg.DoltSocket) != strings.TrimSpace(cityTarget.Socket) || strings.TrimSpace(rigCfg.DoltUser) != strings.TrimSpace(cityTarget.User) || rigCfg.EndpointOrigin != EndpointOriginInheritedCity || rigCfg.EndpointStatus != cityTarget.EndpointStatus {
		return fmt.Errorf("local inherited endpoint mirror drifts from canonical city endpoint")
	}
	return nil
}

// ResolveScopeConfigState resolves a scope config into canonical, legacy, or missing state.
func ResolveScopeConfigState(fs fsys.FS, cityRoot, scopeRoot, issuePrefix string) (ScopeConfigResolution, error) {
	cfgPath := filepath.Join(scopeRoot, ".beads", "config.yaml")
	existing, ok, err := ReadConfigState(fs, cfgPath)
	if err != nil {
		return ScopeConfigResolution{}, err
	}
	if !ok {
		return ScopeConfigResolution{Kind: ScopeConfigMissing}, nil
	}
	if IsLegacyMinimalEndpointConfig(existing) {
		return ScopeConfigResolution{Kind: ScopeConfigLegacyMinimal}, nil
	}
	state, ok, err := ResolveAuthoritativeConfigState(fs, cityRoot, scopeRoot, issuePrefix)
	if err != nil {
		return ScopeConfigResolution{}, &InvalidCanonicalConfigError{Path: cfgPath, Err: err}
	}
	if !ok {
		return ScopeConfigResolution{}, &InvalidCanonicalConfigError{Path: cfgPath, Err: fmt.Errorf("unrecognized endpoint authority")}
	}
	return ScopeConfigResolution{Kind: ScopeConfigAuthoritative, State: state}, nil
}

func inheritedAuthoritativeRigConfigState(prefix string, cityState ConfigState) ConfigState {
	state := ConfigState{
		IssuePrefix:    prefix,
		EndpointOrigin: EndpointOriginInheritedCity,
		DoltMode:       cityState.DoltMode,
	}
	if cityState.EndpointOrigin == EndpointOriginCityCanonical {
		state.DoltHost = cityState.DoltHost
		state.DoltPort = cityState.DoltPort
		state.DoltSocket = cityState.DoltSocket
		state.DoltUser = strings.TrimSpace(cityState.DoltUser)
		state.EndpointStatus = cityState.EndpointStatus
		return state
	}
	state.EndpointStatus = EndpointStatusVerified
	return state
}

// ValidateConnectionConfigState validates config needed to build a connection target.
func ValidateConnectionConfigState(fs fsys.FS, cityRoot, scopeRoot string, cfg ConfigState) error {
	hasTrackedEndpoint := configTracksEndpoint(cfg)
	if sameScope(scopeRoot, cityRoot) {
		switch cfg.EndpointOrigin {
		case EndpointOriginManagedCity:
			if hasTrackedEndpoint {
				return fmt.Errorf("managed city config must not track dolt.host, dolt.port, or dolt.user")
			}
		case EndpointOriginCityCanonical:
			if strings.TrimSpace(cfg.DoltSocket) != "" {
				return validateSocketTarget(cfg.DoltSocket, cfg.DoltHost, cfg.DoltPort)
			}
			if strings.TrimSpace(cfg.DoltPort) == "" {
				return fmt.Errorf("city_canonical config requires dolt.port")
			}
			if err := validateExternalHostValue(cfg.DoltHost, cfg.DoltPort); err != nil {
				return err
			}
		case EndpointOriginInheritedCity, EndpointOriginExplicit:
			return fmt.Errorf("%s endpoint origin is invalid for city scope", cfg.EndpointOrigin)
		}
		return nil
	}
	switch cfg.EndpointOrigin {
	case EndpointOriginManagedCity, EndpointOriginCityCanonical:
		return fmt.Errorf("%s endpoint origin is invalid for rig scope", cfg.EndpointOrigin)
	case EndpointOriginExplicit:
		if strings.TrimSpace(cfg.DoltSocket) != "" {
			return validateSocketTarget(cfg.DoltSocket, cfg.DoltHost, cfg.DoltPort)
		}
		if strings.TrimSpace(cfg.DoltPort) == "" {
			return fmt.Errorf("explicit rig config requires dolt.port")
		}
		if err := validateExternalHostValue(cfg.DoltHost, cfg.DoltPort); err != nil {
			return err
		}
	case EndpointOriginInheritedCity:
		cityResolved, err := ResolveScopeConfigState(fs, cityRoot, cityRoot, "")
		if err != nil {
			return err
		}
		if cityResolved.Kind != ScopeConfigAuthoritative {
			return nil
		}
		cityState := cityResolved.State
		switch cityState.EndpointOrigin {
		case EndpointOriginManagedCity:
			if hasTrackedEndpoint {
				return fmt.Errorf("inherited rig under managed city must not track dolt.host, dolt.port, or dolt.user")
			}
		case EndpointOriginCityCanonical:
			if strings.TrimSpace(cfg.DoltSocket) != "" {
				return validateSocketTarget(cfg.DoltSocket, cfg.DoltHost, cfg.DoltPort)
			}
			if err := validateExternalHostValue(cfg.DoltHost, cfg.DoltPort); err != nil {
				return err
			}
			return nil
		case EndpointOriginInheritedCity, EndpointOriginExplicit:
			return fmt.Errorf("invalid city endpoint origin %q for inherited rig config", cityState.EndpointOrigin)
		}
	}
	return nil
}

func deriveLegacyConnectionConfig(fs fsys.FS, cityRoot, scopeRoot string, cfg ConfigState) ConfigState {
	if cfg.EndpointOrigin != "" && cfg.EndpointStatus != "" {
		return cfg
	}
	derived := cfg
	hasExternalEndpoint := strings.TrimSpace(cfg.DoltHost) != "" || strings.TrimSpace(cfg.DoltPort) != "" || strings.TrimSpace(cfg.DoltSocket) != ""
	scopeIsCity := sameScope(scopeRoot, cityRoot)

	if derived.EndpointOrigin == "" {
		switch {
		case scopeIsCity && hasExternalEndpoint:
			derived.EndpointOrigin = EndpointOriginCityCanonical
		case scopeIsCity:
			derived.EndpointOrigin = EndpointOriginManagedCity
		case hasExternalEndpoint:
			derived.EndpointOrigin = deriveRigLegacyExternalOrigin(fs, cityRoot, cfg)
		default:
			derived.EndpointOrigin = EndpointOriginInheritedCity
		}
	}
	if derived.EndpointStatus == "" {
		switch derived.EndpointOrigin {
		case EndpointOriginManagedCity:
			derived.EndpointStatus = EndpointStatusVerified
		case EndpointOriginInheritedCity:
			if hasExternalEndpoint {
				if cityCfg, ok, err := ReadConfigState(fs, filepath.Join(cityRoot, ".beads", "config.yaml")); err == nil && ok {
					cityCfg = deriveLegacyConnectionConfig(fs, cityRoot, cityRoot, cityCfg)
					if cityCfg.EndpointStatus != "" {
						derived.EndpointStatus = cityCfg.EndpointStatus
						break
					}
				}
				derived.EndpointStatus = EndpointStatusUnverified
			} else {
				derived.EndpointStatus = EndpointStatusVerified
			}
		default:
			derived.EndpointStatus = EndpointStatusUnverified
		}
	}
	if !scopeIsCity && derived.EndpointOrigin == EndpointOriginInheritedCity && strings.TrimSpace(cfg.DoltHost) == "" && strings.TrimSpace(cfg.DoltPort) != "" {
		cityResolved, err := ResolveScopeConfigState(fs, cityRoot, cityRoot, "")
		if err != nil || cityResolved.Kind != ScopeConfigAuthoritative || cityResolved.State.EndpointOrigin != EndpointOriginCityCanonical {
			derived.DoltHost = ""
			derived.DoltPort = ""
			derived.DoltUser = ""
			derived.EndpointStatus = EndpointStatusVerified
		}
	}
	return derived
}

func resolveInheritedCityConnectionTarget(
	fs fsys.FS,
	cityRoot,
	scopeRoot string,
	target DoltConnectionTarget,
	rigCfg ConfigState,
	gcCanonicalRig bool,
	portReachable func(host, port string) bool,
) (DoltConnectionTarget, error) {
	// A rig whose store bd owns carries its own binding, so that binding
	// outranks anything inherited. Without this a bd-owned direct rig resolves
	// to the city's server, where its database does not exist.
	if port, ok := readProviderOwnedServerPort(fs, scopeRoot); ok {
		return localServerTarget(target, port), nil
	}
	// bd's persisted binding is the whole upstream for a rig bd owns and a
	// stale copy of gc's own server for a rig gc canonicalised: bd 1.3.0's
	// `init --server` records whichever server it was pointed at, gc's managed
	// server included, and gc brings that server back on a fresh port every
	// start. Only gc writes the inherited_city marker, so a rig carrying it
	// resolves through the city's live runtime and fails closed without one,
	// exactly as a gc-canonical managed city keeps its runtime over a binding.
	if !gcCanonicalRig {
		if resolved, ok, err := bdExternalBindingTarget(fs, cityRoot, scopeRoot, target); err != nil {
			return DoltConnectionTarget{}, err
		} else if ok {
			return resolved, nil
		}
	}
	cityState, err := resolveCityTopologyState(fs, cityRoot)
	if err != nil {
		return DoltConnectionTarget{}, err
	}
	switch cityState.EndpointOrigin {
	case EndpointOriginCityCanonical:
		target.User = strings.TrimSpace(cityState.DoltUser)
		if cityState.EndpointStatus != "" {
			target.EndpointStatus = cityState.EndpointStatus
		}
		return populateExternalTarget(target, cityState)
	case EndpointOriginManagedCity:
		if strings.EqualFold(strings.TrimSpace(cityState.DoltMode), "proxied-server") {
			target.DoltMode = "proxied-server"
			return target, nil
		}
		if cityState.EndpointStatus != "" {
			target.EndpointStatus = cityState.EndpointStatus
		}
		port, err := readManagedRuntimePort(fs, cityRoot, portReachable)
		if err != nil {
			return DoltConnectionTarget{}, err
		}
		target.Host = managedCityHost()
		target.Port = port
		return target, nil
	}
	if strings.TrimSpace(rigCfg.DoltHost) != "" {
		return populateExternalTarget(target, rigCfg)
	}
	return DoltConnectionTarget{}, fmt.Errorf("unsupported city endpoint origin %q for inherited rig config", cityState.EndpointOrigin)
}

func deriveRigLegacyExternalOrigin(fs fsys.FS, cityRoot string, rigCfg ConfigState) EndpointOrigin {
	cityState, err := resolveCityTopologyState(fs, cityRoot)
	if err != nil {
		if strings.TrimSpace(rigCfg.DoltHost) == "" && strings.TrimSpace(rigCfg.DoltPort) != "" {
			return EndpointOriginInheritedCity
		}
		return EndpointOriginExplicit
	}
	if strings.TrimSpace(rigCfg.DoltHost) == "" && strings.TrimSpace(rigCfg.DoltPort) != "" && cityState.EndpointOrigin == EndpointOriginManagedCity {
		return EndpointOriginInheritedCity
	}
	if cityState.EndpointOrigin == EndpointOriginCityCanonical && sameExternalEndpoint(cityState, rigCfg) {
		return EndpointOriginInheritedCity
	}
	return EndpointOriginExplicit
}

func sameExternalEndpoint(a, b ConfigState) bool {
	if strings.TrimSpace(a.DoltSocket) != strings.TrimSpace(b.DoltSocket) {
		return false
	}
	if strings.TrimSpace(a.DoltSocket) != "" {
		return strings.TrimSpace(a.DoltUser) == strings.TrimSpace(b.DoltUser)
	}
	if strings.TrimSpace(a.DoltPort) != strings.TrimSpace(b.DoltPort) {
		return false
	}
	if canonicalExternalHost(strings.TrimSpace(a.DoltHost), strings.TrimSpace(a.DoltPort)) != canonicalExternalHost(strings.TrimSpace(b.DoltHost), strings.TrimSpace(b.DoltPort)) {
		return false
	}
	return strings.TrimSpace(a.DoltUser) == strings.TrimSpace(b.DoltUser)
}

func canonicalExternalHost(host, port string) string {
	host = strings.TrimSpace(host)
	if host == "" && strings.TrimSpace(port) != "" {
		return "127.0.0.1"
	}
	return host
}

func validateExternalHostValue(host, port string) error {
	host = canonicalExternalHost(host, port)
	switch strings.Trim(host, "[]") {
	case "", "127.0.0.1", "localhost":
		return nil
	case "0.0.0.0", "::":
		return fmt.Errorf("external endpoint host %q is invalid; use a concrete host, not a bind address", host)
	default:
		return nil
	}
}

func sameScope(a, b string) bool {
	return pathutil.SamePath(a, b)
}

func resolveCityTopologyState(fs fsys.FS, cityRoot string) (ConfigState, error) {
	target, err := ResolveDoltConnectionTarget(fs, cityRoot, cityRoot)
	if err != nil {
		return ConfigState{}, err
	}
	return configStateFromDoltTarget(target), nil
}

func configStateFromDoltTarget(target DoltConnectionTarget) ConfigState {
	if target.External {
		return ConfigState{
			EndpointOrigin: EndpointOriginCityCanonical,
			EndpointStatus: target.EndpointStatus,
			DoltHost:       target.Host,
			DoltPort:       target.Port,
			DoltSocket:     target.Socket,
			DoltUser:       target.User,
		}
	}
	return ConfigState{
		EndpointOrigin: EndpointOriginManagedCity,
		EndpointStatus: target.EndpointStatus,
		DoltMode:       target.DoltMode,
	}
}

// ConfigHasEndpointAuthority reports whether config carries endpoint authority.
func ConfigHasEndpointAuthority(cfg ConfigState) bool {
	return cfg.EndpointOrigin != "" || strings.TrimSpace(cfg.DoltHost) != "" || strings.TrimSpace(cfg.DoltPort) != "" || strings.TrimSpace(cfg.DoltSocket) != ""
}

// IsLegacyMinimalEndpointConfig reports whether config only carries legacy minimal endpoint data.
func IsLegacyMinimalEndpointConfig(cfg ConfigState) bool {
	return cfg.EndpointOrigin == "" && cfg.EndpointStatus == "" && strings.TrimSpace(cfg.DoltHost) == "" && strings.TrimSpace(cfg.DoltPort) == "" && strings.TrimSpace(cfg.DoltSocket) == "" && strings.TrimSpace(cfg.DoltUser) == ""
}

func configTracksEndpoint(cfg ConfigState) bool {
	return strings.TrimSpace(cfg.DoltHost) != "" || strings.TrimSpace(cfg.DoltPort) != "" || strings.TrimSpace(cfg.DoltSocket) != "" || strings.TrimSpace(cfg.DoltUser) != ""
}

func populateExternalTarget(target DoltConnectionTarget, cfg ConfigState) (DoltConnectionTarget, error) {
	if socket := strings.TrimSpace(cfg.DoltSocket); socket != "" {
		if err := validateSocketTarget(socket, cfg.DoltHost, cfg.DoltPort); err != nil {
			return DoltConnectionTarget{}, err
		}
		target.Socket = socket
		target.External = true
		return target, nil
	}
	port := strings.TrimSpace(cfg.DoltPort)
	if port == "" {
		return DoltConnectionTarget{}, fmt.Errorf("missing dolt.port for external scope")
	}
	if _, err := strconv.Atoi(port); err != nil {
		return DoltConnectionTarget{}, fmt.Errorf("invalid dolt.port %q: %w", port, err)
	}
	host := strings.TrimSpace(cfg.DoltHost)
	if host == "" {
		host = "127.0.0.1"
	}
	if err := validateExternalHostValue(host, port); err != nil {
		return DoltConnectionTarget{}, err
	}
	target.Host = host
	target.Port = port
	target.External = true
	return target, nil
}

func validateSocketTarget(socket, host, port string) error {
	socket = strings.TrimSpace(socket)
	if socket == "" {
		return fmt.Errorf("missing dolt socket path")
	}
	if strings.TrimSpace(host) != "" || strings.TrimSpace(port) != "" {
		return fmt.Errorf("dolt socket is mutually exclusive with dolt.host and dolt.port")
	}
	if !filepath.IsAbs(socket) || strings.ContainsRune(socket, '\x00') {
		return fmt.Errorf("invalid dolt socket path %q", socket)
	}
	return nil
}

// ScopeCarriesBdOwnedDirectBinding reports whether a scope's own artifacts say
// bd bound it, in direct (server) mode, to a server gc does not run.
//
// Two facts together make that call, and neither is enough alone:
//
//   - metadata.json carries a usable persisted server binding that is not a
//     record of gc's own managed server. A gc-managed legacy scope also
//     carries a binding — bd's `init --server` records whichever server it was
//     pointed at, gc's included. A non-loopback host is gc's only when it is
//     gc's managed host. A loopback host is no evidence either way, because a
//     dolt sql-server an operator runs on this machine is spelled exactly like
//     gc's own; such a binding is gc's only when its port is one gc recorded
//     for the city's managed Dolt (cityRecordsManagedDoltPort).
//   - config.yaml carries no claim of gc's. gc stamps its endpoint origin into
//     every scope it canonicalises, and a stamped config stays gc's even when
//     it has drifted out of validity (scopeConfigClaimedByGC); a scope
//     carrying only bd's template (or no config at all) has never been
//     claimed.
//
// gc's runtime record is read last, and only for a loopback binding on a scope
// gc never claimed, so a record gc cannot read fails only the classification
// it would decide.
//
// Callers use it to keep the boot-time canonicalizer off such a scope. Stamping
// gc's endpoint origin into it is not merely cosmetic: `gc.endpoint_origin` is
// the discriminator ResolveDoltConnectionTarget's bd-owned fallbacks rest on,
// so the stamp makes the preserved binding permanently unreachable and re-homes
// the scope onto gc's own empty store.
//
// A socket-only binding answers false: it names a server on this host, which is
// the shape gc's own managed runtime and a bd-started local server share, and
// this predicate fails closed rather than guessing.
func ScopeCarriesBdOwnedDirectBinding(fs fsys.FS, cityRoot, scopeRoot, issuePrefix string) (bool, error) {
	binding, ok, err := ReadPersistedServerBinding(fs, filepath.Join(scopeRoot, ".beads", "metadata.json"))
	if err != nil || !ok {
		return false, err
	}
	if !bindingMayNameForeignServer(binding) {
		return false, nil
	}
	claimed, err := scopeConfigClaimedByGC(fs, cityRoot, scopeRoot, issuePrefix)
	if err != nil || claimed {
		return false, err
	}
	if !DoltHostIsLocal(binding.DoltHost) {
		return true, nil
	}
	recorded, err := cityRecordsManagedDoltPort(fs, cityRoot, binding.DoltPort)
	if err != nil {
		return false, err
	}
	return !recorded, nil
}

// scopeConfigClaimedByGC reports whether a scope's config.yaml carries gc's
// claim. gc.endpoint_origin is gc's own stamp, so a config carrying one is
// claimed whether or not it still validates: an inherited_city mirror the
// city's endpoint has moved away from is drift the boot sync re-mirrors, and
// validating it here would fail the classification before that repair runs. A
// config without the stamp is claimed when it resolves as authoritative, which
// is how a legacy gc config carries its endpoint.
func scopeConfigClaimedByGC(fs fsys.FS, cityRoot, scopeRoot, issuePrefix string) (bool, error) {
	cfg, ok, err := ReadConfigState(fs, filepath.Join(scopeRoot, ".beads", "config.yaml"))
	if err != nil || !ok {
		return false, err
	}
	if cfg.EndpointOrigin != "" {
		return true, nil
	}
	resolved, err := ResolveScopeConfigState(fs, cityRoot, scopeRoot, issuePrefix)
	if err != nil {
		return false, err
	}
	return resolved.Kind == ScopeConfigAuthoritative, nil
}

// bindingMayNameForeignServer reports whether a persisted binding can point at
// a server outside gc's managed lifecycle, from the binding alone. A loopback
// host answers true here; ScopeCarriesBdOwnedDirectBinding settles it against
// gc's runtime record.
func bindingMayNameForeignServer(binding ConfigState) bool {
	if strings.TrimSpace(binding.DoltSocket) != "" {
		return false
	}
	host := strings.TrimSpace(binding.DoltHost)
	if host == "" || strings.TrimSpace(binding.DoltPort) == "" {
		return false
	}
	if DoltHostIsLocal(host) {
		return true
	}
	return !strings.EqualFold(host, managedCityHost())
}

// managedRuntimeRecordFiles are the records gc's managed Dolt lifecycle keeps
// for a city under .gc/runtime/packs/dolt: the published runtime state and the
// provider's own state, which a clean stop leaves behind with running:false.
var managedRuntimeRecordFiles = []string{"dolt-state.json", "dolt-provider-state.json"}

// cityRecordsManagedDoltPort reports whether port is one gc recorded for the
// city's own managed Dolt, live or not. A record that exists but cannot be read
// or parsed is an error naming the file: it is gc's own evidence, and guessing
// past it would decide who owns a store on nothing.
func cityRecordsManagedDoltPort(fs fsys.FS, cityRoot, port string) (bool, error) {
	if strings.TrimSpace(cityRoot) == "" {
		return false, nil
	}
	port = strings.TrimSpace(port)
	for _, name := range managedRuntimeRecordFiles {
		path := filepath.Join(cityRoot, ".gc", "runtime", "packs", "dolt", name)
		data, err := fs.ReadFile(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return false, fmt.Errorf("reading managed dolt runtime record %s: %w", path, err)
		}
		var state managedRuntimeState
		if err := json.Unmarshal(data, &state); err != nil {
			return false, fmt.Errorf("parsing managed dolt runtime record %s: %w", path, err)
		}
		if state.Port > 0 && strconv.Itoa(state.Port) == port {
			return true, nil
		}
	}
	return false, nil
}

// bdExternalBindingTarget resolves the external upstream bd persisted for a
// scope, if it recorded one.
//
// `bd init --server --external --server-host <h> --server-port <p>` writes
// dolt_server_host/dolt_server_port (or dolt_server_socket) into the scope's
// metadata.json, and that is the only place the endpoint lives. gc deliberately
// leaves a provider-owned scope's config.yaml alone, so a direct-external city
// carries no gc endpoint keys at all and used to resolve as a managed city with
// no runtime state.
//
// It ranks below a live local server for the same reason the sidecar ranks
// above config: a record naming a process that exists here and now beats a
// marker pointing somewhere else.
func bdExternalBindingTarget(fs fsys.FS, cityRoot, scopeRoot string, target DoltConnectionTarget) (DoltConnectionTarget, bool, error) {
	binding, ok, err := ReadPersistedServerBinding(fs, filepath.Join(scopeRoot, ".beads", "metadata.json"))
	if err != nil || !ok {
		return DoltConnectionTarget{}, false, err
	}
	if sameScope(scopeRoot, cityRoot) {
		target.EndpointOrigin = EndpointOriginCityCanonical
	} else {
		target.EndpointOrigin = EndpointOriginExplicit
	}
	target.EndpointStatus = EndpointStatusVerified
	resolved, err := populateExternalTarget(target, binding)
	if err != nil {
		return DoltConnectionTarget{}, false, err
	}
	return resolved, true, nil
}

// ReadPersistedServerBinding reads the server endpoint bd persisted for a
// scope out of its metadata.json — dolt_server_host and dolt_server_port, or
// dolt_server_socket. `bd init --server --external --server-host <h>
// --server-port <p>` writes them, and that is the only place the endpoint
// lives: gc leaves a provider-owned scope's config.yaml alone, so nothing else
// records which server the scope is bound to.
//
// Absent or malformed metadata reports no binding. This is a discovery step,
// and the metadata contract's own loader owns rejection.
func ReadPersistedServerBinding(fs fsys.FS, path string) (ConfigState, bool, error) {
	data, err := fs.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ConfigState{}, false, nil
		}
		return ConfigState{}, false, err
	}
	binding, ok := persistedServerBinding(data)
	return binding, ok, nil
}

// persistedServerBinding decodes bd's server binding out of raw metadata bytes.
//
// It is the single definition of what counts as a binding, shared by the read
// path and by EnsureCanonicalMetadata's decision not to scrub one.
func persistedServerBinding(data []byte) (ConfigState, bool) {
	var meta struct {
		Host   string `json:"dolt_server_host"`
		Port   int    `json:"dolt_server_port"`
		Socket string `json:"dolt_server_socket"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return ConfigState{}, false
	}
	if socket := strings.TrimSpace(meta.Socket); socket != "" {
		return ConfigState{DoltSocket: socket}, true
	}
	host := strings.TrimSpace(meta.Host)
	if host == "" || meta.Port <= 0 {
		return ConfigState{}, false
	}
	return ConfigState{DoltHost: host, DoltPort: strconv.Itoa(meta.Port)}, true
}

// localServerTarget pins a target to a loopback server this host runs.
func localServerTarget(target DoltConnectionTarget, port string) DoltConnectionTarget {
	target.Host = managedCityHost()
	target.Port = port
	target.External = false
	target.EndpointStatus = EndpointStatusVerified
	return target
}

// readProviderOwnedServerPort reads the server-mode Dolt bd owns for a scope.
//
// bd records a server it started in the scope's own .beads/dolt-server.pid
// and .beads/dolt-server.port. Gas City's managed lifecycle writes no pid file
// there — it mirrors only the port — so requiring the pair is what keeps a
// stale mirror from a stopped managed city out of this path. The record counts
// only while the process it names is alive and its port answers; anything less
// is a crashed server, not a binding.
func readProviderOwnedServerPort(fs fsys.FS, scopeRoot string) (string, bool) {
	if strings.TrimSpace(scopeRoot) == "" {
		return "", false
	}
	pidRaw, err := fs.ReadFile(filepath.Join(scopeRoot, ".beads", "dolt-server.pid"))
	if err != nil {
		return "", false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidRaw)))
	if err != nil || pid <= 0 || !contractPIDAlive(pid) {
		return "", false
	}
	portRaw, err := fs.ReadFile(filepath.Join(scopeRoot, ".beads", "dolt-server.port"))
	if err != nil {
		return "", false
	}
	port := strings.TrimSpace(string(portRaw))
	if value, err := strconv.Atoi(port); err != nil || value <= 0 {
		return "", false
	}
	if !contractPortReachable(managedCityHost(), port) {
		return "", false
	}
	return port, true
}

func readManagedRuntimePort(
	fs fsys.FS,
	cityRoot string,
	portReachable func(host, port string) bool,
) (string, error) {
	state, err := readManagedRuntimeState(fs, cityRoot)
	if err != nil {
		return "", err
	}
	if !validManagedRuntimeState(state, cityRoot, portReachable) {
		return "", fmt.Errorf("%w", ErrManagedRuntimeUnavailable)
	}
	return strconv.Itoa(state.Port), nil
}

type managedRuntimeState struct {
	Running bool   `json:"running"`
	PID     int    `json:"pid"`
	Port    int    `json:"port"`
	DataDir string `json:"data_dir"`
}

func readManagedRuntimeState(fs fsys.FS, cityRoot string) (managedRuntimeState, error) {
	data, err := fs.ReadFile(filepath.Join(cityRoot, ".gc", "runtime", "packs", "dolt", "dolt-state.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return managedRuntimeState{}, fmt.Errorf("read dolt runtime state: %w: %w", ErrManagedRuntimeUnavailable, err)
		}
		return managedRuntimeState{}, fmt.Errorf("read dolt runtime state: %w", err)
	}
	var state managedRuntimeState
	if err := json.Unmarshal(data, &state); err != nil {
		return managedRuntimeState{}, fmt.Errorf("parse dolt runtime state: %w", err)
	}
	return state, nil
}

func validManagedRuntimeState(
	state managedRuntimeState,
	cityRoot string,
	portReachable func(host, port string) bool,
) bool {
	if !state.Running || state.Port <= 0 || state.PID <= 0 {
		return false
	}
	expectedDataDir := filepath.Join(cityRoot, ".beads", "dolt")
	if filepath.Clean(strings.TrimSpace(state.DataDir)) != filepath.Clean(expectedDataDir) {
		return false
	}
	host := managedCityHost()
	if managedCityHostRequiresLocalPID(host) && !contractPIDAlive(state.PID) {
		return false
	}
	return portReachable(host, strconv.Itoa(state.Port))
}

func contractPIDAlive(pid int) bool {
	return pidutil.Alive(pid)
}

// contractDialTimeouts is the dial budget of each contractPortReachable
// attempt. A healthy server answers within the first one, so it costs what a
// single dial did; the later ones run only after a dial that timed out. The
// third is long enough to cover a kernel SYN retransmit (1s). The last one sends
// a fresh SYN near the end, for a server that recovers after that retransmit.
var contractDialTimeouts = []time.Duration{250 * time.Millisecond, time.Second, 1750 * time.Millisecond, 250 * time.Millisecond}

// contractDial is the dial contractPortReachable uses. Tests replace it to
// produce dial errors a real socket cannot produce on demand.
var contractDial = net.DialTimeout

// contractPortReachable reports whether host:port accepts a TCP connection.
// A dial that times out does not show that nobody is listening: a loaded host
// with a full accept queue drops the SYN. On a local host such a dial is retried
// with a longer budget. A refused connection is final, and a remote host gets one
// attempt, so a dead remote endpoint does not slow every caller down.
func contractPortReachable(host, port string) bool {
	if strings.TrimSpace(port) == "" {
		return false
	}
	timeouts := contractDialTimeouts
	if !managedCityHostRequiresLocalPID(host) {
		timeouts = timeouts[:1]
	}
	for _, timeout := range timeouts {
		conn, err := contractDial("tcp", net.JoinHostPort(host, port), timeout)
		if err == nil {
			_ = conn.Close()
			return true
		}
		var netErr net.Error
		if !errors.As(err, &netErr) || !netErr.Timeout() {
			return false
		}
	}
	return false
}
