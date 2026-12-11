//go:build integration

package k8s

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	corev1 "k8s.io/api/core/v1"

	"github.com/gastownhall/gascity/internal/runtime/boxchannel"
	"github.com/gastownhall/gascity/internal/testutil"
)

type channelAdmissionAPI struct {
	*fakeK8sOps
	mu      sync.Mutex
	current *corev1.Pod
	getErr  error
	gets    atomic.Int32
	names   []string
}

func (a *channelAdmissionAPI) getPod(ctx context.Context, name string) (*corev1.Pod, error) {
	a.gets.Add(1)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.names = append(a.names, name)
	return a.current.DeepCopy(), a.getErr
}

// The peer speaks the checked P2 JSON vocabulary independently of the core's
// private structs. This keeps protocol withholding and a pending B operation
// observable without adding a handler, registry or key export to production.
type channelAdmissionHello struct {
	Session      string `json:"session"`
	LaunchID     string `json:"launch_id"`
	PodName      string `json:"pod_name"`
	PodUID       string `json:"pod_uid"`
	BootID       string `json:"boot_id"`
	BoxVersion   string `json:"box_version"`
	BundleDigest string `json:"bundle_digest"`
	NonceB       []byte `json:"nonce_b"`
}

type channelAdmissionPeer struct {
	connection *websocket.Conn
	key        []byte
	hello      channelAdmissionHello
}

func newChannelAdmissionPeer(t *testing.T, rig *channelAdapterRig, pod *corev1.Pod) *channelAdmissionPeer {
	t.Helper()
	hello := channelAdmissionHello{
		Session: pod.Labels["gc-session"], LaunchID: pod.Annotations["gc-launch-id"], PodName: pod.Name, PodUID: string(pod.UID),
		BootID: strings.Repeat("cd", 16), BoxVersion: "p2", NonceB: bytes.Repeat([]byte{0x42}, 32),
	}
	data, err := rig.hub.BoxSecretData(hello.Session, hello.LaunchID)
	if err != nil {
		t.Fatal(err)
	}
	return channelAdmissionPeerFromData(t, rig, hello, data)
}

func channelAdmissionPeerFromData(t *testing.T, rig *channelAdapterRig, hello channelAdmissionHello, data map[string][]byte) *channelAdmissionPeer {
	t.Helper()
	pin, err := hex.DecodeString(string(data["tls_pin"]))
	if err != nil || len(pin) != sha256.Size {
		t.Fatal("Secret writer did not supply the hub's SPKI pin")
	}
	key, err := hex.DecodeString(string(data["launch_key"]))
	if err != nil {
		t.Fatal(err)
	}
	dialer := websocket.Dialer{
		Subprotocols: []string{"gc-box.v1"}, HandshakeTimeout: testutil.GoroutineRaceTimeout,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13,
			InsecureSkipVerify: true, // The explicit SPKI check below is pinned trust.
			VerifyConnection: func(state tls.ConnectionState) error {
				if len(state.PeerCertificates) == 0 {
					return errors.New("hub sent no certificate")
				}
				got := sha256.Sum256(state.PeerCertificates[0].RawSubjectPublicKeyInfo)
				if !bytes.Equal(got[:], pin) {
					return errors.New("hub SPKI differs from mounted pin")
				}
				return nil
			},
		},
	}
	connection, response, err := dialer.DialContext(t.Context(), rig.config.Endpoint, nil)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	if err := connection.SetReadDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
		t.Fatal(err)
	}
	if err := connection.SetWriteDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
		t.Fatal(err)
	}
	if err := connection.WriteJSON(hello); err != nil {
		t.Fatal(err)
	}
	return &channelAdmissionPeer{connection: connection, key: key, hello: hello}
}

func channelAdmissionProof(key []byte, label string, first, second, exporter []byte) []byte {
	mac := hmac.New(sha256.New, key)
	for _, field := range [][]byte{[]byte(label), first, second, exporter} {
		_, _ = mac.Write(binary.BigEndian.AppendUint32(nil, uint32(len(field))))
		_, _ = mac.Write(field)
	}
	return mac.Sum(nil)
}

