# Runtime channel core

This package owns backend-neutral P2 frames, authentication, connection handling
and box execution: the codec and schema, the option-B handshake, the hub
(registry and dispatcher), the box loop with reconnect, the single writer, exec,
the supervisor and `Serve`, the entry the hidden `gc box-agent serve` command
calls. The exported facade is exactly `HubConfig`, `NewHub`, `Hub.Serve`,
`Hub.WaitReady`, `Hub.Exec`, `Hub.BoxSecretData` and `ExecResult`, in
`facade.go`; nothing else is exported. The pod verifier and the informer gate
are plain function values in `HubConfig` (the verifier has no session
parameter); they are the only injection points.

The facade keeps the master key, registry, dispatcher, errors, frame types,
TLS configuration and handler private. Export no interface, error value,
handler, TLS accessor, key material or second-transport hook, and import none
of `internal/runtime`, `internal/runtime/k8s`, `cmd/gc` or `internal/config`
(this package is a leaf: among internal packages only `internal/clock`). Each
city supplies its own listener and existing informer-lease context; the
provider only calls the facade. Constructor validation defaults nothing.
`BoxSecretData` returns a fresh typed settings/key/trust mount, with no private
CA writer in P2. Construction, listener lifetime, readiness and error contracts are recorded on
ga-38jje5k2 in the 2026-12-11T06:39Z FACADE RULING.

`HANDSHAKE.md` is the handshake review packet (exact bytes, vectors, failure
edges, threat rows 1–7, residual risk, reviewer questions). Change
`handshake.go`, `auth.go`, `tls.go` or `preauth.go` only together with it.

The box agent reads its inputs from two mounted directories. These file names
are the contract the pod backend fills; change them only with that backend.

- Secret directory (`/var/run/gc-box/secret`): `settings.json`, `endpoint` (a
  `wss://` URL), `launch_key` (64 hex characters), `tls_mode` (exactly `pinned`
  or `system`), and the trust material that mode requires. Pinned mode needs a
  well-formed `tls_pin` (64 hex characters, the SHA-256 of the hub key's
  SubjectPublicKeyInfo) and refuses `ca.crt`. System mode refuses `tls_pin` and
  accepts an optional `ca.crt`, which REPLACES the system roots; absent, the host
  roots apply. A missing, empty or unknown `tls_mode` and every other
  combination is refused before the child starts, with an error that names the
  file and never its contents. Nothing is inferred from which files exist, and
  there is no fallback for an older Secret shape.
- Pod info directory (`/var/run/gc-box/podinfo`): `session`, `launch_id`,
  `pod_name`, `pod_uid`.

Keep these boundaries when implementing the tests:

- Import neither `internal/runtime`, `internal/runtime/k8s` nor `cmd/gc`.
  Codec code imports no websocket types. Pod verification is an injected
  function; Kubernetes lookup and runtime error mapping belong to the adapter.
- Use one TLS 1.3 websocket, option-B mutual authentication bound to the TLS
  exporter, and distinct length-prefixed hub/box proof inputs. Use `crypto/rand`
  for security material and `hmac.Equal` for proof comparisons. A box verifies
  the hub proof before emitting its own proof. There is no authentication-off
  mode or TLS-terminating transport fallback.
- Treat inbound frames as untrusted. Authenticate before registration or data
  processing. Keep common post-upgrade authentication closes, pre-upgrade TLS
  refusals, pre-auth deadlines, hello limits and concurrency limits distinct.
  Report authentication failure classes only through the
  `gc.runtime_channel.auth_failures` counter; the hub writes no log line for a
  refusal. No report carries a key, nonce, proof or input.
- Count every connection against `MaxPreAuth` from accept until it
  authenticates or closes. One timer, armed at accept, closes the raw socket of
  a connection still unauthenticated after three `HandshakeDeadline`s, and its
  slot is free only once that close returns. This lifetime is the bound: phase
  deadlines, which end a phase in order within `HandshakeDeadline`, do not reach
  every write. Keep HTTP keep-alives off: an idle connection is a phase.
- Derive keys per session and launch. Keep the master key on the hub, publish
  identity files atomically with private permissions, and reuse persisted
  identities across restart. Never silently replace malformed identities.
  The accepted residual risk is impersonation of the process's own session
  after that process reads its derived key.
- Verify current pod identity and informer sync before accepting a connection.
  Keep one live connection per sanitized session/current launch; stale launches
  cannot evict it. Registry state stays in memory. Superseded connection cleanup
  cannot remove its replacement.
- Serialize outbound frames through one writer. Prioritize controls within one
  counted bulk chunk. Bound stream buffers and return typed `slow_consumer` on
  overflow. Keep protocol size limits independent of operator tunables.
- Execute each request at most once. Bound in-flight work on both peers, preserve
  arbitrary stdin, stdout and stderr bytes, report start failures separately
  from exits, and use process-group TERM/KILL cancellation. Argv is any valid
  UTF-8: the codec carries it as JSON strings, which replace invalid UTF-8, so
  the facade refuses a non-UTF-8 argv locally, before the size probe and with
  nothing sent (A6 argv wire ruling, 2026-12-11T12:36Z on ga-38jje5k2). An operation error or recovered
  panic leaves the connection loop usable. Disconnect never triggers exec retry.
- P2 declares only `proc.exec`, protocol version 0, non-local locality and an
  empty bundle digest. Typed operations, streams opened by operations, pushed
  state, filesystem access and additional transports belong to later scopes.
- The hidden command consumes only its mounted settings and downward API. It
  bypasses city discovery, product notices/recording and HOME writes, preserves
  child arguments/status/signals, and uses the selected tini PID-1 arrangement.
- Keep a review packet beside the handshake source with exact bytes, literal
  vectors, failure edges, threat rows 1–7, residual risk and review questions.
  Named crypto sign-off is an exact-head merge requirement. Tests and ordinary
  review proceed before that sign-off; they do not authorize deployment.

Go tests use Bazel. Real process proofs are integration-tagged. Regenerate
`testdata/*-schema.json` with `bazel run` and the schema tests' shared
`-update-channel-schema` flag, then test the checked-in results. Retain independent
known-answer data and explicitly unruled fixture assumptions in
`testdata/handshake-vectors.json`.

The Linux PID1 proof lives in the separate `pid1test` test target and has the
additional `boxchannel_pid1` build tag. It requires
an already-built image in `BOXCHANNEL_PID1_IMAGE` and local Podman execution.
Run the no-reaper control and tini positive together; neither a missing image nor
a skipped test is lifecycle evidence. Inspect live disk space before an image
build or container run and honor the current operator resource floor. Clean only
the fixture's labelled containers and images; never prune shared storage. Its
target is manual, local and uncached; compile it with both build tags and
`--@rules_go//go/config:pure=true` before running it in the image.

PID1 bind mounts use fixture-owned temporary paths with private SELinux `:Z`
labels. Copy the executable into each case's directory before mounting it
read-only; mount the coordination directory writable. Keep label enforcement
enabled and leave shared Bazel output labels untouched.
