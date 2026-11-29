#!/usr/bin/env bash
# harness.sh - bring up a kind cluster, build and push the contrib/k8s images,
# apply contrib/k8s, run a gascity city whose sessions are pods, sling ONE bead,
# verify on the host that this exact bead closed, and tear down only what this
# run created. It writes a durable report (report.json) either way.
#
# Ported from the investigator's harness (ga-61pa5gih, k8s baseline; plan epic
# gm-oq61pu), the ONE existing artifact. Changes from that artifact:
#   - no PID files or pid records: processes are found in the process table,
#     scoped by this run's unique state path (down)
#   - a unique per-run identity names the cluster and registry; a pre-existing
#     cluster or registry is refused, never reused
#   - report.json (gascity.k8s-kind-smoke.report/v1) is written from an EXIT /
#     TERM / INT trap, with sanitized diagnostics, stage timings, the cleanup
#     result, and mode-aware workaround accounting (report.py)
#   - closure is verified on the host with `gc bd show <id> --json` (id match
#     and status closed); the pod's own claim of success is not evidence
#   - the node image is pinned by digest; installs are skipped when a tool is
#     already present; INJECT_FAILURE and HARNESS_WORKAROUNDS_OFF exist for
#     proving the report and the workaround inventory
#
# Usage:  harness.sh all          # preflight up build push deploy city smoke, then down + report
#         harness.sh up|build|push|deploy|city|smoke|down|status|report
#
# Everything is configured by environment; no prompts. State lives under
# $HARNESS_STATE (never /tmp: hosts sweep it daily). Exit 0 only when the slung
# bead is verified closed AND cleanup of everything this run made succeeded.
#
# SMOKE_AGENT=probe (default) runs a deterministic, LLM-free shell agent: it
# claims routed work with `gc hook --claim` inside its pod and closes it with
# bd. It needs no credentials. SMOKE_AGENT=claude runs the example coder agent;
# it needs CLAUDE_CREDENTIALS_JSON (its refresh token is removed before it
# enters the cluster) and spends model tokens; this lane never runs it.
#
# Each accommodation for a gascity defect is marked with a WORKAROUND marker:
# the word, then the id (and optionally a source location) in parentheses. The
# ids are exactly the entries of workaround-inventory.json; report.py refuses
# a mismatch, and derive-markers.py lists them. HARNESS_WORKAROUNDS_OFF=<id>,..
# switches blocks off: a run that still passes with one off, and exercised its
# path, is the removal proof the report records.
set -Eeuo pipefail

# ---------------------------------------------------------------- settings
KIND_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SELF="$KIND_DIR/$(basename "${BASH_SOURCE[0]}")"
GASCITY_SRC="${GASCITY_SRC:-$(git rev-parse --show-toplevel 2>/dev/null || pwd)}"
HARNESS_STATE="${HARNESS_STATE:-/var/tmp/gc-k8s-harness-${USER:-ci}}"
HARNESS_REPORT_DIR="${HARNESS_REPORT_DIR:-$HARNESS_STATE/report}"
NAMESPACE=gc                                           # contrib/k8s hard-codes "gc"
REGISTRY_PORT="${REGISTRY_PORT:-5001}"
DOLT_PF_PORT="${DOLT_PF_PORT:-13307}"
API_PORT="${API_PORT:-19443}"                          # the city controller API (loopback)
SMOKE_AGENT="${SMOKE_AGENT:-probe}"                    # probe | claude
SMOKE_TIMEOUT="${SMOKE_TIMEOUT:-300}"                  # seconds for the slung bead to close
INJECT_FAILURE="${INJECT_FAILURE:-none}"               # none | smoke | before-report
HARNESS_WORKAROUNDS_OFF="${HARNESS_WORKAROUNDS_OFF:-}" # comma-separated inventory ids
KIND_VERSION="${KIND_VERSION:-v0.33.0}"
KIND_SHA256="${KIND_SHA256:-aee6151561422756b764a4ae28e7f44cda5af5a9eead3cc9985112b1de8d8e0d}"   # kind-linux-amd64
KUBECTL_VERSION="${KUBECTL_VERSION:-v1.37.3}"
KUBECTL_SHA256="${KUBECTL_SHA256:-9a1b55af2795b25dd288dbef62387db9b5530087ab918d28c6ad067f2e3cb07c}" # linux/amd64
NODE_IMAGE="${NODE_IMAGE:-kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5}"
SKIP_BUILD="${SKIP_BUILD:-0}"                          # 1 = images gc-agent-base etc. already built locally
# KEEP=1 skips teardown; KEEP_IMAGES=1 keeps the images this run built.

if [ -z "${KIND_EXPERIMENTAL_PROVIDER:-}" ]; then
  if command -v podman >/dev/null 2>&1 && ! docker info >/dev/null 2>&1; then
    export KIND_EXPERIMENTAL_PROVIDER=podman
  else
    export KIND_EXPERIMENTAL_PROVIDER=docker
  fi
fi
ENGINE="${ENGINE:-$KIND_EXPERIMENTAL_PROVIDER}"         # podman | docker, for builds/push

BIN="$HARNESS_STATE/bin"; LOGS="$HARNESS_STATE/logs"; RUN="$HARNESS_STATE/run"
CREATED="$HARNESS_STATE/created.list"                   # what down may remove
export KUBECONFIG="$RUN/kubeconfig"
export PATH="$BIN:$PATH"
CITY="$RUN/city"; GCHOME="$RUN/gchome"; GCUSERHOME="$RUN/home"
INVENTORY="$KIND_DIR/workaround-inventory.json"