func (p *channelAdmissionPeer) prove(t *testing.T) uint64 {
	t.Helper()
	var challenge struct {
		Nonce []byte `json:"nonce_h"`
		Proof []byte `json:"proof_h"`
	}
	if err := p.connection.ReadJSON(&challenge); err != nil {
		t.Fatalf("matching API identity was refused before hub proof: %v", err)
	}
	secure, ok := p.connection.NetConn().(*tls.Conn)
	if !ok {
		t.Fatal("websocket peer lost the real TLS connection")
	}
	state := secure.ConnectionState()
	exporter, err := state.ExportKeyingMaterial("gc-box.v1 binding", nil, 32)
	if err != nil {
		t.Fatal(err)
	}
	if !hmac.Equal(challenge.Proof, channelAdmissionProof(p.key, "hub", p.hello.NonceB, challenge.Nonce, exporter)) {
		t.Fatal("hub proof differs from the mounted session/launch key and TLS exporter")
	}
	proof := struct {
		Proof []byte `json:"proof_b"`
	}{channelAdmissionProof(p.key, "box", challenge.Nonce, p.hello.NonceB, exporter)}
	if err := p.connection.WriteJSON(proof); err != nil {
		t.Fatal(err)
	}
	var request struct {
		ID uint64 `json:"id"`
		Op string `json:"op"`
	}
	if err := p.connection.ReadJSON(&request); err != nil || request.Op != "protocol" {
		t.Fatalf("authenticated peer did not receive protocol: %+v, %v", request, err)
	}
	return request.ID
}

func (p *channelAdmissionPeer) answer(t *testing.T, id uint64, output []byte) {
	t.Helper()
	answer := struct {
		ID   uint64 `json:"id"`
		Exit int    `json:"exit"`
		Out  []byte `json:"out"`
	}{ID: id, Out: output}
	if err := p.connection.WriteJSON(answer); err != nil {
		t.Fatal(err)
	}
}

func (p *channelAdmissionPeer) ready(t *testing.T, rig *channelAdapterRig) {
	t.Helper()
	id := p.prove(t)
	p.answer(t, id, []byte(`{"version":0,"capabilities":["proc.exec"],"locality":"remote"}`))
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	if err := rig.hub.WaitReady(ctx, p.hello.Session, p.hello.LaunchID); err != nil {
		t.Fatal(err)
	}
}

func channelAdmissionMetric(t *testing.T, reader *sdkmetric.ManualReader, name string) int64 {
	t.Helper()
	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	for _, scope := range data.ScopeMetrics {
		for _, instrument := range scope.Metrics {
			if instrument.Name != name {
				continue
			}
			if sum, ok := instrument.Data.(metricdata.Sum[int64]); ok {
				var total int64
				for _, point := range sum.DataPoints {
					total += point.Value
				}
				return total
			}
		}
	}
	t.Fatalf("composed operation did not move metric %s", name)
	return 0
}

func TestChannelProviderStaleCachedLaunchCannotDisplaceLiveReplacement(t *testing.T) {
	stale := verifierPod()
	stale.Status.Phase = corev1.PodRunning
	current := stale.DeepCopy()
	current.UID = "replacement-uid"
	current.Annotations["gc-launch-id"] = strings.Repeat("ab", 16)
	p, fake, cache, _ := informerProvider(t, stale)
	api := &channelAdmissionAPI{fakeK8sOps: fake, current: current}
	p.ops = api
	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = meter.Shutdown(context.Background()) })
	rig := newChannelAdapterRig(t, func(c *boxchannel.HubConfig) {
		c.PodSynced = func() bool { return !cache.stopped() && cache.controller.HasSynced() }
		c.VerifyPod = p.verifyChannelPod
		c.Meter = meter.Meter("provider-stale-launch")
	})
	WithChannelHub(rig.hub)(p)
	peerB := newChannelAdmissionPeer(t, rig, current)
	peerB.ready(t, rig)
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	type result struct {
		value boxchannel.ExecResult
		err   error
	}
	pending := make(chan result, 1)
	go func() {
		value, err := rig.hub.Exec(ctx, "probe", current.Annotations["gc-launch-id"], []string{"sample"}, nil)
		pending <- result{value, err}
	}()
	var command struct {
		ID uint64 `json:"id"`
		Op string `json:"op"`
	}
	if err := peerB.connection.ReadJSON(&command); err != nil || command.Op != "exec" {
		t.Fatalf("B's pending exec = %+v, %v", command, err)
	}
	peerA := newChannelAdmissionPeer(t, rig, &stale)
	_, _, err := peerA.connection.ReadMessage()
	var closed *websocket.CloseError
	if !errors.As(err, &closed) || closed.Code != websocket.ClosePolicyViolation {
		t.Fatalf("stale A hello was not refused with generic 1008: %v", err)
	}
	if got := api.gets.Load(); got != 2 {
		t.Fatalf("B admission plus stale A made %d GETs, want exactly two", got)
	}
	api.mu.Lock()
	queriedCorrectPod := len(api.names) == 2 && api.names[0] == current.Name && api.names[1] == stale.Name
	api.mu.Unlock()
	if !queriedCorrectPod {
		t.Fatal("admission queried a different pod from the candidate hello")
	}
	if got := channelAdmissionMetric(t, reader, "gc.runtime_channel.stale_launch"); got != 1 {
		t.Fatalf("stale A refusals = %d, want one", got)
	}
	peerB.answer(t, command.ID, []byte("B's pending result"))
	select {
	case got := <-pending:
		if got.err != nil || string(got.value.Stdout) != "B's pending result" {
			t.Fatalf("stale A reset B's dispatcher or failed its in-flight call: %+v, %v", got.value, got.err)
		}
	case <-ctx.Done():
		t.Fatal("B's pending call was lost after refusing stale A")
	}
	if err := cache.store.Update(current.DeepCopy()); err != nil {
		t.Fatal(err)
	}
	providerCall := make(chan error, 1)
	go func() {
		out, code, err := p.Exec(ctx, "probe", []string{"sample", "provider"})
		if err == nil && (string(out) != "provider B" || code != 0) {
			err = fmt.Errorf("provider result = %q/%d", out, code)
		}
		providerCall <- err
	}()
	if err := peerB.connection.ReadJSON(&command); err != nil || command.Op != "exec" {
		t.Fatalf("provider no longer reached the same live B: %+v, %v", command, err)
	}
	peerB.answer(t, command.ID, []byte("provider B"))
	select {
	case err := <-providerCall:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("provider did not complete over B after stale-A refusal")
	}
	if err := rig.hub.WaitReady(ctx, "probe", current.Annotations["gc-launch-id"]); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.hub.BoxSecretData("probe", current.Annotations["gc-launch-id"]); err != nil {
		t.Fatal(err)
	}
	if got := api.gets.Load(); got != 2 {
		t.Fatalf("steady provider/facade calls repeated admission GETs: %d", got)
	}
	assertChannelDidNotUseSPDY(t, fake)
}

