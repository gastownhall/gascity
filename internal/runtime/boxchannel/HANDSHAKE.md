# Option-B handshake: reviewer packet

This is the review packet for the runtime-channel handshake (DESIGN-1 section
8.6, option B). It sits beside the code it covers: `handshake.go` (key
derivation and proofs), `auth.go` (hub state machine and box proof check),
`tls.go` (trust modes), `preauth.go` (pre-authentication limits), `hub.go` and
`box.go` (the two ends). A named reviewer's `CRYPTO-REVIEW-SIGNOFF` covers an
exact merge head; a later change to these files needs a restatement.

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

The pre-authentication read limit is the hello cap (default 64 KiB; the box's
own read limit is 4096 bytes before authentication). After authentication both
ends raise the limit to 1 MiB for TEXT frames.

## 4. Failure edges

Each edge names the layer that ends it and what an observer sees.

| Failure | Layer | Observable |
|---|---|---|
| Wrong SPKI pin (pinned mode) | TLS | Box's handshake fails inside `VerifyConnection`. No upgrade request, no hello, zero application bytes, zero handler calls. |
| Untrusted, expired or wrong-host chain (system mode) | TLS | Same as above. |
| TLS 1.2 offered | TLS | The handshake fails; no upgrade. |
| Plain HTTP request to the hub, or no completed TLS 1.3 handshake | HTTP | 426 before any work. Nothing is read, counted or registered. |
| Pre-auth slots full | HTTP | 503 before the upgrade. |
| Malformed hello, wrong stage, unknown or binary frame before auth | websocket | Close code 1008 |
| Non-canonical launch id, stale pod UID, unsynced cache, verifier error | websocket | Close code 1008 |
| Bad `proof_b` | websocket | Close code 1008 |
| Entropy failure, exporter unavailable, registration refused | websocket | Close code 1008 |
| Whole-handshake deadline, hello over cap | websocket | Connection closed by the hub with no data processed. |
| Bad `proof_h` (box side) | websocket | Box closes with 1008 and sends no proof. |

The generic close code is **1008** (`authCloseCode`). Every websocket-state negative shares it (the
nine named T6 negatives). The failure class (`stale_launch`,
`malformed_hello`, `pod_cache_unsynced`, `pod_verifier_error`, `bad_proof`,
`out_of_order`, `register_failed`, `entropy_failure`, `exporter_unavailable`)
goes to the `gc.runtime_channel.auth_failures` counter and the log only. It
carries no key, nonce, proof or input. A close frame carries no reason text.

## 5. Threat rows 1 to 7 (DESIGN-1 section 13) mapped to tests

| # | Threat and control | Tests |
|---|---|---|
| 1 | No inbound listener in the pod | The box dials out only (`serveBoxConnection`); the package starts no listener on the box side. The port scan and the NetworkPolicy belong to the pod backend and its lane. **No core test claims this row.** |
| 2 | Cross-session impersonation: per-launch, per-session key | `TestLaunchKeySeparatesSessionAndLaunch`, `TestLaunchKeyKnownAnswers`, `TestMutualProofBindsEveryInput` |
| 3 | MITM or relay: proofs bound to the TLS exporter | `TestStandardLibraryTLSExporterBindsTheActualConnection`, `TestMutualProofKnownAnswers`, `TestHubAuthenticationFailureClosesWebsocketWithoutProcessingData` (the "bad box proof" case first checks `proof_h` against an exporter taken from the real connection), `TestBoxNeverSendsProofOrDataAfterInvalidHubProof`, `TestBoxVerifiesHubBeforeEmittingItsProof` |
| 4 | Rogue endpoint: SPKI pin | `TestChannelTLSBothTrustModesAndPreUpgradeRefusals` (wrong pin, untrusted, expired, wrong host, TLS 1.2), `TestHubRequiresTLS13`, `TestBoxRequiresTLS13` |
| 5 | Replay of a deleted pod's key: pod UID and launch id | `TestAuthenticationRejectsNoncanonicalLaunchAsStale`, `TestAuthenticationRefusesUnsyncedOrFailedPodVerification`, `TestRegistrySupersedesOnlyTheSameSessionAndKeepsReplacement`, `TestRegistryMissingOrOldLaunchIsImmediatelyUnavailable`, the "stale pod UID" case of `TestHubAuthenticationFailureClosesWebsocketWithoutProcessingData` |
| 6 | Guessing oracle: one generic close code | `TestAuthenticationNegativeMatrixSharesGenericCloseAndProcessesNothing`, `TestHubAuthenticationFailureClosesWebsocketWithoutProcessingData`, `TestAuthenticationRegistersOnlyAfterBothProofs`, `TestHubDoesNotAuthenticateAnOrdinaryHTTPRequest` |
| 7 | Frames from a box are untrusted | `TestControlDecoderRejectsMalformedOrUnknownFrames`, `TestControlLimitCountsSerializedBytes`, `TestControlEncoderEnforcesEncodedByteLimit`, `TestHubControlLimitAppliesToRealSerializedMessages`, `TestHubRejectsUnknownBoxFrameAndInvalidBinaryBoundaries`, `TestBoxClosesOnUnknownHubFrameAndOversizedMessages`, `TestUnknownOperationDecodesWithoutBecomingUnknownFrame` |

Related: `TestNonceRandomnessAndEntropyFailure` (fresh nonces; an entropy
failure fabricates none), the pre-authentication budget tests
(`TestPreAuthBudgetEnforcesAndReleasesConfiguredConcurrency`,
`TestPreAuthHelloCapAndWholeHandshakeDeadline`,
`TestPreAuthBudgetRejectsInvalidConfiguration`), and the master-key and TLS
identity persistence tests.

## 6. Accepted residual risk

DESIGN-1 section 8.6 accepts this: the box agent process can read its own
derived key `K` from its mounted Secret, so a compromised agent can
impersonate **its own session** and no other. `K_master` never leaves the hub,
and a key derived for one session and launch authenticates nothing else.

Also unchanged by this packet: an operator who rotates `K_master` or the hub's
TLS identity invalidates running boxes (drain first), and a Secret is as safe
as the cluster's etcd encryption makes it.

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
   whole-handshake deadline, a hello cap (64 KiB by default) and a cap on
   concurrent unauthenticated connections, all injected by the caller and
   validated (a zero or negative value is an error, not a default). The box
   side limits its own pre-auth reads to 4096 bytes and 15 seconds. The core
   fixes no production defaults for the deadline and the concurrency cap; the
   config step that owns them: my proposal, not code, is 10 seconds and 64
   connections. Is that
   set enough, and are those the right orders of magnitude?
