---
title: "Authenticate a City to Beads Cloud"
description: Give a city's bead store, its agents, gates and orders one Beads Cloud API key through bd's credentials file, and share one short-lived token between them.
---

Beads Cloud allows 60 token exchanges per API key per minute. A city that
authenticates with a token command spends one exchange in every `bd` process
it starts, so a busy city with hundreds of sessions runs out.

A city reaches Beads Cloud from several places at once:

- the orchestrator, which opens the bead store in process;
- every `bd` your agents run;
- every `bd` that gates and orders run.

All of them read the same **credentials file**, bd's per-user file of
`[host:port]` sections. From Beads 1.5, a section can name your API key and
let `bd` exchange it for a short-lived token. Every one of those processes
then shares the token through a cache: a city makes about one exchange per
key every 80 seconds, however many processes it runs.

## What you need

| Need | Why |
|---|---|
| `gc` 1.6.0 or newer | Its in-process bead store reads the credentials-file `method` sections. |
| `bd` 1.5.0 or newer for every `bd` the city runs, including copies elsewhere on your `PATH` (`which -a bd`) | An older `bd` reads only `password` from a section and sends no credential. Upgrade `beads` and `gascity` together. |
| A Beads Cloud API key, and its key id | The key id is shown next to the key in the Beads Cloud console. |

The city's workspace must already be connected to Beads Cloud with
`bd connect`. Connecting writes the server address beside the workspace, and
never a credential.

## Configure the key

1. Save the key on its own in a file that only you can read:

   ```bash
   mkdir -p ~/.config/beads
   install -m 600 /dev/null ~/.config/beads/beads-cloud.key
   # open the file in your editor and paste the key, alone on one line
   ```

   Editing the file keeps the key out of your shell history.

2. Add a section for the Beads Cloud host to `~/.config/beads/credentials`,
   and keep that file private too (`chmod 600 ~/.config/beads/credentials`;
   `bd` warns on every read when other users can read it):

   ```ini
   [api.gascity.com:443]
   method             = client_credentials
   token_endpoint     = https://api.gascity.com/sts/v0/key-token
   # the key id from the console
   client_id          = <key id>
   # an absolute path to the file from step 1
   client_secret_file = /home/you/.config/beads/beads-cloud.key
   scope              = beads:issues.read beads:issues.create beads:issues.update beads:issues.close beads:issues.reopen beads:issues.claim beads:issues.claimnext beads:issues.release beads:issues.delete beads:issues.sweep beads:issues.metadata.cas beads:issues.batchapply beads:issues.batchclose beads:dependencies.add beads:dependencies.remove beads:config.read beads:config.set beads:config.unset beads:memories.read beads:memories.remember beads:memories.forget beads:events.read beads:events.stream
   audience           = beads
   ```

   Rules for this file:

   - `#` starts a comment anywhere on a line, so no value can contain `#`.
   - The secret always lives in its own file: `bd` refuses a secret written
     inline, and a secret file that other users can read.
   - Use `client_secret_file`. The `client_secret_env` form names an
     environment variable that Gas City does not carry to the supervisor,
     sessions or gates.
   - The token carries only the scopes both requested here and granted to the
     key. Gas City's own cleanup needs `beads:issues.delete` and
     `beads:issues.sweep`.

3. Check that the key works. A token environment variable outranks the file,
   so run the checks with those variables unset. Neither command prints a
   token or the key.

   ```bash
   env -u BEADS_HTTP_TOKEN -u BEADS_HTTP_TOKEN_COMMAND \
     bd auth login https://api.gascity.com          # exchanges the key once and prints when the token expires
   env -u BEADS_HTTP_TOKEN -u BEADS_HTTP_TOKEN_COMMAND \
     bd auth status https://api.gascity.com --check # which section and method answer, and whether the server accepts them
   ```

   `gc bd auth status --check` does the same for the city's own workspace,
   without naming the URL. It runs in your shell's environment, so it checks
   what the city sees only when your shell and the supervisor read the same
   credentials file and set no token variable.

## Where each part of the city finds it

| Process | How it finds the credentials file |
|---|---|
| The orchestrator's in-process bead store | Your home directory's default path, `~/.config/beads/credentials`. The supervisor service carries `HOME`. |
| Agents' `bd` | The same file, passed to each session by its absolute path. |
| Gates and conditions | The same file by its absolute path, because gates run with `HOME` set to the city directory. |
| Orders | The same file by its absolute path. |
| A credentials file somewhere else | Name it in `BEADS_CREDENTIALS_FILE`, with an absolute path, in the environment `gc start` runs in. Gas City passes it on to the supervisor, sessions, gates and orders. |
| Agents in Kubernetes pods, on ssh boxes, or under an exec runtime that does not declare its boxes local | Not from the controller. Gas City sends these sessions none of its own credential settings and never a raw `BEADS_HTTP_TOKEN`, because they name files and a network on the controller's machine. Put a credentials file on the box (for Kubernetes, mount it through `[session.k8s] secret_mounts`) and set `BEADS_CREDENTIALS_FILE` to its path in the agent's env. Gas City 1.6.0 does not test these session providers with a Beads Cloud store. |