# Run identity. In CI it is the workflow run and attempt; locally it is random
# and remembered in the state dir so the stage subcommands share it.
if [ -n "${GITHUB_RUN_ID:-}" ]; then
  RUN_ID="${GITHUB_RUN_ID}-${GITHUB_RUN_ATTEMPT:-1}"
elif [ -s "$RUN/run-id" ]; then
  RUN_ID="$(cat "$RUN/run-id")"
else
  RUN_ID="l$$-${RANDOM}${RANDOM}"
fi
RUN_ID="$(printf '%s' "$RUN_ID" | tr -c 'A-Za-z0-9-\n' '-' | tr 'A-Z' 'a-z')"
HARNESS_NAME="${HARNESS_NAME:-gck8s-${RUN_ID}}"        # kind cluster name
REGISTRY_NAME="${REGISTRY_NAME:-${HARNESS_NAME}-registry}"
RUN_TAG="${RUN_TAG:-r${RUN_ID}}"
REG="localhost:${REGISTRY_PORT}"

CMD="${1:-all}"
CURRENT=""          # the stage in progress; non-empty at exit means it did not finish
FAILED_STAGE=""

log()  { printf '%s [harness] %s\n' "$(date -u +%H:%M:%S)" "$*" >&2; }
die()  { log "FAIL: $*"; exit 1; }
made() { printf '%s\n' "$*" >> "$CREATED"; }            # record a thing this run created
was_made() { grep -qxF "$*" "$CREATED" 2>/dev/null; }
# nap sleeps in real time with a shell builtin: polls must not depend on a
# sleep binary, and deadlines use $SECONDS, not the date command.
nap() { read -rt "$1" <> <(:) 2>/dev/null || true; }

# redact masks credential-looking values in diagnostics before they leave the
# state dir: NAME=value pairs whose name mentions a token or secret, JSON and
# kubeconfig token fields, and model API keys.
redact() {
  sed -E \
    -e 's/([A-Za-z0-9_]*(TOKEN|SECRET|PASSWORD|CREDENTIAL|API_KEY)[A-Za-z0-9_]*)=[^[:space:]"'"'"']+/\1=REDACTED/g' \
    -e 's/("[A-Za-z-]*([Tt]oken|[Pp]assword|key-data|certificate-data|authority-data)"[[:space:]]*:[[:space:]]*")[^"]*"/\1REDACTED"/g' \
    -e 's/(([Tt]oken|password|client-key-data|client-certificate-data):[[:space:]]*)[^[:space:]]+/\1REDACTED/g' \
    -e 's/sk-ant-[A-Za-z0-9_-]+/sk-ant-REDACTED/g'
}

# wa_on says whether workaround <id> is applied, and records that the decision
# (so the path) was reached: report.py turns that into removal evidence.
wa_quiet() { case ",${HARNESS_WORKAROUNDS_OFF}," in *",$1,"*) return 1 ;; esac; return 0; }
wa_on() {
  local on=1; wa_quiet "$1" || on=0
  printf '%s\t%s\n' "$1" "$on" >> "$RUN/evidence.tsv"
  [ "$on" = 1 ]
}

mkdirs() {
  mkdir -p "$BIN" "$LOGS" "$RUN" "$GCHOME" "$GCUSERHOME" "$HARNESS_REPORT_DIR"
  [ -s "$RUN/run-id" ] || printf '%s\n' "$RUN_ID" > "$RUN/run-id"
  # /var/tmp is swept after 30 idle days and the scratch reaper takes unmarked
  # dirs after 7; the marker (with text) keeps the state for the run's owner.
  [ -s "$HARNESS_STATE/.gc-no-reap" ] || printf 'gascity k8s kind harness state (%s); delete when done\n' "$HARNESS_NAME" > "$HARNESS_STATE/.gc-no-reap"
  touch "$CREATED"
}

# gc runs with a scratch HOME/GC_HOME and none of the caller's GC_*/BEADS_*
# variables, so it can never touch a live city on the same host. kind and the
# container engine keep the real HOME (rootless podman storage lives there).
gcx() {
  local -a extra=()
  local image="$REG/gc-agent:$RUN_TAG"
  wa_quiet pullalways || image="gc-agent:latest"
  # WORKAROUND(session-k8s-env, cmd/gc/runtime_registry.go): [session.k8s] in
  # city.toml is ignored; the provider reads only GC_K8S_* from its environment.
  if wa_quiet session-k8s-env; then
    extra=(GC_K8S_IMAGE="$image" GC_K8S_NAMESPACE="$NAMESPACE")
  fi
  env -i HOME="$GCUSERHOME" USER="${USER:-ci}" LANG=C.UTF-8 TERM=xterm-256color \
    PATH="$GASCITY_SRC:$BIN:/usr/local/bin:/usr/bin:/bin" \
    GC_HOME="$GCHOME" KUBECONFIG="$KUBECONFIG" GC_DISABLE_USAGE_METRICS=1 \
    "${extra[@]}" "$@"
}

