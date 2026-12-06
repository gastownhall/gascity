package main

import sessionk8s "github.com/gastownhall/gascity/internal/runtime/k8s"

// enableK8sPodInformer is the controller's opt-in to the shared K8s pod
// informer. Only the two controller entry points call it (doStartStandalone in
// controller mode and startOneCity); CLI helpers, one-shot starts and pollers
// construct providers that read the API server directly. Tests replace it.
var enableK8sPodInformer = sessionk8s.EnablePodInformer
