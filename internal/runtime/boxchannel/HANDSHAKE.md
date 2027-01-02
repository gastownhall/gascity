# Option-B handshake: reviewer packet

This is the review packet for the runtime-channel handshake (DESIGN-1 section
8.6, option B). It sits beside the code it covers: `handshake.go` (key
derivation and proofs), `auth.go` (hub state machine and box proof check),
`tls.go` (trust modes), `preauth.go` (pre-authentication limits), `hub.go` and
`box.go` (the two ends). A recorded handshake review of the exact merge head is
a merge requirement: the pull request names the reviewer or model and the
commit, and a later change to these files needs a new reading of the difference.

Nothing here is a sign-off. Every vector below comes from
`testdata/handshake-vectors.json`, which an independent Python implementation
(`hashlib`/`hmac`, RFC 5869 extract and expand) produced, not the production
helpers.

## 1. Primitives

| Piece | Choice |
|---|---|
| Transport | One TLS 1.3 websocket (`gorilla/websocket`), subprotocol `gc-box.v1`. TLS 1.2 is refused on both ends. |
| Key derivation | `crypto/hkdf` (Go standard library), HKDF-SHA256, 32-byte output |
| Proof | HMAC-SHA256 (`crypto/hmac`), compared with `hmac.Equal` |
| Channel binding | `tls.ConnectionState.ExportKeyingMaterial("gc-box.v1 binding", nil, 32)` (RFC 8446 section 7.5) |
| Randomness | `crypto/rand` for the master key, `launch_id` (minted by the adapter) and both nonces |
| Length prefix | Each variable-length input, and each label, is preceded by its length as a 4-byte big-endian integer |

There is no authentication-off mode, no bind=none and no TLS-terminating
fallback.

## 2. Exact bytes

`P(x)` is `uint32_be(len(x)) || x`.

```
info    = P("gc-box.v1") || P(session) || P(launch_id)
K       = HKDF-SHA256(secret = K_master, salt = absent, info, L = 32)
exp     = ExportKeyingMaterial("gc-box.v1 binding", context = nil, 32)
proof_h = HMAC-SHA256(K, P("hub") || P(nonce_b) || P(nonce_h) || P(exp))
proof_b = HMAC-SHA256(K, P("box") || P(nonce_h) || P(nonce_b) || P(exp))
```

- `session` is the sanitized session label as UTF-8 bytes.
- `launch_id` is 32 lowercase hex ASCII characters (the text, not 16 decoded
  bytes). The hub refuses any other form as a stale launch.
- `nonce_b` and `nonce_h` are 32 bytes each. On the wire they are base64 JSON
  strings.
- A zero-length salt means RFC 5869 uses a 32-byte zero salt.
- The hub label and the box label differ and the nonce order differs, so a proof
  from one side is not valid as the other's.

### Builder choices the design left open

These were chosen by the implementer, not ruled by DESIGN-1. Each is pinned by
the vectors or tests named here, and each is a reviewer question if it is not
acceptable.

| Choice | Value | Pinned by |
|---|---|---|
| HKDF salt | Absent (RFC 5869 then uses 32 zero bytes). The key is already uniformly random and per-session context is in `info`, so no salt adds nothing. | `TestLaunchKeyKnownAnswers` |
| Output length L | 32 bytes (one HMAC-SHA256 key) | `TestLaunchKeyKnownAnswers` |
| Nonce width | 32 bytes from `crypto/rand`, for both `nonce_b` and `nonce_h` | `TestNonceRandomnessAndEntropyFailure` |
| Nonce and proof JSON form | Standard padded base64 (RFC 4648 section 4), not URL-safe, not hex | `TestExecOutputUsesBase64ByteStrings`, `TestControlFrameRoundTrips` |
| `boot_id` | 32 lowercase hex characters from 16 random bytes: a per-process identity, not the node's boot id | `TestBootIdentityIsFresh128BitProcessIdentity` |

### Vector 1 (all values hex)