# ---------------------------------------------------------------- records
reset_records() {
  : > "$RUN/stages.tsv"; : > "$RUN/evidence.tsv"; : > "$RUN/versions.tsv"
  rm -f "$RUN/smoke.env" "$RUN/cleanup.env" "$RUN/cleanup.leftovers" "$RUN/outcome.env"
}
stage_done() { printf '%s\t%s\t%s\n' "$1" "$2" "$3" >> "$RUN/stages.tsv"; }
# stage runs one stage function. errexit stays live inside it (it is not in an
# if/|| context), so any failing command ends the run; the EXIT trap then
# records the stage as failed because CURRENT is still set.
stage() {
  CURRENT="$1"; local t0=$SECONDS
  "$@"
  stage_done "$1" pass $(( SECONDS - t0 ))
  CURRENT=""
}
record_version() { printf '%s\t%s\n' "$1" "$2" >> "$RUN/versions.tsv"; }

# ---------------------------------------------------------------- tools
need_tool() { # name url sha256
  local name=$1 url=$2 sum=$3
  if [ -x "$BIN/$name" ] && echo "$sum  $BIN/$name" | sha256sum -c --status; then return; fi
  command -v curl >/dev/null || die "missing curl (needed to install $name)"
  log "installing $name from $url"
  curl -fsSL --retry 3 -o "$BIN/$name.tmp" "$url"
  echo "$sum  $BIN/$name.tmp" | sha256sum -c --status || die "$name sha256 mismatch"
  chmod 0755 "$BIN/$name.tmp"; mv -f "$BIN/$name.tmp" "$BIN/$name"
}
tools() {
  [ "${TOOLS_READY:-0}" = 1 ] && return
  TOOLS_READY=1
  need_tool kind "https://github.com/kubernetes-sigs/kind/releases/download/${KIND_VERSION}/kind-linux-amd64" "$KIND_SHA256"
  need_tool kubectl "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/amd64/kubectl" "$KUBECTL_SHA256"
  for t in python3 git "$ENGINE"; do command -v "$t" >/dev/null || die "missing $t"; done
  # gc on the host controller needs the pinned bd and dolt; install them with the
  # repo's own CI installers (checksum-pinned) so the run does not depend on
  # whatever happens to be on the caller's PATH. Present tools are kept.
  ( cd "$GASCITY_SRC" && . ./deps.env
    [ -x "$BIN/bd" ] || BD_INSTALL_BIN_DIR="$BIN" .github/scripts/install-bd-archive.sh "$BD_VERSION" >"$LOGS/install-bd.log" 2>&1 || { cat "$LOGS/install-bd.log" >&2; exit 1; }
    [ -x "$BIN/dolt" ] || DOLT_INSTALL_BIN_DIR="$BIN" .github/scripts/install-dolt-archive.sh "$DOLT_VERSION" >"$LOGS/install-dolt.log" 2>&1 || { cat "$LOGS/install-dolt.log" >&2; exit 1; }
  ) || die "installing bd/dolt"
  [ -x "$BIN/bd" ] || die "bd is not installed under $BIN"
  record_version kind "$(kind version 2>/dev/null | head -1 || true)"
  record_version kubectl "$(kubectl version --client 2>/dev/null | head -1 || true)"
  record_version engine "$ENGINE $("$ENGINE" --version 2>/dev/null | head -1 || true)"
  record_version node_image "$NODE_IMAGE"
}

# ---------------------------------------------------------------- preflight
preflight() {
  mkdirs
  local id known
  known=$(python3 -c 'import json,sys; print(" ".join(e["id"] for e in json.load(open(sys.argv[1]))["entries"]))' "$INVENTORY") \
    || die "cannot read $INVENTORY"
  for id in $(printf '%s' "$HARNESS_WORKAROUNDS_OFF" | tr ',' ' '); do
    case " $known " in *" $id "*) ;; *) die "HARNESS_WORKAROUNDS_OFF names unknown workaround $id" ;; esac
  done
  case "$SMOKE_AGENT" in probe|claude) ;; *) die "SMOKE_AGENT must be probe or claude, got $SMOKE_AGENT" ;; esac
  case "$INJECT_FAILURE" in none|smoke|before-report) ;; *) die "INJECT_FAILURE must be none, smoke or before-report, got $INJECT_FAILURE" ;; esac
  if [ "$SMOKE_AGENT" = claude ]; then
    [ -f "${CLAUDE_CREDENTIALS_JSON:-}" ] || die "SMOKE_AGENT=claude needs CLAUDE_CREDENTIALS_JSON"
  fi
  if [ -s "$CREATED" ]; then die "$CREATED lists resources from an earlier run; run '$0 down' first"; fi
  tools
}

