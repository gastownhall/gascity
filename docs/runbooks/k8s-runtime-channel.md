---
title: Enable the Kubernetes Runtime Channel
description: Turn on the outbound-connection runtime channel for native Kubernetes agent pods — the endpoint, listener, trust, TLS and master-key settings, every tunable and default, the per-launch Secret and its mount requirements, and what the channel does not do yet.
---

The Kubernetes runtime channel replaces the per-operation `pods/exec` (SPDY)
round trip for an agent pod's steady-state session operations with one
long-lived, authenticated WebSocket that the pod's own agent process opens back
to the orchestrator. This runbook is for operators who run the native
Kubernetes session provider (`[session] provider = "k8s"`) and want to try it.

> **Read [What the channel does and does not do today](#1-what-the-channel-does-and-does-not-do-today)
> first.** The channel is off unless you set an endpoint, and it is not ready
> for production cities yet.

## 1. What the channel does and does not do today

- **No endpoint means no change.** With `channel_endpoint` unset, the provider
  behaves exactly as it did before the channel existed. Nothing in this runbook
  applies to that city.
- **Ten steady-state operations use the channel.** For a pod launched with the
  channel on, the provider's steady-state session operations go through the
  pod's channel connection instead of `pods/exec`.
- **A channel pod never falls back to `pods/exec`.** If the orchestrator has no
  live connection from that pod, the operation fails at once with a runtime-
  unavailable error. This is deliberate: a silent fallback would hide a broken
  channel and replay input operations. A pod launched *without* the channel (a
  pod that predates enabling it) keeps using `pods/exec`.
- **Start, workspace staging, and relaunch stay on `pods/exec`.** The
  orchestrator's `pods/exec` RBAC permission is still required. Do not remove it.
- **CLI commands that build their own provider cannot reach a channel pod.**
  A `gc` command that talks to the cluster directly, rather than through the
  orchestrator's API, has no channel connection and fails against a channel
  pod. Those commands stay unusable against channel pods until they are routed
  through the API, which is planned for a later phase and not part of this
  work. **Do not enable the channel in a production city yet.**
- **No performance or capability promise.** This runbook claims no latency
  figure, no idle-capability behavior, no pushed state, no attach, and no
  transcript streaming. The channel carries command execution only.

## 2. What you must provide

Gas City ships no orchestrator Deployment manifest for Kubernetes, so the
in-cluster pieces are yours to supply. For a city whose orchestrator runs
inside the cluster:

1. **A Service (or equivalent) that routes to the orchestrator's channel
   listener.** The pods dial the `channel_endpoint` URL verbatim, so that name
   and port must resolve from inside the pod network and reach the listener
   described in [section 3](#3-the-endpoint-and-the-listener).
2. **Egress from the agent pods to the endpoint.** A default-deny egress
   policy needs a rule that allows the endpoint's address and port.
3. **The master-key file mounted into the orchestrator pod** from a Secret you
   manage, at the path `channel_master_key_file` names (see
   [section 5](#5-the-master-key-and-the-hub-identity)). Without a stable key,
   every orchestrator restart strands the running channel pods.
4. **For `system` trust, the certificate and key files** mounted the same way
   (see [section 4](#4-trust-modes-and-tls)).

For a city whose orchestrator runs on a host outside the cluster, the same
requirements hold: the pods need a route to the endpoint, and the endpoint must
reach the listener.

Do not invent a manifest from this list; adapt it to your cluster's ingress,
network policy, and secret management.

## 3. The endpoint and the listener

Two separate addresses are involved, and they are not the same setting:

| Setting | Who uses it | Meaning |
|---------|-------------|---------|
| `channel_endpoint` | Agent pods | The `wss://host[:port][/path]` URL a pod dials. **Setting it turns the channel on.** |
| `channel_listen` | The orchestrator | The `host:port` the orchestrator binds its channel listener to. |

The listener is its own listener, separate from the API listener.

**Endpoint rules.** The scheme must be `wss`. A host is required and must not
be an unspecified address (`0.0.0.0`, `::`). A port, when present, is 1 to
65535. Userinfo, a query string, and a fragment are refused.

**Listener address.** `channel_listen` is an IP literal and a port (1 to 65535)
with no IPv6 zone. When you leave it unset:

- If the endpoint host is an IP literal **and** the endpoint has an explicit
  port, the listener binds to exactly that address and port.
- Otherwise the city refuses to start, naming `channel_endpoint` and
  `channel_listen`. A hostname endpoint, or an endpoint with no explicit port,
  always needs an explicit `channel_listen`.

There is no implicit wildcard bind and no consistency check between the two
settings, so a NAT or load balancer in front of the listener is fine. If the
bind address is not local to the orchestrator's host, the bind fails when the
city starts.

> **An explicit wildcard exposes the port on every interface.** Setting
> `channel_listen` to `0.0.0.0:<port>` or `[::]:<port>` is accepted as your
> choice, but it makes the listener reachable from every network the host
> sits on. Prefer a specific address. Even a specific address is reachable by
> anything that can route to it, so authentication, not network position, is
> what stops an unauthorized pod; limit who can reach the address anyway.

A pod authenticates with a key derived for its launch, so an unauthorized
connection is refused. The limits on unauthenticated connections are the
[`channel_handshake_deadline`, `channel_hello_cap_bytes`, and
`channel_max_pre_auth` tunables](#6-tunables-and-defaults).

## 4. Trust modes and TLS

`channel_trust` selects how the pod decides to trust the listener:

- **`pinned`** (the default). The orchestrator generates a self-signed
  certificate once and persists it, beside the master key, under the city's
  `.gc/secrets/channel/` directory. The pod receives the certificate's public-
  key pin and trusts only that. The identity location is derived and is not a
  setting. Do not set `channel_tls_cert_file` or `channel_tls_key_file` in
  pinned mode; the city refuses to load a configuration that does, rather than
  silently ignoring them.
- **`system`**. The pod trusts the certificate through its system roots. You
  must set **both** `channel_tls_cert_file` (the certificate chain) and
  `channel_tls_key_file` (the private key) as absolute paths. The city refuses
  a configuration that sets only one.

Rotating the pinned identity, or swapping the system certificate for one with a
different key, invalidates running boxes. **Drain existing agent pods first**,
then rotate; see [section 8](#8-operating-notes).

## 5. The master key and the hub identity

The orchestrator derives each launch's key from one 32-byte master key. By
default it lives at `.gc/secrets/channel/master.key` under the city, in a
directory that only the owner can enter, and it is created on first start with
mode 0600. Set `channel_master_key_file` to an absolute path to use a file you
manage — for example a Secret mount for an in-cluster orchestrator.

- **Replacing or losing the file strands running channel pods.** The pods hold
  keys derived from the old master key and cannot authenticate against the new
  one until they are relaunched.
- **Rotation means drain, then replace.** Stop or relaunch the affected agent
  pods first. Rotate the master key, or the pinned identity, only when no
  channel pod is running.
- **Back the file up the way you back up any secret.** The city's secrets
  directory is excluded from city export.

The master key and the derived per-launch keys never appear in pod JSON,
events, or logs.

## 6. Tunables and defaults

Every channel key lives under `[session.k8s]` and has an environment override
named `GC_K8S_` plus the key in upper case (`channel_ping_interval` becomes
`GC_K8S_CHANNEL_PING_INTERVAL`). A blank environment value counts as unset. An
environment value beats the TOML value, which beats the default. The full
field list with descriptions is in
[the configuration reference](/reference/config#k8sconfig).

These keys are **strict**: an invalid value is an error, never a silent
fallback to the default. An explicit `0` or a negative number is refused for
every key, durations included (`0s`). An environment value that is invalid is
an error even when the TOML value is valid.

| Key | Default | Accepted range | What it controls |
|-----|---------|----------------|------------------|
| `channel_ping_interval` | `5s` | greater than 0, at most `1m` | How often the connection is pinged. |
| `channel_missed_pings` | `3` | 1 to 10 | Missed pings before the connection counts as dead. |
| `channel_exec_deadline` | `30s` | greater than 0, at most `1h` | Deadline for one operation; on expiry the hub cancels it. |
| `channel_cancel_grace` | `2s` | greater than 0, at most `1m` | Time between the terminate signal and the kill on cancel. |
| `channel_reconnect_min` | `1s` | greater than 0, at most `10m` | Shortest wait before a box redials. |
| `channel_reconnect_max` | `30s` | greater than 0, at most `10m`, and at least `channel_reconnect_min` | Longest wait before a box redials. |
| `channel_max_inflight` | `4` | 1 to 64 | Concurrent operations per connection. |
| `channel_output_cap_bytes` | `524288` | 1 to 1048576 | Raw output captured per operation. |
| `channel_handshake_deadline` | `10s` | greater than 0, at most `1m` | Time an unauthenticated connection has to finish the handshake. |
| `channel_hello_cap_bytes` | `4096` | 1 to 1048576 | Size limit on the first message a box sends. |
| `channel_max_pre_auth` | `64` | 1 to 1024 | Unauthenticated connections held at once. |
| `channel_first_connection_timeout` | `30s` | greater than 0, at most `10m` | How long Start waits for the box's first connection. |

**How these were chosen.** The ping, missed-ping, deadline, grace, reconnect,
in-flight, and output defaults are the box agent's own built-in values. The
handshake deadline, the pre-auth limit, the hello cap, and the 30-second first-
connection window are proposals that have **not been measured** in a real
cluster; treat them as starting points. In particular, the real size of a
box's first message has not been measured, and a `channel_hello_cap_bytes`
value below it makes the orchestrator refuse **every** box.

Values that affect the box (ping, missed pings, deadline, grace, reconnect,
in-flight, output cap) reach a pod through its per-launch Secret. The hub-only
values (handshake deadline, hello cap, pre-auth limit, first-connection
timeout, listen address, TLS files, master-key path) stay in the orchestrator
and never go to a pod.

### When a change takes effect

- The channel settings are read **once, when the city starts**. A valid edit to
  `city.toml` is accepted on reload but has no effect until the next city
  start. Turning the channel on or off needs a restart.
- A changed value then reaches a pod **at that pod's next launch**. Running
  pods keep the values they launched with.
- Invalid TOML is refused at load and at reload. If the TOML itself sets an
  endpoint, the TOML must be complete on its own — for example, `channel_trust
  = "system"` with the two files supplied only through environment variables
  is refused at load. Environment variables can override a key, but they never
  repair an incomplete file.

### The first-connection window and `startup_timeout`

After the pod is Running and Start's setup is done, Start waits up to
`channel_first_connection_timeout` for the box to connect. If the window
expires, Start fails, deletes the pod, and reports that the box did not connect
within that window, with a pointer to pod egress and the image's gc version.

The orchestrator also bounds each Start with `[session] startup_timeout`
(default `60s`). **Set `startup_timeout` above the time for the pod to reach
Running, plus Start's setup, plus `channel_first_connection_timeout`.** If the
outer deadline is shorter, it fires first and you see the generic deadline
error instead of the actionable message.

## 7. The per-launch Secret and the mount

For each channel launch the provider creates a Secret named
`gc-box-<launch_id>` **before** it creates the pod. It holds the launch's
derived key, the hub's pin or trust mode, the endpoint, and the box tunables.
After the pod exists, the provider updates the Secret to be owned by the pod,
so Kubernetes garbage collection removes it whenever the pod is deleted. Stop
and every failed Start also delete it directly.

- **RBAC.** The orchestrator needs `create`, `update`, and `delete` on Secrets
  and never `get` or `list`. The key never appears in the pod's JSON.
- **Orphan residual risk.** If the orchestrator crashes in the window after it
  creates the Secret and before it creates the pod, one Secret is left that
  nothing sweeps, because a sweep would need `list` or `deletecollection`. The
  Secret holds only a key that the orchestrator accepts for no pod without the
  matching launch id, so the exposure is small, but the object stays until you
  delete it. If you find `gc-box-*` Secrets with no matching pod, they are safe
  to delete.
- **The pod's launch id is a public annotation** (`gc-launch-id`). A pod
  without it is a pre-channel pod and stays on `pods/exec`.

### Mount mode and group access

The Secret is mounted read-only with a single file mode, **0440**, for every
file in it, with no per-file override. The channel never changes the pod's
identity: it sets no user ID, group ID, fsGroup, or supplemental group, it
chowns nothing, and it widens nothing. The pod carries exactly the identity the
same configuration would give it with the channel off.

The box can therefore read the mounted files only when **its groups include
the file's group**:

- Group **0**, when no fsGroup applies (the files are owned `root:root`); or
- the pod's **fsGroup**, when one applies, whether you configured it or the
  cluster's admission assigned it.

This is not a new kind of requirement. An arbitrary user ID already needs group
0 for the image's home directory and prebaked workspace, and a staged workspace
volume already needs an fsGroup. A pod with a nonzero primary group and neither
group 0 nor an fsGroup is outside what the provider supports, and the mount is
one more thing it cannot read. Note that a pod running as the image's own user
can work without group 0 and still be unable to read the mount.

**The remedy** is to make the group reach the files, not to widen the mode:

- set `[session.k8s] fs_group` (or `GC_K8S_FS_GROUP`) to any GID your cluster
  accepts, which makes kubelet own the mount `root:<fs_group>`, group-readable,
  and add that group to the pod; or
- use a cluster whose admission assigns an fsGroup; or
- make group 0 one of the pod's groups. A nonzero `run_as_group` already adds
  group 0.

**The symptom** when the channel is on and the group does not reach: Start
fails shortly after the pod is created. Where the error carries the container's
terminated status, it is **exit code 2**. Exit status 2 at startup means the
box could not load its mounted inputs, so check the group access above first.
Start then deletes the failed pod, so the box's own error line survives only
in a cluster log collector. Without one, you will not find it in the cluster
afterward. Nothing degrades: there is no fallback to `pods/exec` and no
retry.

> **Not yet measured.** Whether the real agent image's default identity can
> read the mount, with the channel on and no `fs_group` set, has not been
> recorded. Until it is, set `fs_group` if a launch fails this way. This page
> will state the result once it has been measured.

## 8. Operating notes

**Enabling.** Set the endpoint, make sure the listener, route, egress and
master-key pieces of [section 2](#2-what-you-must-provide) exist, set
`startup_timeout` per [section 6](#the-first-connection-window-and-startup_timeout),
and restart the city. New pods launch with the channel; existing pods stay
as they were until they are relaunched.

**Disabling.** Remove the endpoint and restart the city. Drain or relaunch
pods that were launched with the channel first: they keep their channel
annotation, and the provider never falls back to `pods/exec` for them.

**Rotating the master key or the pinned identity.**

1. Stop or relaunch every agent pod that was launched with the channel.
2. Replace the master key file, or the identity, while none are running.
3. Restart the city and launch pods again.

**Checking a launch that fails.**

1. Exit code 2 at startup: the mounted inputs were unreadable. See
   [Mount mode and group access](#mount-mode-and-group-access).
2. "The box agent did not connect within …": check pod egress to the
   endpoint, that the endpoint reaches the listener, that the `wss` name
   matches the certificate (system trust), and that the image carries a gc
   version that includes the box agent.
3. Every box refused: check `channel_hello_cap_bytes` is not set too small.
4. A generic deadline error instead of either message: raise
   `[session] startup_timeout` as described above.