| Field | Value |
|---|---|
| session | `session-a` |
| launch_id | `00112233445566778899aabbccddeeff` (ASCII) |
| K_master | `000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f` |
| nonce_b | `202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f` |
| nonce_h | `404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f` |
| exporter | `606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f` |
| info | `0000000967632d626f782e76310000000973657373696f6e2d61000000203030313132323333343435353636373738383939616162626363646465656666` |
| K | `d818d3ef19ff906149052565a07874e81782698c961fc1554f64a92b42cc1d8c` |
| hub proof input | `0000000368756200000020` `2021…3e3f` `00000020` `4041…5e5f` `00000020` `6061…7e7f` |
| proof_h | `fa3edd1d1bd39b4010addaa4e544acc84bfe2e0856f7042c4ec1f8118d27b022` |
| proof_b | `7c22f279f41fcb18939ddbc8b8e75856b5178b62d3cd05ebc0c4173f251b2842` |

The file holds the full hub and box proof inputs, and a second vector with a
multi-byte session (`sëssion-雪`) and a different launch id. Tests that check
them: `TestStandardLibraryHKDFMatchesIndependentVectors`,
`TestLaunchKeyKnownAnswers`, `TestMutualProofKnownAnswers`,
`TestHandshakeVectorByteLayouts`.

## 3. Message flow and state machine

All frames are websocket TEXT frames carrying one JSON control frame.

```
box                                           hub
 | TLS 1.3 handshake (pin or system chain)     |   failure: TLS handshake ends, no upgrade
 |-- HTTP upgrade, subprotocol gc-box.v1 ----->|   hub: not TLS 1.3 -> 426, no upgrade
 |-- hello {session, launch_id, pod_name,      |
 |          pod_uid, boot_id, box_version,     |   stage: hello
 |          bundle_digest "", nonce_b} -------->|   checks, pod verification, derive K
 |<-- hub_proof {nonce_h, proof_h} -------------|   stage: challenged
 | verify proof_h (hmac.Equal) BEFORE any send |
 |-- box_proof {proof_b} ---------------------->|   verify proof_b, then register
 |<-- request {id 0, op "protocol"} ------------|   stage: authenticated
 |-- response {id 0, capabilities} ------------>|
```

Hub checks on `hello`, in order: stage is `hello`; required fields present,
`nonce_b` is 32 bytes and `bundle_digest` is empty (malformed); `launch_id` is
canonical (stale); the pod cache is synced (unsynced); the injected verifier
accepts (pod name, pod UID, launch id) (stale, or verifier error); K derives;
`nonce_h` is 32 fresh bytes. The hub registers the connection only after
`proof_b` verifies. The key and `nonce_h` are dropped on any failure.

The box verifies `proof_h` with the key it already holds and sends `proof_b`
only on success. A wrong hub proof closes the connection with no proof sent.

The pre-authentication read limit is the hello cap. The cap is mandatory
configuration with no default: a hub without a validated budget does not serve
(section 4). The box's own read limit is 4096 bytes before authentication.
After authentication both ends raise the limit to 1 MiB for TEXT frames.

### Hub construction and the verifier contract

`newHub` refuses to build a hub without: a pre-authentication budget (clock,
deadline, hello cap, connection cap, each positive), a positive ping interval
and missed-ping limit (hub liveness is never silently off), metrics, a master
key, a nonce source, a cache-sync check, a pod verifier, a registration hook and
a data hook. A `hub` value built any other way answers every request with 503
before the upgrade and before the exporter is derived (after the 426 TLS
check). `TestNewHubRefusesAnyMissingRequirement` and
`TestHubLiteralWithoutValidatedBudgetRefusesBeforeUpgrade` cover this.

The injected verifier is the only thing that ties a connection to the cluster.
Its contract: it returns true with a nil error **only** when the cluster shows a
pod with exactly that name and UID, carrying that launch id. The verifier is not
given the session and does not check it. The per-session launch key carries the
session binding (section 2: K is derived from the session and the launch id), so
a box that names another session cannot make a valid proof with the key it
holds. Any lookup error, a pod that is absent, or a mismatch in any one of the
three returns false or an error. The cache-sync check runs first:
`synced() == false` refuses the connection before the verifier is called.

