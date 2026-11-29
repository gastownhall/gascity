#!/bin/sh
# controller-entrypoint.sh — start the Gas City controller inside its pod.
#
# /city is a PersistentVolumeClaim, so the city's runtime state (.gc) survives
# pod restarts. The one decision made here is whether that state exists:
#
#   /city/.gc present  — retained state. Start the controller on it; never
#                        re-initialize, repair or wait.
#   /city/.gc absent   — first start. Wait for the deploy script's completion
#                        fence, then `gc init --from <stage>` once.
#
# The definition is staged outside /city (default /tmp/gc-controller-stage) by
# `gc-controller-k8s deploy`, which writes the fence file last. The workspace
# name arrives in GC_CONTROLLER_CITY_NAME; this script never parses TOML.
#
# Residual: a pod killed between `gc init` creating .gc and finishing leaves a
# partial /city/.gc, which the next start treats as retained state. Recovery is
# deleting the PVC (kubectl delete pvc <name>) and deploying again.
#
# The defaults below must match STAGE_DIR/STAGE_FENCE in gc-controller-k8s.

set -eu

city="${GC_CONTROLLER_CITY_DIR:-/city}"
stage="${GC_CONTROLLER_STAGE_DIR:-/tmp/gc-controller-stage}"
fence="${GC_CONTROLLER_STAGE_FENCE:-/tmp/gc-controller-stage.ready}"

if [ -d "$city/.gc" ]; then
  echo "controller: existing state"
  exec gc start --foreground "$city"
fi

echo "controller: init from stage"
name="${GC_CONTROLLER_CITY_NAME:?GC_CONTROLLER_CITY_NAME is required to initialize a new city}"
while [ ! -f "$fence" ]; do sleep 1; done
gc init --from "$stage" "$city" --no-start --skip-provider-readiness --name "$name"

# Handshake with the deploy script's bead bootstrap (removed by the follow-up
# that drops init_controller_beads).
touch "$city/.gc-init-done"
while [ ! -f "$city/.gc-start" ]; do sleep 0.5; done
exec gc start --foreground "$city"