# ---------------------------------------------------------------- up
up() {
  mkdirs; tools
  local use_registry=0
  wa_on pullalways && use_registry=1
  # Refuse anything that existed before this run: the harness only ever deletes
  # what it created, so it must also never adopt what it did not.
  if kind get clusters 2>/dev/null | grep -qxF "$HARNESS_NAME"; then
    die "cluster $HARNESS_NAME already exists; refusing to reuse a cluster this run does not own"
  fi
  if [ "$use_registry" = 1 ] && "$ENGINE" inspect "$REGISTRY_NAME" >/dev/null 2>&1; then
    die "registry $REGISTRY_NAME already exists; refusing to reuse a registry this run does not own"
  fi
  # Images pulled here (node image, registry:2) are recorded like build's.
  "$ENGINE" images -q --no-trunc | sort -u > "$RUN/images-before-up"
  # WORKAROUND(pullalways, internal/runtime/k8s/pod.go:441): the agent container is
  # hard-coded PullAlways, so kind-loaded images never start. Serve images from a
  # local registry the nodes can pull from (kind's documented local-registry recipe).
  if [ "$use_registry" = 1 ]; then
    cat > "$RUN/kind.yaml" <<EOF
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
containerdConfigPatches:
- |-
  [plugins."io.containerd.grpc.v1.cri".registry]
    config_path = "/etc/containerd/certs.d"
EOF
  else
    printf 'kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\n' > "$RUN/kind.yaml"
  fi
  made "cluster $HARNESS_NAME"
  kind create cluster --name "$HARNESS_NAME" --image "$NODE_IMAGE" --config "$RUN/kind.yaml" \
    --kubeconfig "$KUBECONFIG" --wait 5m >"$LOGS/kind-create.log" 2>&1 || { cat "$LOGS/kind-create.log" >&2; die "kind create"; }
  if [ "$use_registry" = 1 ]; then
    made "registry $REGISTRY_NAME"
    if [ "$ENGINE" = podman ]; then
      podman run -d --name "$REGISTRY_NAME" --network kind -p "127.0.0.1:${REGISTRY_PORT}:5000" docker.io/library/registry:2 >/dev/null
    else
      docker run -d --name "$REGISTRY_NAME" -p "127.0.0.1:${REGISTRY_PORT}:5000" docker.io/library/registry:2 >/dev/null
      docker network connect kind "$REGISTRY_NAME" 2>/dev/null || true
    fi
    local node
    for node in $(kind get nodes --name "$HARNESS_NAME"); do
      "$ENGINE" exec "$node" sh -c "mkdir -p /etc/containerd/certs.d/${REG} && printf '[host.\"http://${REGISTRY_NAME}:5000\"]\n' > /etc/containerd/certs.d/${REG}/hosts.toml"
    done
  fi
  kubectl get nodes >/dev/null || die "cluster not reachable"
  "$ENGINE" images -q --no-trunc | sort -u | comm -13 "$RUN/images-before-up" - | while read -r id; do made "imageid $id"; done
}

# ---------------------------------------------------------------- build
build() {
  mkdirs
  local brc=0
  [ "$SKIP_BUILD" = 1 ] && { log "SKIP_BUILD=1: using local gc-agent/gc-controller/gc-mcp-mail images"; return; }
  # Every image ID this build adds (final images and multi-stage builder images)
  # is recorded, so down removes exactly those (KEEP_IMAGES=1 keeps them as cache).
  "$ENGINE" images -q --no-trunc | sort -u > "$RUN/images-before-build"
  # Steps are chained with && on purpose: errexit is suspended inside a subshell
  # on the left of ||, so a failed base build would otherwise fall through.
  ( cd "$GASCITY_SRC" && . ./deps.env &&
    CGO_ENABLED=0 go build -o gc ./cmd/gc &&
    # WORKAROUND(br-in-context): Dockerfile.agent COPYs a br binary from the build
    # context; install the pinned one the way container-scan.yml does.
    { ! wa_on br-in-context || [ -x br ] || { BR_INSTALL_BIN_DIR="$BIN" .github/scripts/install-br-archive.sh "$BR_VERSION" >/dev/null && cp -f "$BIN/br" br; }; } &&
    build_images ) || brc=$?
  # Record even after a failed build, so down still removes the partial images.
  "$ENGINE" images -q --no-trunc | sort -u | comm -13 "$RUN/images-before-build" - | while read -r id; do made "imageid $id"; done
  [ "${brc:-0}" = 0 ] || die "image build failed (rc=$brc); see $LOGS/build-*.log"
}

# build_images builds the four contrib/k8s images with the selected engine.
build_images() {
  # WORKAROUND(docker-only-make): make docker-* require docker+buildx; build the
  # same images container-scan.yml builds with the selected engine instead.
  if wa_on docker-only-make; then
    "$ENGINE" build -f contrib/k8s/Dockerfile.base --build-arg DOLT_VERSION="$DOLT_VERSION" -t gc-agent-base:latest . >"$LOGS/build-base.log" 2>&1 &&
    "$ENGINE" build -f contrib/k8s/Dockerfile.agent -t gc-agent:latest . >"$LOGS/build-agent.log" 2>&1 &&
    "$ENGINE" build -f contrib/k8s/Dockerfile.controller -t gc-controller:latest . >"$LOGS/build-controller.log" 2>&1 || return 1
  else
    make docker-base docker-agent docker-controller >"$LOGS/build-make.log" 2>&1 || return 1
  fi
  "$ENGINE" build -f contrib/k8s/Dockerfile.mail -t gc-mcp-mail:latest . >"$LOGS/build-mail.log" 2>&1
}

push() {
  local img tlsflag=(); [ "$ENGINE" = podman ] && tlsflag=(--tls-verify=false)
  for img in gc-agent gc-controller gc-mcp-mail; do
    if wa_on pullalways; then
      "$ENGINE" tag "${img}:latest" "$REG/${img}:$RUN_TAG"
      "$ENGINE" push "${tlsflag[@]}" "$REG/${img}:$RUN_TAG" >/dev/null
      made "image $REG/${img}:$RUN_TAG"
    else
      kind load docker-image "${img}:latest" --name "$HARNESS_NAME" >/dev/null
    fi
  done
}