The registry does not compare launch ids when a new connection replaces the
session's current one. Launch ids are random, so there is no order to compare;
**the verifier alone carries stale-launch safety.** A stale launch cannot
register because the cluster no longer shows its pod, and a connection that
passed verification is by definition the current launch.

## 4. Failure edges

Each edge names the layer that ends it and what an observer sees.

| Failure | Layer | Observable |
|---|---|---|
| Wrong SPKI pin (pinned mode) | TLS | Box's handshake fails inside `VerifyConnection`. No upgrade request, no hello, zero application bytes, zero handler calls. |
| Untrusted, expired or wrong-host chain (system mode) | TLS | Same as above. |
| TLS 1.2 offered | TLS | The handshake fails; no upgrade. |
| Plain HTTP sent to the listener `Hub.Serve` runs | TLS | The TLS handshake fails, so the hub's handler never runs. When the first five bytes are `GET /`, `HEAD `, `POST `, `PUT /` or `OPTIO`, Go's server itself answers `400 Bad Request` ("Client sent an HTTP request to an HTTPS server") and closes; any other HTTP request line, including a `GET` or `PUT` with an absolute URL, is closed with no reply. Nothing is counted or registered. |
| Handler called without a completed TLS 1.3 handshake (not reachable through that listener) | HTTP | 426 before any work. Nothing is read, counted or registered. |
| Hub not validly configured (no budget, liveness or authentication hook) | HTTP | 503 before the upgrade, after the 426 check. Verifier never called. |
| Pre-auth slots full (cap + 1 concurrent unauthenticated connections) | HTTP | 503 before the upgrade. The dial fails with the 503 response; no websocket exists. |
| Malformed hello, wrong stage, unknown or binary frame before auth | websocket | Close code 1008 |
| Non-canonical launch id, stale pod UID, unsynced cache, verifier error | websocket | Close code 1008 |
| Bad `proof_b` | websocket | Close code 1008 |
| Entropy failure, proof computation failure, registration refused | websocket | Close code 1008. Counted as `entropy_failure`, `exporter_unavailable` and `register_failed`, respectively. |
| TLS exporter unavailable | HTTP | 500 before the upgrade and before a slot is taken. Counted as `exporter_unavailable`. |
| Whole-handshake deadline (silent after upgrade, or stalled after the hub proof) | websocket | Close code 1008 at the deadline, no data processed. Counted as `handshake_timeout`. |
| Hard slot limit (a handler still holds its slot `2 * deadline + 2 s` after admission, for example in a pod lookup that ignores its context, or in a read blocked on the TLS output lock by a peer that stopped reading) | transport | The hub closes the TCP connection beneath TLS and returns the slot, whatever the handler is blocked on. No close frame reaches the peer. The handler counts the failure it meets when it resumes, usually `read_failed`. `TestHubFacadeHardLimitFreesASlotItsHandlerStillHolds`. |
| Hello over the cap (cap + 1 bytes) | websocket | Close code **1009**, sent by the websocket library itself when the read limit trips. The hub's own 1008 follows on a connection that already holds a close and is not delivered. A hello of exactly the cap is read. No verifier call. Counted as `hello_too_large`. |
| Peer vanishes or resets before authentication | transport | No close frame reaches the peer. Counted as `read_failed`. |
| Slot release | HTTP and websocket | The slot is returned on every exit: success, refusal, deadline, hard slot limit, over-cap hello, vanished peer, and supersede of a session's earlier connection (which receives close code 1000). `TestHubPreAuthSlotIsReleasedOnEveryExitPath`. |
| Bad `proof_h` (box side) | websocket | Box closes with 1008 and sends no proof. |

