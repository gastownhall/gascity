package config

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// K8sChannel is the resolved runtime-channel configuration: env over TOML over
// default, strictly validated. Enabled is true exactly when an endpoint is
// configured; a disabled channel resolves to the zero value.
type K8sChannel struct {
	Enabled                                                                          bool
	Endpoint, ListenAddr, Trust, TLSCertFile, TLSKeyFile, MasterKeyFile, IdentityDir string
	PingInterval, ExecDeadline, CancelGrace, ReconnectMin, ReconnectMax              time.Duration
	HandshakeDeadline, FirstConnectionTimeout                                        time.Duration
	MissedPings, MaxInflight, OutputCap, HelloCap, MaxPreAuth                        int
}

const (
	channelTrustPinned = "pinned"
	channelTrustSystem = "system"
)

// ResolveChannel resolves the channel_* keys of [session.k8s]. The environment
// is read only through getenv (GC_K8S_ plus the upper-cased key); a blank
// environment value is unset, a TOML string is taken exactly as written. The
// resolver is pure: it reads no file, clock or process environment, and
// cityPath only builds the two default paths. An invalid value is an error
// that names the key (and the environment variable when the value came from
// it) and never echoes the value; no value falls back to a default.
func (k K8sConfig) ResolveChannel(cityPath string, getenv func(string) string) (K8sChannel, error) {
	r := channelResolver{getenv: getenv}
	out := r.values(k, cityPath)
	if r.err != nil {
		return K8sChannel{}, r.err
	}
	if out.Endpoint == "" {
		return K8sChannel{}, nil
	}
	out.Enabled = true
	if err := out.crossCheck(); err != nil {
		return K8sChannel{}, err
	}
	if err := out.deriveListen(r.listen); err != nil {
		return K8sChannel{}, err
	}
	return out, nil
}

// channelInput is one key's effective raw input and where it came from.
type channelInput struct {
	key, env, val string
	set, fromEnv  bool
}

// fail reports a problem with this key without echoing its value.
func (in channelInput) fail(reason string) error {
	if in.fromEnv {
		return fmt.Errorf("[session.k8s] %s: %s (set by %s)", in.key, reason, in.env)
	}
	return fmt.Errorf("[session.k8s] %s: %s", in.key, reason)
}

// channelResolver reads each key once and keeps the first error.
type channelResolver struct {
	getenv func(string) string
	err    error
	listen channelInput
}

func (r *channelResolver) input(key, toml string, set bool) channelInput {
	env := "GC_K8S_" + strings.ToUpper(key)
	if v := strings.TrimSpace(r.getenv(env)); v != "" {
		return channelInput{key: key, env: env, val: v, set: true, fromEnv: true}
	}
	return channelInput{key: key, env: env, val: toml, set: set}
}

// check records the first error.
func (r *channelResolver) check(err error) {
	if r.err == nil {
		r.err = err
	}
}

func (r *channelResolver) str(key, toml string, problem func(string) string) string {
	if r.err != nil {
		return ""
	}
	in := r.input(key, toml, toml != "")
	if !in.set {
		return ""
	}
	if reason := problem(in.val); reason != "" {
		r.check(in.fail(reason))
		return ""
	}
	return in.val
}

func (r *channelResolver) path(key, toml, def string) string {
	if v := r.str(key, toml, channelPathProblem); v != "" {
		return v
	}
	return def
}

func (r *channelResolver) dur(key, toml string, def, limit time.Duration) time.Duration {
	if r.err != nil {
		return 0
	}
	in := r.input(key, toml, toml != "")
	if !in.set {
		return def
	}
	d, err := time.ParseDuration(in.val)
	if err != nil {
		r.check(in.fail("is not a valid duration"))
		return 0
	}
	if d <= 0 || d > limit {
		r.check(in.fail("must be greater than 0 and at most " + limit.String()))
		return 0
	}
	return d
}

func (r *channelResolver) count(key string, toml *int, def, limit int) int {
	if r.err != nil {
		return 0
	}
	text := ""
	if toml != nil {
		text = strconv.Itoa(*toml)
	}
	in := r.input(key, text, toml != nil)
	if !in.set {
		return def
	}
	n, err := strconv.Atoi(in.val)
	if err != nil {
		r.check(in.fail("is not a valid integer"))
		return 0
	}
	if n < 1 || n > limit {
		r.check(in.fail(fmt.Sprintf("must be between 1 and %d", limit)))
		return 0
	}
	return n
}

// values parses and range-checks every key, applying defaults to absent ones.
func (r *channelResolver) values(k K8sConfig, cityPath string) K8sChannel {
	secrets := filepath.Join(cityPath, ".gc", "secrets", "channel")
	out := K8sChannel{
		Endpoint:      r.str("channel_endpoint", k.ChannelEndpoint, channelEndpointProblem),
		Trust:         r.str("channel_trust", k.ChannelTrust, channelTrustProblem),
		TLSCertFile:   r.path("channel_tls_cert_file", k.ChannelTLSCertFile, ""),
		TLSKeyFile:    r.path("channel_tls_key_file", k.ChannelTLSKeyFile, ""),
		MasterKeyFile: r.path("channel_master_key_file", k.ChannelMasterKeyFile, filepath.Join(secrets, "master.key")),
	}
	if out.Trust == "" {
		out.Trust = channelTrustPinned
	}
	if out.Trust == channelTrustPinned {
		out.IdentityDir = filepath.Join(secrets, "identity")
	}
	r.listen = r.input("channel_listen", k.ChannelListen, k.ChannelListen != "")
	if r.listen.set && r.err == nil {
		if reason := channelListenProblem(r.listen.val); reason != "" {
			r.check(r.listen.fail(reason))
		}
	}
	r.timings(&out, k)
	r.limits(&out, k)
	return out
}

