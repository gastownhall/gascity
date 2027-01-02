package k8s

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	execerr "k8s.io/client-go/util/exec"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/boxchannel"
)

// launchIDAnnotation marks a pod launched with the runtime channel and names
// its launch. A pod without it is a legacy pod and keeps the SPDY transport.
const launchIDAnnotation = "gc-launch-id"

// channelSecretPrefix names a launch's Secret: the prefix plus the launch id.
// The raw session never appears in a resource name.
const channelSecretPrefix = "gc-box-"

// tiniPath is the init that reaps children and forwards signals; the box
// agent runs beneath it so the legacy command's own PID 1 duties stay intact.
const tiniPath = "/usr/bin/tini"

// channelCleanupTimeout bounds the fresh-context cleanup of a failed launch.
const channelCleanupTimeout = 30 * time.Second

// podCauseTimeout bounds the one pod read that explains a missed connection.
const podCauseTimeout = 10 * time.Second

var canonicalLaunchID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// podLaunch is one pod creation's channel identity. The zero value is a
// legacy launch: no Secret, no wait, SPDY everywhere.
type podLaunch struct {
	id         string
	session    string
	secretName string
	secret     *corev1.Secret // as the API stored it, for the owner update
}

func (l *podLaunch) channel() bool { return l != nil && l.id != "" }

func channelSecretName(launchID string) string { return channelSecretPrefix + launchID }

func newLaunchID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generating launch id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// verifyChannelPod answers the hub's one admission question about a candidate
// hello with one direct consistent GET. The informer is never read: a cached
// pod could be a launch behind, and admission must not outlive the pod.
func (p *Provider) verifyChannelPod(ctx context.Context, podName, podUID, launchID string) (bool, error) {
	pod, err := p.ops.getPod(ctx, podName)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("reading pod %s to verify a runtime channel hello: %w", podName, err)
	}
	if pod.DeletionTimestamp != nil {
		return false, nil
	}
	return string(pod.UID) == podUID && pod.Annotations[launchIDAnnotation] == launchID, nil
}

// execSteady is the one transport selector for steady-state operations. A pod
// without a launch marker is legacy and runs over SPDY exactly as before. A
// marked pod runs only over its box's authenticated connection; if that is
// not available the answer is unavailability, never an apiserver exec.
func (p *Provider) execSteady(ctx context.Context, pod *corev1.Pod, argv []string) (string, error) {
	launchID, marked := pod.Annotations[launchIDAnnotation]
	if !marked {
		return p.ops.execInPod(ctx, pod.Name, "agent", argv, nil)
	}
	if !canonicalLaunchID.MatchString(launchID) {
		return "", fmt.Errorf("exec in pod %s: %w: the pod's launch marker is malformed", pod.Name, runtime.ErrRuntimeUnavailable)
	}
	if p.channelHub == nil {
		return "", fmt.Errorf("exec in pod %s: %w: the pod was launched with the runtime channel and this process has no hub; run the operation from the city's controller", pod.Name, runtime.ErrRuntimeUnavailable)
	}
	session := pod.Labels["gc-session"]
	res, err := p.channelHub.Exec(ctx, session, launchID, argv, nil)
	if err != nil {
		p.noteChannelOverflow(session, err)
		return "", fmt.Errorf("exec in pod %s: %w: %w", pod.Name, runtime.ErrRuntimeUnavailable, err)
	}
	out := string(res.Stdout)
	if res.Exit == 0 {
		return out, nil
	}
	exit := execerr.CodeExitError{Err: fmt.Errorf("command terminated with exit code %d", res.Exit), Code: res.Exit}
	if msg := strings.TrimSpace(string(res.Stderr)); msg != "" {
		return out, fmt.Errorf("exec in pod %s: %s: %w", pod.Name, msg, exit)
	}
	return out, fmt.Errorf("exec in pod %s: %w", pod.Name, exit)
}

