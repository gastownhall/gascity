package main

import (
	"context"
	"sync/atomic"

	sessionk8s "github.com/gastownhall/gascity/internal/runtime/k8s"
)

// enableK8sPodInformer is the controller's opt-in to the shared K8s pod
// informer. Only the two controller entry points call it (doStartStandalone in
// controller mode and startOneCity); CLI helpers, one-shot starts and pollers
// construct providers that read the API server directly. Tests replace it.
var enableK8sPodInformer = sessionk8s.EnablePodInformer

// leaseK8sPodInformer opts the process into the pod informer when enabled and
// returns the lease's two ends. release cancels the informer's context unless
// adopt has handed its lifetime to another context; call it with defer so every
// early return stops the informer. adopt ties the informer to ownerCtx, so it
// ends with the owner.
func leaseK8sPodInformer(enabled bool) (adopt func(ownerCtx context.Context), release func()) {
	if !enabled {
		return func(context.Context) {}, func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	enableK8sPodInformer(ctx)
	var adopted atomic.Bool
	adopt = func(ownerCtx context.Context) {
		adopted.Store(true)
		context.AfterFunc(ownerCtx, cancel)
	}
	release = func() {
		if !adopted.Load() {
			cancel()
		}
	}
	return adopt, release
}
