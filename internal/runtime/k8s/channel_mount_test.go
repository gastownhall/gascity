package k8s

import (
	"reflect"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/boxchannel"
)

// A5 fixes one Secret mode across all six identities. Kernel readability is
// measured with the real agent image in the restricted lane, not by this suite.
func channelMountIdentities() []struct {
	name     string
	security PodSecurityConfig
} {
	return []struct {
		name     string
		security PodSecurityConfig
	}{
		{name: "image or admission identity"},
		{name: "user only", security: PodSecurityConfig{RunAsUser: int64Ptr(1000550000)}},
		{name: "nonzero group", security: PodSecurityConfig{RunAsGroup: int64Ptr(2002)}},
		{name: "group zero", security: PodSecurityConfig{RunAsGroup: int64Ptr(0)}},
		{name: "fsGroup only", security: PodSecurityConfig{FSGroup: int64Ptr(3003)}},
		{name: "all identity fields", security: PodSecurityConfig{
			RunAsUser: int64Ptr(1000550000), RunAsGroup: int64Ptr(2002), FSGroup: int64Ptr(3003),
		}},
	}
}

func channelMountedSecret(t *testing.T, security PodSecurityConfig) (*corev1.SecretVolumeSource, corev1.VolumeMount) {
	t.Helper()
	pod, secret, _, _ := captureChannelLaunch(t, "city/session", runtime.Config{Command: "sample"}, security)
	for _, mount := range pod.Spec.Containers[0].VolumeMounts {
		if mount.MountPath != boxchannel.DefaultSecretDir {
			continue
		}
		for _, volume := range pod.Spec.Volumes {
			if volume.Name == mount.Name && volume.Secret != nil && volume.Secret.SecretName == secret.Name {
				return volume.Secret, mount
			}
		}
	}
	t.Fatal("agent does not mount this launch's Secret at its box input directory")
	return nil, corev1.VolumeMount{}
}

func TestChannelSecretUses0440ForEveryIdentity(t *testing.T) {
	for _, tc := range channelMountIdentities() {
		t.Run(tc.name, func(t *testing.T) {
			secret, _ := channelMountedSecret(t, tc.security)
			if secret.DefaultMode == nil {
				t.Fatal("channel Secret has no explicit defaultMode; want 0440")
			}
			if *secret.DefaultMode != 0o440 {
				t.Fatalf("channel Secret defaultMode = %#o; want 0440 for every identity", *secret.DefaultMode)
			}
		})
	}
}

func TestChannelSecretHasNoPerFileModeOverrides(t *testing.T) {
	secret, _ := channelMountedSecret(t, PodSecurityConfig{})
	for _, item := range secret.Items {
		if item.Mode != nil {
			t.Fatalf("channel Secret file %q overrides the volume mode", item.Path)
		}
	}
}

func TestChannelSecretIsMountedReadOnly(t *testing.T) {
	_, mount := channelMountedSecret(t, PodSecurityConfig{})
	if !mount.ReadOnly {
		t.Fatal("channel Secret mount is writable")
	}
}

func channelSecurityPair(t *testing.T, cfg runtime.Config, security PodSecurityConfig) (*corev1.Pod, *corev1.Pod) {
	t.Helper()
	p := newProviderWithOps(newFakeK8sOps())
	p.podSecurity = security
	off, err := buildPod("city/session", cfg, p)
	if err != nil {
		t.Fatal(err)
	}
	on, _, _, _ := captureChannelLaunch(t, "city/session", cfg, security)
	return on, off
}

func TestChannelPreservesPodIdentityAndRestrictedSecurity(t *testing.T) {
	for _, tc := range channelMountIdentities() {
		t.Run(tc.name, func(t *testing.T) {
			on, off := channelSecurityPair(t, runtime.Config{Command: "sample"}, tc.security)
			if !reflect.DeepEqual(on.Spec.SecurityContext, off.Spec.SecurityContext) {
				t.Fatal("channel changed pod UID, GID, fsGroup, supplemental groups or Restricted flags")
			}
		})
	}
}

func TestChannelPreservesContainerIdentityAndRestrictedSecurity(t *testing.T) {
	for _, tc := range channelMountIdentities() {
		t.Run(tc.name, func(t *testing.T) {
			on, off := channelSecurityPair(t, runtime.Config{Command: "sample"}, tc.security)
			if !reflect.DeepEqual(on.Spec.Containers[0].SecurityContext, off.Spec.Containers[0].SecurityContext) {
				t.Fatal("channel changed container identity, non-root, privilege escalation or capabilities")
			}
		})
	}
}

func TestChannelAddsNoOwnershipInitContainer(t *testing.T) {
	for _, workDir := range []string{"", "/workspace/project"} {
		t.Run("workdir="+workDir, func(t *testing.T) {
			on, off := channelSecurityPair(t, runtime.Config{Command: "sample", WorkDir: workDir}, PodSecurityConfig{})
			if !reflect.DeepEqual(on.Spec.InitContainers, off.Spec.InitContainers) {
				t.Fatal("channel added or changed an init container")
			}
		})
	}
}

func TestChannelAddsNoOwnershipLifecycleHook(t *testing.T) {
	on, off := channelSecurityPair(t, runtime.Config{Command: "sample"}, PodSecurityConfig{})
	if !reflect.DeepEqual(on.Spec.Containers[0].Lifecycle, off.Spec.Containers[0].Lifecycle) {
		t.Fatal("channel added or changed a container lifecycle hook")
	}
}

func TestChannelRunsBoxDirectlyUnderTiniWithoutAnOwnershipCommand(t *testing.T) {
	on, off := channelSecurityPair(t, runtime.Config{Command: "sample"}, PodSecurityConfig{})
	command := on.Spec.Containers[0].Command
	separator := slices.Index(command, "--")
	wantChild := append([]string{"/usr/local/bin/gc", "box-agent", "serve", "--"}, off.Spec.Containers[0].Command...)
	if len(command) == 0 || command[0] != "/usr/bin/tini" || separator < 1 || !slices.Equal(command[separator+1:], wantChild) {
		t.Fatalf("channel supervision command = %q; want tini directly supervising the box and legacy shell", command)
	}
}
