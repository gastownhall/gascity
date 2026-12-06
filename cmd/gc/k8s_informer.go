package main

import sessionk8s "github.com/gastownhall/gascity/internal/runtime/k8s"

// enableK8sPodInformer is the controller's injectable opt-in. Wiring is left
// to the builder; the RED test exercises both real controller entry paths.
var enableK8sPodInformer = sessionk8s.EnablePodInformer