The generic close code is **1008** (`authCloseCode`). Every websocket-state
negative shares it (the nine named T6 negatives), with two exceptions that the
websocket library sends itself and the hub does not rewrite: 1009 for an
over-cap hello (reviewed as ruling R6) and 1002 for a frame that breaks the
websocket protocol (below). The failure class (`stale_launch`,
`malformed_hello`, `pod_cache_unsynced`, `pod_verifier_error`, `bad_proof`,
`out_of_order`, `register_failed`, `entropy_failure`, `exporter_unavailable`,
and the read failures `hello_too_large`, `handshake_timeout`, `read_failed`)
is counted in the `gc.runtime_channel.auth_failures` counter, as its `class`
label; `stale_launch` also increments `gc.runtime_channel.stale_launch`. The
hub writes no log line for a refusal, and `Hub.Serve` discards the HTTP server's
error log. The label carries no key, nonce, proof or input. A close frame the hub
or box writes (`closeWith`) carries no reason text. A frame that breaks the
websocket protocol itself (for example an unmasked client frame) is answered by
the websocket library, before the hub sees a message, with close code 1002 and a
short reason text, such as `bad MASK`, built only from bytes the peer itself
sent; the hub counts it as `read_failed`. This is a second library-sent code
beside the 1009 of ruling R6.

A read failure is classified by cause: the read limit or the hello cap is
`hello_too_large`, the whole-handshake deadline or any network timeout is
`handshake_timeout`, and everything else (reset, EOF, abnormal close) is
`read_failed`. None is counted as `malformed_hello`, which means a frame the
hub received and could not accept.

**Close drain.** Every close the hub or box sends (`closeWith`) writes the close
frame, then discards what the peer is still sending for at most 250 ms and 4 MiB
before dropping the connection. Closing a socket that holds unread data resets
it and can destroy the close frame in flight; the drain is why the peer sees
the code. The same drain follows a read-limit error after authentication. The
wire tests in `hub_preauth_integration_test.go` observe the codes above through
a real TLS websocket, with a real budget.

## 5. Threat rows 1 to 7 (DESIGN-1 section 13) mapped to tests

| # | Threat and control | Tests |
|---|---|---|
| 1 | No inbound listener in the pod | The box dials out only (`serveBoxConnection`); the package starts no listener on the box side. The port scan and the NetworkPolicy belong to the pod backend and its lane. **No core test claims this row.** |
| 2 | Cross-session impersonation: per-launch, per-session key | `TestLaunchKeySeparatesSessionAndLaunch`, `TestLaunchKeyKnownAnswers`, `TestMutualProofBindsEveryInput` |
| 3 | MITM or relay: proofs bound to the TLS exporter | `TestStandardLibraryTLSExporterBindsTheActualConnection`, `TestMutualProofKnownAnswers`, `TestHubAuthenticationFailureClosesWebsocketWithoutProcessingData` (the "bad box proof" case first checks `proof_h` against an exporter taken from the real connection), `TestBoxNeverSendsProofOrDataAfterInvalidHubProof`, `TestBoxVerifiesHubBeforeEmittingItsProof` |
| 4 | Rogue endpoint: SPKI pin | `TestChannelTLSBothTrustModesAndPreUpgradeRefusals` (wrong pin, untrusted, expired, wrong host, TLS 1.2), `TestHubRequiresTLS13`, `TestBoxRequiresTLS13` |
| 5 | Replay of a deleted pod's key: pod UID and launch id | `TestAuthenticationRejectsNoncanonicalLaunchAsStale`, `TestAuthenticationRefusesUnsyncedOrFailedPodVerification`, `TestRegistrySupersedesOnlyTheSameSessionAndKeepsReplacement`, `TestRegistryMissingOrOldLaunchIsImmediatelyUnavailable`, the "stale pod UID" case of `TestHubAuthenticationFailureClosesWebsocketWithoutProcessingData` |
| 6 | Guessing oracle: one generic close code. The observable has **two stages**: a hello whose pod name, UID and launch id fail the identity check is closed with 1008 and no `hub_proof` is sent; a hello that passes it receives `hub_proof` and only a bad `proof_b` then closes with 1008. The hub proof is sent only after the identity check passed, so a peer that completes TLS can learn whether a (pod name, pod UID, launch id) triple matches the cluster; it learns nothing about the key. The close code never distinguishes the cases. | `TestAuthenticationNegativeMatrixSharesGenericCloseAndProcessesNothing`, `TestHubAuthenticationFailureClosesWebsocketWithoutProcessingData`, `TestAuthenticationRegistersOnlyAfterBothProofs`, `TestHubDoesNotAuthenticateAnOrdinaryHTTPRequest` |
| 7 | Frames from a box are untrusted | `TestControlDecoderRejectsMalformedOrUnknownFrames`, `TestControlLimitCountsSerializedBytes`, `TestControlEncoderEnforcesEncodedByteLimit`, `TestHubControlLimitAppliesToRealSerializedMessages`, `TestHubRejectsUnknownBoxFrameAndInvalidBinaryBoundaries`, `TestBoxClosesOnUnknownHubFrameAndOversizedMessages`, `TestUnknownOperationDecodesWithoutBecomingUnknownFrame` |