Use an absolute path: `bd` resolves a relative `BEADS_CREDENTIALS_FILE` against
each process's own working directory, and turns its token cache off for it. On
Windows the default path is `%APPDATA%\beads\credentials` rather than one under
your home directory.

The supervisor serves every city you run and reads one credentials file, and
a section names a host and port, not a city. So each Beads Cloud host gets
one API key per user account on the machine. Gas City ignores a
`BEADS_CREDENTIALS_FILE` set for one city in `[workspace.env]`, or in a
provider's or an agent's environment: the orchestrator and that city's agents
on this machine both use the file named in the environment `gc start` runs in,
and `gc` warns once. Only agents whose sessions run elsewhere, in the last row
of the table, use the value you set.

Behind an egress proxy, set `HTTPS_PROXY` (and `NO_PROXY`) in the environment
`gc start` runs in. Gas City carries them to the supervisor, sessions and gates
of a city with a Beads Cloud store. The supervisor then uses the proxy for all
of its outbound traffic, and keeps the value it captured until the service
file is rewritten. Sessions that run elsewhere get a proxy only from
`[workspace.env]` or the agent's env.

## How the token is shared

Each process reuses a token until shortly before it expires; a 90-second token
is reused for about 80 seconds. Processes running as the same user share it
through a cache file in the `auth/cc/` directory beside the credentials file.
That directory is created mode 0700, and each entry 0600.

When the server refuses a token, `bd` drops it from the cache, exchanges the
key once, and retries once. A burst of refusals still causes only one exchange.

`bd auth logout https://api.gascity.com` deletes the cached tokens for that
section.

## Use a credential helper instead

To fetch the secret from a password manager or a corporate tool, point the
section at a `bd` credential helper:

```ini
[api.gascity.com:443]
method = helper
# an absolute path, because a service's or gate's PATH may not include it
helper = /usr/local/bin/bd-credential-example
```

The helper's documentation lists the `helper.<key>` settings it reads.
`bd auth login https://api.gascity.com` runs the helper's own login step in
your terminal.

Keep the city on its workspace connection and the credentials file: Gas City
and the processes it starts never use a named remote, so tokens that
`bd remote login` stores in the system keychain do not authenticate the city.

## Move off the token command

A city can also authenticate with `BEADS_HTTP_TOKEN_COMMAND`, a command that
exchanges the key with `curl` and prints a token. That also works with `bd`
1.4, but every `bd` process runs the command for itself.

A leftover `BEADS_HTTP_TOKEN_COMMAND` or `BEADS_HTTP_TOKEN` outranks the
credentials file and keeps the old command in use. Once the section works:

1. Remove both variables everywhere they are set:
   - your shell profile;
   - `$GC_HOME/secrets.env` (by default `~/.gc/secrets.env`);
   - on macOS, the launchd environment (`launchctl unsetenv BEADS_HTTP_TOKEN_COMMAND`
     and `launchctl unsetenv BEADS_HTTP_TOKEN`);
   - `GC_SUPERVISOR_ENV`, if it names either one;
   - a city's `[workspace.env]`, or a provider's or agent's environment, which
     would still win in that city's sessions.
2. Open a new shell, or run `unset BEADS_HTTP_TOKEN_COMMAND BEADS_HTTP_TOKEN`,
   so the service file is not rewritten with the old values. Then rewrite the
   supervisor service and restart it, and restart the city:

   ```bash
   gc supervisor install                      # rewrites the service file
   gc supervisor stop && gc supervisor start  # the supervisor picks up the new environment
   gc restart
   ```

   New sessions start with any token variable the supervisor no longer holds
   unset.
3. From an agent session, check that `bd auth status --check` names the
   `client_credentials` method.

## When something is refused

- **A refusal names its credential.** It says which environment variable,
  section or method supplied the refused credential, or that none was
  configured for the host. Run `bd auth status <url> --check` to see the
  server's answer.
- **`gc doctor`** reports the `bd` the city runs against the range this `gc`
  supports. `gc start` and `gc doctor` refuse a section that uses `method`
  while the city runs a `bd` older than 1.5.0, unless the section also keeps a
  `password` for that older `bd`. `GC_BD_VERSION_GUARD=warn` turns the
  refusal into a warning.
- **A private certificate authority** needs two settings that name the same
  file. The orchestrator's in-process store reads the CA from the workspace
  connection (`bd connect --ca-file /abs/ca.pem`). The key exchange reads it
  only from the environment
  (`BEADS_HTTP_CA_FILE=api.gascity.com=/abs/ca.pem`, set where `gc start`
  runs). `bd` refuses the two if they name different files.
- **To send every bead-store operation through `bd`**, set
  `native_transport = "off"` in `[beads]`. The orchestrator then stops
  opening the store in process. This isolates a problem rather than fixing
  it: both paths read the same credentials file.