// noteChannelOverflow logs a session's first output overflow, class text only.
// Later overflows of the same session are counted by the hub's meter alone.
func (p *Provider) noteChannelOverflow(session string, err error) {
	if !strings.Contains(err.Error(), "output_too_large") {
		return
	}
	if _, seen := p.channelOverflowLogged.LoadOrStore(session, struct{}{}); seen {
		return
	}
	_, _ = fmt.Fprintf(p.stderr, "gc: runtime channel output_too_large for session %q; best-effort reads return empty\n", session)
}

// beginChannelLaunch decides the launch's transport. Without a hub the launch
// is legacy and pod is untouched. With one it creates the launch Secret and
// rewrites pod to mount it and run the box agent.
func (p *Provider) beginChannelLaunch(ctx context.Context, name string, pod *corev1.Pod) (*podLaunch, error) {
	if p.channelHub == nil {
		return &podLaunch{}, nil
	}
	id, err := newLaunchID()
	if err != nil {
		return nil, err
	}
	session := SanitizeLabel(name)
	data, err := p.channelHub.BoxSecretData(session, id)
	if err != nil {
		return nil, fmt.Errorf("deriving the runtime channel Secret for session %q: %w", name, err)
	}
	secrets, ok := p.ops.(secretOps)
	if !ok {
		return nil, fmt.Errorf("creating the runtime channel Secret for session %q: this provider's Kubernetes access cannot write Secrets", name)
	}
	l := &podLaunch{id: id, session: session, secretName: channelSecretName(id)}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      l.secretName,
			Namespace: p.namespace,
			Labels:    map[string]string{"app": "gc-agent", "gc-session": session},
		},
		Type: corev1.SecretTypeOpaque,
		Data: data,
	}
	stored, err := secrets.createSecret(ctx, secret)
	if err != nil {
		var status apierrors.APIStatus
		if !errors.As(err, &status) {
			// The API never answered, so the Secret may exist. Remove it.
			p.cleanupLaunch("", l, false)
		}
		return nil, fmt.Errorf("creating the runtime channel Secret for session %q: %w", name, err)
	}
	l.secret = stored
	applyChannelLaunch(pod, l)
	return l, nil
}

// createLaunchedPod creates the launch's pod. A channel launch first creates
// its Secret and, once the API has assigned the pod a UID, makes the pod the
// Secret's owner. A failure here has already removed whatever it created.
func (p *Provider) createLaunchedPod(ctx context.Context, name string, pod *corev1.Pod) (*podLaunch, error) {
	launch, err := p.beginChannelLaunch(ctx, name, pod)
	if err != nil {
		return nil, err
	}
	created, err := p.ops.createPod(ctx, pod)
	if err != nil {
		p.cleanupLaunch(pod.Name, launch, false)
		return nil, fmt.Errorf("creating pod for session %q: %w", name, err)
	}
	if launch.channel() {
		if err := p.ownChannelSecret(ctx, launch, created); err != nil {
			p.cleanupLaunch(pod.Name, launch, true)
			return nil, fmt.Errorf("assigning the runtime channel Secret to the pod of session %q: %w", name, err)
		}
	}
	return launch, nil
}

// connectChannel waits for the launch's box, then answers the startup
// dialogs through it, and reports whether the initial nudge may follow. A
// failure has already removed the pod and its Secret.
func (p *Provider) connectChannel(ctx context.Context, name, podName string, cfg runtime.Config, l *podLaunch, cleanup func(string)) (bool, error) {
	if err := p.awaitChannel(ctx, name, podName, l); err != nil {
		cleanup("runtime channel did not connect")
		return false, err
	}
	return p.answerStartupDialogs(ctx, name, cfg, cleanup)
}

// ownChannelSecret makes the created pod the Secret's only owner, so the
// garbage collector removes the Secret with the pod. The owner reference
// carries no blockOwnerDeletion: that would need the pods/finalizers
// permission this controller does not hold.
func (p *Provider) ownChannelSecret(ctx context.Context, l *podLaunch, created *corev1.Pod) error {
	owned := l.secret.DeepCopy()
	owned.OwnerReferences = []metav1.OwnerReference{{APIVersion: "v1", Kind: "Pod", Name: created.Name, UID: created.UID}}
	secrets, ok := p.ops.(secretOps)
	if !ok {
		return errors.New("this provider's Kubernetes access cannot write Secrets")
	}
	_, err := secrets.updateSecret(ctx, owned)
	return err
}

