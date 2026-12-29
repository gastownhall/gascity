package exec

import (
	"fmt"

	"github.com/gastownhall/gascity/internal/runtime"
)

// A pack's boxes run on the controller's host only when its handshake says so
// (runtime.ProtocolInfo.DeclaresLocal). Any other pack's boxes run in a pod,
// a container, a VM or on another machine, and the script puts the start
// config's env wherever it builds them: a pod spec stored in etcd, a `docker
// run -e` command line on the host, a remote box. In a city with an http
// (Beads Cloud) scope that env carries the controller's http credential
// inputs, which name the controller host's files, helpers and network, and,
// when the controller holds one, a raw BEADS_HTTP_TOKEN. So every config a
// `start`, `provision` or `launch` op sends goes through wireConfig, which
// filters such a pack's env through runtime.RemoteSessionEnv, as the k8s and
// ssh providers filter theirs.

// declaresLocal reports whether the pack's handshake declares its boxes local
// to the controller's host. A failed handshake does not, so gc then treats
// the boxes as remote.
func (p *Provider) declaresLocal() bool {
	info, err := p.Protocol()
	return err == nil && info.DeclaresLocal()
}

// wireConfig returns cfg as an op sends it to name's box. For a pack whose
// boxes are local, cfg is unchanged. For any other pack, the env loses the
// raw BEADS_HTTP_TOKEN, even one the operator authored, and keeps the http
// credential pointers and proxy keys only as the operator authored them in
// cfg.OperatorEnv (runtime.RemoteSessionEnv). cfg.Env itself is not modified.
func (p *Provider) wireConfig(name string, cfg runtime.Config) wiredConfig {
	if p.declaresLocal() {
		return wiredConfig{cfg}
	}
	env, droppedToken := runtime.RemoteSessionEnv(cfg.Env, cfg.OperatorEnv)
	if droppedToken {
		p.warnDroppedHTTPToken(name)
	}
	cfg.Env = env
	return wiredConfig{cfg}
}

// warnDroppedHTTPToken tells the operator, once for the provider's life, that
// a raw BEADS_HTTP_TOKEN was kept out of a start config. The cause is the
// environment the whole city shares, so one warning covers every session.
func (p *Provider) warnDroppedHTTPToken(name string) {
	if !p.httpTokenWarned.CompareAndSwap(false, true) {
		return
	}
	city := ""
	if p.citySet {
		city = fmt.Sprintf(" in city %q", p.cityName)
	}
	fmt.Fprintf(p.warnings(), "gc: warning: exec runtime %s%s: BEADS_HTTP_TOKEN was not sent to session %q, and is not sent to any session while the runtime has not declared its boxes local in a successful protocol handshake (\"locality\": \"local\"): a raw bearer never leaves the controller host. Give the box its own Beads credentials file and set BEADS_CREDENTIALS_FILE in the agent env to authenticate bd there\n", p.script, city, name) //nolint:errcheck // best-effort warning
}