func TestChannelProviderUnusableInformerRefusesBeforeAnyGET(t *testing.T) {
	for _, state := range []string{"cold", "unsynced", "stopped"} {
		t.Run(state, func(t *testing.T) {
			current := verifierPod()
			fake := newFakeK8sOps()
			api := &channelAdmissionAPI{fakeK8sOps: fake, current: current.DeepCopy()}
			p := newProviderWithOps(api)
			var cache *podInformer
			if state != "cold" {
				ctx, cancel := informerContext(t)
				source := newInformerSource(t, current)
				if state == "unsynced" {
					source.gate = make(chan struct{})
				}
				cache = newPodInformerRegistry().acquire(ctx, "context-a", "test-ns", source.listWatch())
				p.usePodInformer(cache)
				if state == "stopped" {
					syncInformer(ctx, t, cache)
					cancel()
					select {
					case <-cache.done():
					case <-time.After(testutil.GoroutineRaceTimeout):
						t.Fatal("informer did not stop")
					}
				}
			}
			reader := sdkmetric.NewManualReader()
			meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
			t.Cleanup(func() { _ = meter.Shutdown(context.Background()) })
			rig := newChannelAdapterRig(t, func(c *boxchannel.HubConfig) {
				c.PodSynced = func() bool { return cache != nil && !cache.stopped() && cache.controller.HasSynced() }
				c.VerifyPod = p.verifyChannelPod
				c.Meter = meter.Meter("provider-informer-gate")
			})
			peer := newChannelAdmissionPeer(t, rig, &current)
			_, _, err := peer.connection.ReadMessage()
			var closed *websocket.CloseError
			if !errors.As(err, &closed) || closed.Code != websocket.ClosePolicyViolation {
				t.Fatalf("%s informer did not refuse pre-verification admission with 1008: %v", state, err)
			}
			if gets := api.gets.Load(); gets != 0 {
				t.Fatalf("%s informer let %d GETs reach the real provider verifier", state, gets)
			}
			var data metricdata.ResourceMetrics
			if err := reader.Collect(t.Context(), &data); err != nil {
				t.Fatal(err)
			}
			var refusals int64
			for _, scope := range data.ScopeMetrics {
				for _, instrument := range scope.Metrics {
					if instrument.Name != "gc.runtime_channel.auth_failures" {
						continue
					}
					if sum, ok := instrument.Data.(metricdata.Sum[int64]); ok {
						for _, point := range sum.DataPoints {
							if class, ok := point.Attributes.Value("class"); ok && class.AsString() == "pod_cache_unsynced" {
								refusals += point.Value
							}
						}
					}
				}
			}
			if refusals != 1 {
				t.Fatalf("%s informer produced %d pod_cache_unsynced refusals, want one", state, refusals)
			}
		})
	}
}