// cleanupLaunch removes what a failed Start created, on a context that
// survives the caller's cancellation.
func (p *Provider) cleanupLaunch(podName string, l *podLaunch, deletePod bool) {
	ctx, cancel := context.WithTimeout(context.Background(), channelCleanupTimeout)
	defer cancel()
	if deletePod {
		_ = p.ops.deletePod(ctx, podName, 5)
	}
	if secrets, ok := p.ops.(secretOps); ok && l.channel() {
		_ = secrets.deleteSecret(ctx, l.secretName)
	}
}

// deleteLaunchSecret removes the launch Secret of a pod being stopped. The
// name derives from the pod's launch marker; no Secret is read or listed. A
// Secret that is already gone is not an error.
func (p *Provider) deleteLaunchSecret(ctx context.Context, pod *corev1.Pod) error {
	launchID, marked := pod.Annotations[launchIDAnnotation]
	if !marked || !canonicalLaunchID.MatchString(launchID) {
		return nil
	}
	secrets, ok := p.ops.(secretOps)
	if !ok {
		return fmt.Errorf("deleting runtime channel Secret of pod %q: this provider's Kubernetes access cannot write Secrets", pod.Name)
	}
	if err := secrets.deleteSecret(ctx, channelSecretName(launchID)); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting runtime channel Secret of pod %q: %w", pod.Name, err)
	}
	return nil
}

// awaitChannel blocks until the launch's box has authenticated and declared
// its protocol. The configured window bounds only this wait; with none, the
// caller's context is the only bound and its cause is returned unchanged.
func (p *Provider) awaitChannel(ctx context.Context, name, podName string, l *podLaunch) error {
	waitCtx := ctx
	if p.channelWindow > 0 {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(ctx, p.channelWindow)
		defer cancel()
	}
	err := p.channelHub.WaitReady(waitCtx, l.session, l.id)
	if err == nil {
		return nil
	}
	if p.channelWindow > 0 && ctx.Err() == nil && errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("session %q: %s", name, p.channelTimeoutReason(ctx, podName))
	}
	return fmt.Errorf("waiting for the runtime channel of session %q: %w", name, err)
}

// channelTimeoutReason explains a missed first connection, preferring what
// the pod itself reports over the generic guidance.
func (p *Provider) channelTimeoutReason(ctx context.Context, podName string) string {
	readCtx, cancel := context.WithTimeout(ctx, podCauseTimeout)
	defer cancel()
	if pod, err := p.ops.getPod(readCtx, podName); err == nil {
		if cause := podStartCause(pod); cause != "" {
			return cause
		}
	}
	return fmt.Sprintf("the box agent did not connect within %s: check pod egress to the hub endpoint and that the image carries this gc version", p.channelWindow)
}

// podStartCause names why a pod's agent container is not running: a terminated
// exit, a waiting reason, or an unschedulable pod. It is empty when the pod
// reports none.
func podStartCause(pod *corev1.Pod) string {
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name != "agent" {
			continue
		}
		if t := cs.State.Terminated; t != nil {
			return fmt.Sprintf("the agent container terminated before the box connected: %s (exit code %d): %s", t.Reason, t.ExitCode, t.Message)
		}
		if w := cs.State.Waiting; w != nil {
			return fmt.Sprintf("the agent container is waiting and the box has not connected: %s: %s", w.Reason, w.Message)
		}
	}
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse {
			return fmt.Sprintf("the pod was not scheduled and the box has not connected: %s: %s", c.Reason, c.Message)
		}
	}
	return ""
}