Pre-authentication wire tests, through a real TLS websocket with a real
budget (`hub_preauth_integration_test.go`):
`TestHubPreAuthOverCapHelloIsClosedWithTheLibraryCode`,
`TestHubPreAuthEveryOtherRefusalIsTheGenericClose`,
`TestHubPreAuthStalledPeerIsClosedAtTheDeadline`,
`TestHubPreAuthRefusesOneConnectionAboveTheCapBeforeUpgrade` and
`TestHubPreAuthSlotIsReleasedOnEveryExitPath`.

Related: `TestNonceRandomnessAndEntropyFailure` (fresh nonces; an entropy
failure fabricates none), the pre-authentication budget tests
(`TestPreAuthBudgetEnforcesAndReleasesConfiguredConcurrency`,
`TestPreAuthHelloCapAndWholeHandshakeDeadline`,
`TestPreAuthBudgetRejectsInvalidConfiguration`), and the master-key and TLS
identity persistence tests.

## 6. Accepted residual risk

The unauthenticated-connection cap is **global**, not per source address or per
session: a peer that completes TLS can hold every slot until the handshake
deadline and so deny new boxes a connection. This is denial of service, not an
authentication bypass: no held slot is a registered connection, and an
authenticated connection is not counted against the cap. It is bounded by the
handshake deadline in the ordinary case, and by the hard slot limit of
`2 * deadline + 2 s` in every case: the doubling covers the separately bounded
pod lookup, and the limit closes the raw connection, so a peer that blocks the
handler or the TLS close cannot hold a slot longer. Rate limiting by source
belongs to the network layer.

DESIGN-1 section 8.6 accepts this: the box agent process can read its own
derived key `K` from its mounted Secret, so a compromised agent can
impersonate **its own session** and no other. `K_master` never leaves the hub,
and a key derived for one session and launch authenticates nothing else.

Also unchanged by this packet: rotating `K_master`, or replacing the hub's
identity in pinned mode, invalidates running boxes (each holds a launch key
derived from the old master, or the pin of the old key): drain first, then
relaunch. In system mode, replacing the certificate and key does not invalidate
running boxes if the new chain verifies under the trust anchor each box already
holds (the box image's system roots, or a mounted `ca.crt`) and covers the host
name in the endpoint: the new pair takes effect when the controller restarts and
the boxes reconnect on their own. Replacing the trust anchor itself, or issuing
a certificate that does not cover the endpoint's host name, invalidates running
boxes as a pin change does. A Secret is as safe as the cluster's etcd
encryption makes it.

## 7. Questions for the reviewer

1. **Hello coverage.** The proofs cover `nonce_b`, `nonce_h` and the exporter,
   and K covers session and launch id. They do not cover `pod_name`, `pod_uid`,
   `boot_id` or `box_version`. The hub checks pod name, UID and launch id
   against the cluster, and the TLS binding ties the whole exchange to one
   connection. Is that enough, or must the proofs also cover the full hello?
2. **Exporter label.** Is `gc-box.v1 binding` with a nil context and 32 bytes
   acceptable? The HKDF label and the websocket subprotocol are the distinct
   string `gc-box.v1`.
3. **Pre-authentication limits.** The code bounds a connection with a
   whole-handshake deadline, a hello cap and a cap on concurrent
   unauthenticated connections, all injected by the caller and validated (a
   zero or negative value is an error, not a default, and the hub does not
   serve without them). The box
   side limits its own pre-auth reads to 4096 bytes and 15 seconds. The core
   fixes no production defaults for the deadline and the concurrency cap; the
   config step that owns them: my proposal, not code, is 10 seconds and 64
   connections. Is that
   set enough, and are those the right orders of magnitude?
