# Runtime channel core

This package owns backend-neutral P2 frames, authentication, connection handling
and box execution. The current source contains acceptance tests and compile-only
declarations; it does not implement the channel or enable it in a city.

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
  Log authentication failure classes without keys, nonces or proofs.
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
  arbitrary output bytes and argv, report start failures separately from exits,
  and use process-group TERM/KILL cancellation. An operation error or recovered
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