# ---------------------------------------------------------------- deploy contrib/k8s
deploy() {
  # WORKAROUND(apply-order): `kubectl apply -f contrib/k8s/` applies files in
  # lexical order, namespaced objects before namespace.yaml; apply it first.
  if wa_on apply-order; then
    kubectl apply -f "$GASCITY_SRC/contrib/k8s/namespace.yaml" >/dev/null
  fi
  kubectl apply -f "$GASCITY_SRC/contrib/k8s/" >"$LOGS/apply.log" 2>&1 || { cat "$LOGS/apply.log" >&2; die "apply contrib/k8s"; }
  made "namespace $NAMESPACE"
  # WORKAROUND(mcp-mail-nonnumeric-user): Dockerfile.mail sets USER mcp-mail (name),
  # the Deployment sets runAsNonRoot without runAsUser -> CreateContainerConfigError.
  # Image comes from the harness registry (the manifest names gc-mcp-mail:latest).
  if wa_on mcp-mail-nonnumeric-user; then
    local mailimg="gc-mcp-mail:latest"; wa_quiet pullalways && mailimg="$REG/gc-mcp-mail:$RUN_TAG"
    kubectl -n "$NAMESPACE" patch deployment mcp-mail --type=json -p "[
      {\"op\":\"replace\",\"path\":\"/spec/template/spec/containers/0/image\",\"value\":\"$mailimg\"},
      {\"op\":\"add\",\"path\":\"/spec/template/spec/securityContext/runAsUser\",\"value\":999},
      {\"op\":\"add\",\"path\":\"/spec/template/spec/securityContext/runAsGroup\",\"value\":999},
      {\"op\":\"add\",\"path\":\"/spec/template/spec/securityContext/fsGroup\",\"value\":999}]" >/dev/null
  fi
  kubectl -n "$NAMESPACE" rollout status statefulset/dolt --timeout=240s >/dev/null
  kubectl -n "$NAMESPACE" rollout status deployment/mcp-mail --timeout=240s >/dev/null
  if [ "$SMOKE_AGENT" = claude ]; then
    [ -f "${CLAUDE_CREDENTIALS_JSON:-}" ] || die "SMOKE_AGENT=claude needs CLAUDE_CREDENTIALS_JSON"
    # WORKAROUND(claude-secret-refresh-token, Makefile k8s-secret): the documented
    # secret targets copy the refresh token into the cluster; a pod that refreshes
    # it would rotate the operator's own login out from under them, so strip it.
    local creds
    if wa_on claude-secret-refresh-token; then
      creds=$(python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); d["claudeAiOauth"].pop("refreshToken", None); print(json.dumps({"claudeAiOauth": d["claudeAiOauth"]}))' "$CLAUDE_CREDENTIALS_JSON")
    else
      creds=$(cat "$CLAUDE_CREDENTIALS_JSON")
    fi
    printf '%s' "$creds" \
      | kubectl -n "$NAMESPACE" create secret generic claude-credentials --from-file=.credentials.json=/dev/stdin \
        --from-literal=.claude.json='{"hasCompletedOnboarding":true,"theme":"dark","bypassPermissionsModeAccepted":true}' >/dev/null
  fi
}

# ---------------------------------------------------------------- city (host controller, ledger in-cluster)
start_dolt_pf() {
  # WORKAROUND(split-brain): a host controller with a host-managed Dolt hands pods
  # dolt.gc.svc.cluster.local, a different ledger. Pin the city to the in-cluster
  # Dolt through a loopback port-forward; pods get the in-cluster alias for it.
  # The command line carries this run's kubeconfig path, which is how down finds
  # the process again without a PID record.
  kubectl --kubeconfig "$KUBECONFIG" -n "$NAMESPACE" port-forward svc/dolt "${DOLT_PF_PORT}:3307" --address 127.0.0.1 >"$LOGS/pf-dolt.log" 2>&1 &
  local deadline=$(( SECONDS + 30 ))
  while [ "$SECONDS" -lt "$deadline" ]; do grep -q Forwarding "$LOGS/pf-dolt.log" 2>/dev/null && return; nap 1; done
  die "dolt port-forward did not come up"
}

# write_agents writes the probe agent (and, in claude mode, the coder agent).
# Arguments: database name and project id; both are empty when the pod env is
# left to gc (workaround switched off).
write_agents() {
  local db=$1 pid=$2
  mkdir -p "$CITY/agents/probe"
  cat > "$CITY/agents/probe/probe-agent.sh" <<'SH'
#!/bin/sh
# LLM-free probe: claim routed work with gc hook --claim, close it with bd, exit.
ts() { date -u +%H:%M:%S; }
echo "PROBE READY ${GC_SESSION_NAME:-?} $(ts)"
cd "${GC_DIR:-/workspace}" 2>/dev/null || cd /workspace
while :; do
  out=$(gc hook --claim --json 2>/dev/null | tr -d '\n')
  case "$out" in
    *'"action"'*'"work"'*)
      id=$(printf '%s' "$out" | sed -n 's/.*"bead_id"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')
      if [ -n "$id" ]; then
        if bd close "$id" --reason "probe agent closed it" >/dev/null 2>&1; then
          echo "PROBE CLOSED $id $(ts)"; exit 0
        fi
        echo "PROBE CLOSE-FAILED $id $(ts)"
      fi ;;
  esac
  sleep 3
done
SH
  # WORKAROUND(env-leak, internal/processenv/provider.go:200): the controller's
  # HOME/GC_HOME/PATH/XDG_* are projected into pods; pin pod HOME and GC_HOME.
  # WORKAROUND(pod-init-no-database): pods get GC_DOLT_HOST/PORT but no database,
  # so in-pod `gc init --from` refuses the external target; pass it explicitly.
  local -a kv=()
  if wa_on env-leak; then kv+=('HOME = "/home/gcagent"' 'GC_HOME = "/home/gcagent/.gc"'); fi
  if wa_on pod-init-no-database; then kv+=("GC_DOLT_DATABASE = \"$db\"" "GC_BEADS_PROJECT_ID = \"$pid\""); fi
  kv+=('BD_DISABLE_METRICS = "1"')
  local podenv="env = { $(IFS=,; printf '%s' "${kv[*]}" | sed 's/,/, /g') }"
  cat > "$CITY/agents/probe/agent.toml" <<EOF
start_command = "sh {{.ConfigDir}}/agents/probe/probe-agent.sh"
prompt_mode = "none"
process_names = ["sh"]
min_active_sessions = 0
max_active_sessions = 2
$podenv
EOF
  if [ "$SMOKE_AGENT" = claude ]; then
    cp -rf "$GASCITY_SRC/contrib/k8s/agents/coder" "$CITY/agents/"
    printf '\n%s\n' "$podenv" >> "$CITY/agents/coder/agent.toml"
  fi
  # A suspended-agent run keeps every other agent of the city from starting.
  if [ -n "${HARNESS_SUSPEND_AGENTS:-}" ]; then
    local a
    for a in $(printf '%s' "$HARNESS_SUSPEND_AGENTS" | tr ',' ' '); do
      [ -d "$CITY/agents/$a" ] && printf '\nsuspended = true\n' >> "$CITY/agents/$a/agent.toml"
    done
  fi
}

city() {
  mkdirs
  local name db; name=$(basename "$CITY"); db="bd_${name}"
  local -a init_args=(--template minimal --default-provider claude)
  local -a dolt_args=()
  if wa_on split-brain; then
    start_dolt_pf
    dolt_args=(--dolt-host 127.0.0.1 --dolt-port "$DOLT_PF_PORT" --dolt-database "$db" --dolt-user root)
  fi
  gcx dolt config --global --add user.name gc-k8s-harness >/dev/null 2>&1 || true
  gcx dolt config --global --add user.email gc-k8s-harness@example.com >/dev/null 2>&1 || true
  # WORKAROUND(example-city, contrib/k8s/example-city.toml): the example city has no
  # [providers.claude], an unknown isolation key and no agents, and `gc init --file`
  # cannot be combined with --dolt-*; init minimal and add the [session] it documents.
  # WORKAROUND(split-remote-stage, cmd/gc/cmd_init.go): with bd >= 1.3.2 a new city is
  # split (sessions, mail, orders, workflows in SQLite under .gc/store). gc init only
  # falls back to single-store when the session runtime is remote AT INIT, and
  # [session] is added below, so force it: a split city's pods are remote stages
  # whose `gc hook` is refused "until worker-site transport (CN-2) exists".
  # WORKAROUND(host-provider-readiness, cmd/gc init provider readiness): gc init's
  # readiness gate demands Claude Code on the HOST for a city whose sessions run in pods.
  if wa_on example-city; then
    :
  else
    init_args=(--file "$GASCITY_SRC/contrib/k8s/example-city.toml")
    dolt_args=()
  fi
  if wa_on split-remote-stage; then init_args+=(--storage single); fi
  if wa_on host-provider-readiness; then init_args+=(--skip-provider-readiness); fi
  gcx gc init "${init_args[@]}" "${dolt_args[@]}" --no-start "$CITY" >"$LOGS/city-init.log" 2>&1 \
    || { cat "$LOGS/city-init.log" >&2; die "gc init"; }
  made "city $CITY"
  printf '\n[session]\nprovider = "k8s"\n[session.k8s]\nnamespace = "%s"\n' "$NAMESPACE" >> "$CITY/city.toml"
  wa_on session-k8s-env || true
  sed -i "s/^port = 9443$/port = ${API_PORT}/" "$CITY/city.toml"
  local pid=""
  # WORKAROUND(identity-mismatch, ga-61pa5gih.11): on an empty server, the first start
  # creates the schema with a random project id that disagrees with the id gc derived
  # from bd_<name>. Let a dry-run create it, then align identity.toml with the stamp.
  if wa_on identity-mismatch; then
    gcx gc start --dry-run "$CITY" >"$LOGS/city-dryrun.log" 2>&1 || true
    pid=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("project_id",""))' "$CITY/.beads/metadata.json" 2>/dev/null || true)
    [ -n "$pid" ] || die "no project_id in $CITY/.beads/metadata.json (see $LOGS/city-dryrun.log)"
    sed -i "s/^id = \".*\"/id = \"$pid\"/" "$CITY/.beads/identity.toml"
  fi
  write_agents "$db" "$pid"
  made "controller $CITY"
  ( cd "$CITY" && gcx gc start --foreground "$CITY" >"$LOGS/controller.log" 2>&1 ) &
  local deadline=$(( SECONDS + 120 ))
  while [ "$SECONDS" -lt "$deadline" ]; do grep -aq 'City started' "$LOGS/controller.log" 2>/dev/null && return; nap 1; done
  tail -40 "$LOGS/controller.log" >&2; die "controller did not start"
}

# ---------------------------------------------------------------- smoke
# host_status prints the status of bead $1 as the host's own gc sees it, or
# "unverified" when the lookup fails or answers for a different bead.
host_status() {
  local out
  out=$(cd "$CITY" && gcx gc bd show "$1" --json 2>/dev/null) || { echo unverified; return; }
  printf '%s' "$out" | python3 -c '
import json, sys
want = sys.argv[1]
try:
    data = json.load(sys.stdin)
except ValueError:
    print("unverified"); sys.exit(0)
rows = data if isinstance(data, list) else [data]
for row in rows:
    if isinstance(row, dict) and row.get("id") == want:
        print(row.get("status") or "unverified"); sys.exit(0)
print("unverified")' "$1"
}

smoke() {
  [ "$INJECT_FAILURE" = smoke ] && die "injected failure: smoke"
  local target=probe; [ "$SMOKE_AGENT" = claude ] && target=coder
  local out id t0=$SECONDS st left
  out=$(cd "$CITY" && gcx gc sling "$target" "k8s harness smoke: claim this bead with gc hook and close it.") || die "gc sling failed: $out"
  id=$(printf '%s\n' "$out" | sed -n 's/^Created \([^ ]*\) .*/\1/p' | head -1)
  [ -n "$id" ] || die "sling printed no bead id: $out"
  printf 'bead_id=%s\nclosed=false\nverified_by=\n' "$id" > "$RUN/smoke.env"
  log "slung $id -> $target; waiting up to ${SMOKE_TIMEOUT}s for the host to see it closed"
  while :; do
    st=$(host_status "$id")
    if [ "$st" = closed ]; then
      printf 'bead_id=%s\nclosed=true\nseconds_to_close=%s\nverified_by=host-gc-bd-show\n' "$id" $(( SECONDS - t0 )) > "$RUN/smoke.env"
      log "PASS: $id closed after $(( SECONDS - t0 ))s (verified on the host)"
      return 0
    fi
    left=$(( SMOKE_TIMEOUT - (SECONDS - t0) ))
    [ "$left" -gt 0 ] || break
    nap $(( left < 5 ? left : 5 ))
  done
  die "$id not verified closed within ${SMOKE_TIMEOUT}s (last host status: $st)"
}

status() { kubectl -n "$NAMESPACE" get pods -o wide 2>&1; cat "$CREATED" 2>/dev/null; }

# ---------------------------------------------------------------- diagnostics
# collect_diagnostics publishes sanitized controller/pod evidence into
# $HARNESS_REPORT_DIR/diagnostics. The kubeconfig and the pod specs (which carry
# env values) are never copied.
collect_diagnostics() {
  local d="$HARNESS_REPORT_DIR/diagnostics" f pod
  mkdir -p "$d"
  for f in "$LOGS"/*.log; do
    [ -f "$f" ] && redact < "$f" > "$d/$(basename "$f")"
  done
  if [ -s "$KUBECONFIG" ] && was_made "cluster $HARNESS_NAME"; then
    kubectl -n "$NAMESPACE" get pods -o wide 2>&1 | redact > "$d/pods.txt" || true
    kubectl -n "$NAMESPACE" get events --sort-by=.lastTimestamp 2>&1 | redact > "$d/events.txt" || true
    for pod in $(kubectl -n "$NAMESPACE" get pods -o name 2>/dev/null); do
      kubectl -n "$NAMESPACE" logs "$pod" --all-containers --tail=300 2>&1 | redact > "$d/pod-$(basename "$pod").log" || true
    done
  fi
}

# ---------------------------------------------------------------- down (only what this run made)
scoped_pids() { command -v pgrep >/dev/null 2>&1 && pgrep -f -- "$1" 2>/dev/null || true; }

down() {
  set +e
  local failed=0 leftovers="" p id
  mkdir -p "$RUN"; : > "$RUN/cleanup.leftovers"
  if was_made "controller $CITY"; then
    gcx gc stop "$CITY" >"$LOGS/stop.log" 2>&1 || log "gc stop reported failure (see $LOGS/stop.log)"
  fi
  # Processes are found in the process table by this run's unique paths: the
  # controller's command line ends in the city path, the port-forward's carries
  # the kubeconfig path. Nothing is recorded in a PID file.
  for p in $(scoped_pids "start --foreground ${CITY}\$") $(scoped_pids "--kubeconfig ${KUBECONFIG} .*port-forward"); do
    log "terminating leftover process $p of this run"; kill "$p" 2>/dev/null
  done
  nap 1
  for p in $(scoped_pids "start --foreground ${CITY}\$") $(scoped_pids "--kubeconfig ${KUBECONFIG} .*port-forward"); do
    kill -9 "$p" 2>/dev/null
  done
  if was_made "cluster $HARNESS_NAME"; then
    kind delete cluster --name "$HARNESS_NAME" >"$LOGS/kind-delete.log" 2>&1 || { failed=1; echo "cluster $HARNESS_NAME" >> "$RUN/cleanup.leftovers"; log "kind delete cluster $HARNESS_NAME failed"; }
  fi
  if was_made "registry $REGISTRY_NAME"; then
    "$ENGINE" rm -f "$REGISTRY_NAME" >/dev/null 2>&1 || { failed=1; echo "registry $REGISTRY_NAME" >> "$RUN/cleanup.leftovers"; log "$ENGINE rm $REGISTRY_NAME failed"; }
  fi
  grep '^image ' "$CREATED" 2>/dev/null | while read -r _ ref; do "$ENGINE" rmi "$ref" >/dev/null 2>&1; done
  if [ "${KEEP_IMAGES:-0}" != 1 ]; then
    # Children before parents is not guaranteed by the record order: retry passes.
    for _ in 1 2 3; do
      grep '^imageid ' "$CREATED" 2>/dev/null | while read -r _ id; do "$ENGINE" rmi -f "$id" >/dev/null 2>&1; done
    done
  fi
  was_made "city $CITY" && rm -rf "$CITY" "$GCHOME" "$GCUSERHOME"
  # Verify, do not assume: nothing owned may remain.
  if was_made "cluster $HARNESS_NAME" && kind get clusters 2>/dev/null | grep -qxF "$HARNESS_NAME"; then
    failed=1; grep -qxF "cluster $HARNESS_NAME" "$RUN/cleanup.leftovers" || echo "cluster $HARNESS_NAME" >> "$RUN/cleanup.leftovers"
  fi
  if [ -n "$(scoped_pids "start --foreground ${CITY}\$")" ]; then
    failed=1; echo "process: controller of $CITY" >> "$RUN/cleanup.leftovers"
  fi
  if [ "$failed" = 0 ]; then
    : > "$CREATED"; rm -f "$KUBECONFIG"; echo "result=pass" > "$RUN/cleanup.env"
  else
    echo "result=fail" > "$RUN/cleanup.env"
  fi
  set -e
  return "$failed"
}

# ---------------------------------------------------------------- report
write_report() {
  local out="$HARNESS_REPORT_DIR/report.json" rc=0
  mkdir -p "$HARNESS_REPORT_DIR"
  HARNESS_ENGINE="$ENGINE" HARNESS_MODE="$SMOKE_AGENT" HARNESS_RUN_ID="$RUN_ID" \
    HARNESS_INJECT_FAILURE="$INJECT_FAILURE" \
    python3 "$KIND_DIR/report.py" --state "$RUN" "$INVENTORY" "$SELF" > "$out.tmp" 2>"$LOGS/report.err" || rc=$?
  if [ "$rc" = 0 ]; then
    mv -f "$out.tmp" "$out"
  else
    rm -f "$out.tmp"
    log "report.py failed: $(cat "$LOGS/report.err")"
    printf '{"schema":"gascity.k8s-kind-smoke.report/v1","outcome":"incomplete","failed_stage":"report","mode":"%s","engine":"%s","injected_failure":"%s"}\n' \
      "$SMOKE_AGENT" "$ENGINE" "$INJECT_FAILURE" > "$out"
  fi
  return "$rc"
}

# finish runs on every exit, including TERM/INT (which exit 143/130 through the
# signal traps). For `all` it publishes diagnostics, tears down what this run
# made, and writes the report, whatever happened before.
finish() {
  local rc=$?
  trap - EXIT TERM INT
  set +e
  if [ -n "$CURRENT" ]; then FAILED_STAGE="$CURRENT"; stage_done "$CURRENT" fail 0; fi
  case "$CMD" in
    all|report) ;;
    down) exit "$rc" ;;
    *) if [ "$rc" != 0 ] && [ "${KEEP:-0}" != 1 ]; then down || true; fi; exit "$rc" ;;
  esac
  [ "$CMD" = all ] || { write_report; exit "$rc"; }
  local outcome=pass
  if [ "$rc" != 0 ]; then
    outcome=fail
    case "$rc" in 130|143) outcome=incomplete ;; esac
  fi
  collect_diagnostics
  if [ "${KEEP:-0}" = 1 ]; then
    log "KEEP=1: leaving the cluster and city up"
    printf 'result=skipped\n' > "$RUN/cleanup.env"
  else
    if ! down; then
      [ "$rc" = 0 ] && rc=1
    fi
  fi
  printf 'outcome=%s\nfailed_stage=%s\n' "$outcome" "$FAILED_STAGE" > "$RUN/outcome.env"
  if [ "$INJECT_FAILURE" = before-report ]; then
    printf 'outcome=incomplete\nfailed_stage=before-report\n' > "$RUN/outcome.env"
    log "injected failure: exiting before the report is written"
    exit 70
  fi
  write_report || { [ "$rc" = 0 ] && rc=1; }
  exit "$rc"
}

run_all() {
  mkdirs
  reset_records
  trap finish EXIT
  trap 'exit 143' TERM
  trap 'exit 130' INT
  stage preflight; stage up; stage build; stage push; stage deploy; stage city; stage smoke
}

case "$CMD" in
  all) run_all ;;
  up|build|push|deploy|city|smoke)
    mkdirs; : >> "$RUN/stages.tsv"; : >> "$RUN/evidence.tsv"; : >> "$RUN/versions.tsv"
    trap finish EXIT; trap 'exit 143' TERM; trap 'exit 130' INT
    stage "$CMD" ;;
  down) mkdirs; trap finish EXIT; down ;;
  report) mkdirs; trap finish EXIT; : ;;
  status) status ;;
  *) echo "usage: $0 all|up|build|push|deploy|city|smoke|down|status|report" >&2; exit 2 ;;
esac
