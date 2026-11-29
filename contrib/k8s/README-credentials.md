# Claude credentials on Kubernetes

A Claude session in a pod needs credentials, and a pod is a bigger target than your
workstation: anything that can read the Secret can read what is in it. The
`claude-credentials` Secret therefore carries an **access token only**. The refresh
token, which can mint new access tokens indefinitely, stays on the host.

The cost is that pod credentials expire. This page covers what the Secret holds,
how long it lasts, and how to renew it.

## What goes into the Secret

Both ways of producing the Secret copy `.credentials.json` with
`claudeAiOauth.refreshToken` removed and pass every other field through unchanged.

| Source file in `CLAUDE_CONFIG_SRC` / `CLAUDE_DIR` | Secret key | Handling |
|---|---|---|
| `.credentials.json` (required) | `.credentials.json` | Access-only copy: `refreshToken` removed |
| `settings.json` (optional) | `settings.json` | Copied as is |
| `.claude.json` (optional) | `.claude.json` | Copied as is |

Your host files are only read, never modified. Git credentials live in a separate
`git-credentials` Secret that these commands do not touch.

```bash
# One-off, from a config directory
make k8s-secret CLAUDE_CONFIG_SRC=~/.claude GC_K8S_NAMESPACE=gc

# Compare with the host and update when they differ; `deploy` runs this first
contrib/session-scripts/gc-controller-k8s sync-creds
```

If `.credentials.json` has no usable `claudeAiOauth.accessToken` (malformed JSON,
a different shape, an empty token), both commands exit non-zero and leave the
existing Secret as it was. A host file that is already refresh-free is accepted.

## Expiry and renewal

The access token carries an `expiresAt` timestamp. Claude in a pod can use the
token until then and cannot renew it: the pod holds no refresh token, and nothing
in a pod refreshes credentials on its own. Once the token expires, sessions in
that pod fail to authenticate.

A pod reads the Secret once, when it starts, and copies it into `~/.claude`.
Updating the Secret reaches pods started afterwards; running pods keep the copy
they started with.

To renew:

1. On the host, use Claude Code (or sign in again) so `~/.claude/.credentials.json`
   holds a fresh access token.
2. Run `contrib/session-scripts/gc-controller-k8s sync-creds`, or
   `make k8s-secret CLAUDE_CONFIG_SRC=~/.claude`.
3. Start new sessions. Restart any pod that must pick up the new token.

To check expiry without printing the token:

```bash
jq '.claudeAiOauth.expiresAt / 1000 | floor | todate' ~/.claude/.credentials.json
```

## Checking the Secret

Neither command prints a token. This reports whether the Secret still holds a
refresh token; `false` is the expected answer:

```bash
kubectl -n gc get secret claude-credentials -o jsonpath='{.data.\.credentials\.json}' \
  | base64 -d | jq '.claudeAiOauth | has("refreshToken")'
```

A Secret written by an older version of these commands may hold the refresh token.
`sync-creds` replaces it with the access-only copy the next time it runs.