// applyChannelLaunch rewrites a built pod to run the box agent as the legacy
// command's supervisor and to mount this launch's inputs: the Secret holding
// the derived key, and the pod's own identity through the downward API. The
// legacy command and Args pass through unchanged after the "--".
func applyChannelLaunch(pod *corev1.Pod, l *podLaunch) {
	if pod.Annotations == nil {
		pod.Annotations = map[string]string{}
	}
	pod.Annotations[launchIDAnnotation] = l.id
	mode := int32(0o440)
	pod.Spec.Volumes = append(pod.Spec.Volumes,
		corev1.Volume{Name: "gc-box-secret", VolumeSource: corev1.VolumeSource{
			Secret: &corev1.SecretVolumeSource{SecretName: l.secretName, DefaultMode: &mode},
		}},
		corev1.Volume{Name: "gc-box-podinfo", VolumeSource: corev1.VolumeSource{
			DownwardAPI: &corev1.DownwardAPIVolumeSource{Items: []corev1.DownwardAPIVolumeFile{
				podInfoItem("session", "metadata.labels['gc-session']"),
				podInfoItem("launch_id", "metadata.annotations['gc-launch-id']"),
				podInfoItem("pod_name", "metadata.name"),
				podInfoItem("pod_uid", "metadata.uid"),
			}},
		}},
	)
	for i := range pod.Spec.Containers {
		c := &pod.Spec.Containers[i]
		if c.Name != "agent" {
			continue
		}
		c.VolumeMounts = append(c.VolumeMounts,
			corev1.VolumeMount{Name: "gc-box-secret", MountPath: boxchannel.DefaultSecretDir, ReadOnly: true},
			corev1.VolumeMount{Name: "gc-box-podinfo", MountPath: boxchannel.DefaultPodInfoDir, ReadOnly: true},
		)
		wrapped := []string{tiniPath, "--", boxchannel.AgentBinaryPath, "box-agent", "serve", "--"}
		c.Command = append(wrapped, c.Command...)
	}
}

func podInfoItem(path, field string) corev1.DownwardAPIVolumeFile {
	return corev1.DownwardAPIVolumeFile{Path: path, FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: field}}
}

// ChannelBinding connects a hub to the provider that serves its pods when the
// two cannot be built in dependency order: the hub's callbacks need the
// provider's pod cache and Kubernetes access, and the provider needs the hub.
// The hub is built with the binding's PodSynced and VerifyPod; the provider is
// built with its Option. Until a provider is bound, PodSynced is false, so the
// hub refuses every connection before any verification.
type ChannelBinding struct {
	mu sync.RWMutex
	p  *Provider
}

// NewChannelBinding returns a binding with no provider.
func NewChannelBinding() *ChannelBinding { return &ChannelBinding{} }

// Option gives the provider it is applied to hub. A provider that reads the
// shared pod cache also becomes the one the hub's callbacks answer for; a
// provider without it (a status or one-shot reader) only routes through the
// hub and leaves the binding alone, so it can never unsync the gate.
func (b *ChannelBinding) Option(hub *boxchannel.Hub) Option {
	return func(p *Provider) {
		WithChannelHub(hub)(p)
		if p.informer == nil {
			return
		}
		b.mu.Lock()
		b.p = p
		b.mu.Unlock()
	}
}

func (b *ChannelBinding) provider() *Provider {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.p
}

// PodSynced reports whether the bound provider's pod cache is synced and
// running. It is the hub's PodSynced callback.
func (b *ChannelBinding) PodSynced() bool {
	p := b.provider()
	if p == nil || p.informer == nil {
		return false
	}
	return !p.informer.stopped() && p.informer.controller.HasSynced()
}

// VerifyPod is the hub's VerifyPod callback: it answers for the bound
// provider, and refuses while none is bound.
func (b *ChannelBinding) VerifyPod(ctx context.Context, podName, podUID, launchID string) (bool, error) {
	p := b.provider()
	if p == nil {
		return false, errors.New("runtime channel hub is not bound to a provider")
	}
	return p.verifyChannelPod(ctx, podName, podUID, launchID)
}