func (r *channelResolver) timings(out *K8sChannel, k K8sConfig) {
	out.PingInterval = r.dur("channel_ping_interval", k.ChannelPingInterval, 5*time.Second, time.Minute)
	out.ExecDeadline = r.dur("channel_exec_deadline", k.ChannelExecDeadline, 30*time.Second, time.Hour)
	out.CancelGrace = r.dur("channel_cancel_grace", k.ChannelCancelGrace, 2*time.Second, time.Minute)
	out.ReconnectMin = r.dur("channel_reconnect_min", k.ChannelReconnectMin, time.Second, 10*time.Minute)
	out.ReconnectMax = r.dur("channel_reconnect_max", k.ChannelReconnectMax, 30*time.Second, 10*time.Minute)
	out.HandshakeDeadline = r.dur("channel_handshake_deadline", k.ChannelHandshakeDeadline, 10*time.Second, time.Minute)
	out.FirstConnectionTimeout = r.dur("channel_first_connection_timeout", k.ChannelFirstConnectionTimeout, 30*time.Second, 10*time.Minute)
}

func (r *channelResolver) limits(out *K8sChannel, k K8sConfig) {
	out.MissedPings = r.count("channel_missed_pings", k.ChannelMissedPings, 3, 10)
	out.MaxInflight = r.count("channel_max_inflight", k.ChannelMaxInflight, 4, 64)
	out.OutputCap = r.count("channel_output_cap_bytes", k.ChannelOutputCapBytes, 524288, 1048576)
	out.HelloCap = r.count("channel_hello_cap_bytes", k.ChannelHelloCapBytes, 4096, 1048576)
	out.MaxPreAuth = r.count("channel_max_pre_auth", k.ChannelMaxPreAuth, 64, 1024)
}

// crossCheck applies the rules that relate several keys of an enabled channel.
func (c K8sChannel) crossCheck() error {
	if c.ReconnectMin > c.ReconnectMax {
		return fmt.Errorf("[session.k8s] channel_reconnect_min: must not exceed channel_reconnect_max")
	}
	switch {
	case c.Trust == channelTrustPinned && c.TLSCertFile != "":
		return fmt.Errorf("[session.k8s] channel_trust: pinned trust ignores channel_tls_cert_file; unset it or use system trust")
	case c.Trust == channelTrustPinned && c.TLSKeyFile != "":
		return fmt.Errorf("[session.k8s] channel_trust: pinned trust ignores channel_tls_key_file; unset it or use system trust")
	case c.Trust == channelTrustSystem && c.TLSCertFile == "":
		return fmt.Errorf("[session.k8s] channel_trust: system trust requires channel_tls_cert_file")
	case c.Trust == channelTrustSystem && c.TLSKeyFile == "":
		return fmt.Errorf("[session.k8s] channel_trust: system trust requires channel_tls_key_file")
	}
	return nil
}

// deriveListen sets ListenAddr from channel_listen, else from an endpoint that
// carries an IP literal and an explicit port. It never yields an empty host.
func (c *K8sChannel) deriveListen(listen channelInput) error {
	if listen.set {
		c.ListenAddr = listen.val
		return nil
	}
	u, err := url.Parse(c.Endpoint)
	if err == nil && u.Port() != "" {
		if ip, perr := netip.ParseAddr(u.Hostname()); perr == nil && ip.Zone() == "" {
			c.ListenAddr = net.JoinHostPort(u.Hostname(), u.Port())
			return nil
		}
	}
	return fmt.Errorf("[session.k8s] channel_endpoint: cannot derive a bind address because the endpoint is not an IP literal with an explicit port; set channel_listen")
}

func channelPathProblem(v string) string {
	if !filepath.IsAbs(v) {
		return "must be an absolute path"
	}
	return ""
}

func channelTrustProblem(v string) string {
	if v != channelTrustPinned && v != channelTrustSystem {
		return `must be "pinned" or "system"`
	}
	return ""
}

func channelPortOK(p string) bool {
	n, err := strconv.ParseUint(p, 10, 16)
	return err == nil && n >= 1
}

func channelEndpointProblem(raw string) string {
	if strings.ContainsAny(raw, "?#") {
		return "must not contain a query or fragment"
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "is not a valid URL"
	case u.Scheme != "wss":
		return "must use the wss scheme"
	case u.User != nil:
		return "must not contain userinfo"
	case u.Hostname() == "":
		return "must name a host"
	case strings.HasSuffix(u.Host, ":"):
		return "has an empty port"
	case u.Port() != "" && !channelPortOK(u.Port()):
		return "port must be between 1 and 65535"
	}
	if ip, perr := netip.ParseAddr(u.Hostname()); perr == nil && ip.IsUnspecified() {
		return "must not name an unspecified address"
	}
	return ""
}

func channelListenProblem(raw string) string {
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		return "must be host:port"
	}
	if ip, perr := netip.ParseAddr(host); perr != nil || ip.Zone() != "" {
		return "host must be an IP literal without a zone"
	}
	if !channelPortOK(port) {
		return "port must be between 1 and 65535"
	}
	return ""
}

// validateK8sSection runs every load-time check of the [session.k8s] section.
func validateK8sSection(root *City, path string) error {
	if err := ValidateK8sSecretProjection(root, path); err != nil {
		return err
	}
	return ValidateK8sChannel(root)
}

// ValidateK8sChannel validates the channel_* keys of the TOML alone, without
// consulting the environment, so the answer does not depend on which process
// loads the file. It returns the same errors as ResolveChannel.
func ValidateK8sChannel(cfg *City) error {
	if cfg == nil {
		return nil
	}
	_, err := cfg.Session.K8s.ResolveChannel("", func(string) string { return "" })
	return err
}
