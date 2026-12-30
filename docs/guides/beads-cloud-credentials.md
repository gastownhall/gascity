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

On the controller's machine, all of them read the same **credentials file**,
bd's per-user file of `[host:port]` sections. From Beads 1.5, a section can
name your API key and let `bd` exchange it for a short-lived token. Every one
of those processes then shares the token through a cache: a city makes about
one exchange per key every 80 seconds, however many processes it runs. Each
agent box that runs elsewhere, such as a Kubernetes pod, adds its own
exchanges (see [Sessions that run elsewhere](#sessions-that-run-elsewhere)).

## What you need

| Need | Why |
|---|---|
| `gc` 1.6.0 or newer | Its in-process bead store reads the credentials-file `method` sections. |
| `bd` 1.5.0 or newer for every `bd` the city runs, including copies elsewhere on your `PATH` (`which -a bd`) | An older `bd` reads only `password` from a section and sends no credential. Upgrade `beads` and `gascity` together. |
| A Beads Cloud API key, and its key id | The key id is shown next to the key in the Beads Cloud console. |

The city's workspace must already be connected to Beads Cloud with
`bd connect <url>`. Connecting writes the server address beside the
workspace, and never a credential. To create a new city on Beads Cloud,
configure the key first, then follow
[Create a city on Beads Cloud](#create-a-city-on-beads-cloud).

Connect a new city to a project that holds no other city's sessions, mail or
workflow steps: a split city's first start refuses on one that does (see
"Starting a split city on a store that already has beads" in the
[split storage runbook](/runbooks/split-storage-classes)).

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
     key. Two of the scopes above serve Gas City's cleanup. Without
     `beads:issues.delete`, a molecule that fails partway through creation
     has its beads closed rather than deleted. The `reaper` order's
     `gc bd purge` and `gc bd prune` need `beads:issues.sweep`.

3. Check that the key works. A token environment variable outranks the file,
   and so does a login that `bd remote login` saved for this URL. So run the
   checks with those variables unset, and with `BD_NO_PERSONAL_REMOTES=1`,
   which Gas City sets for every `bd` in the city and which makes `bd` ignore
   saved logins. Neither command prints a token or the key.

   ```bash
   env -u BEADS_HTTP_TOKEN -u BEADS_HTTP_TOKEN_COMMAND BD_NO_PERSONAL_REMOTES=1 \
     bd auth login https://api.gascity.com          # exchanges the key once and prints when the token expires
   env -u BEADS_HTTP_TOKEN -u BEADS_HTTP_TOKEN_COMMAND BD_NO_PERSONAL_REMOTES=1 \
     bd auth status https://api.gascity.com/beads/api/v0/projects/<project-id> --check # which section and method answer, and whether the server accepts them
   ```

   `bd auth status --check` needs your project's URL, as above: on the bare
   host it gets a 404. `gc bd auth status --check` does the same for the city's own workspace,
   without naming the URL. It runs in your shell's environment, so it checks
   what the city sees only when your shell and the supervisor read the same
   credentials file and set no token variable.

## Create a city on Beads Cloud

With the key configured, connect a new, empty directory to a new, empty
project, then create the city in it. Use a new project, because the city reads
every bead in it. Do not run `bd init` in the directory, because it would
disconnect it. In this release, Gas City supports Beads Cloud prerelease
projects only (see the release notes' Known Issues). Prerelease projects live
on `api.prerelease.gascity.com`, so the credentials section above is
`[api.prerelease.gascity.com:443]`, with
`token_endpoint = https://api.prerelease.gascity.com/sts/v0/key-token`.

```bash
mkdir ~/mycity && cd ~/mycity
bd connect https://api.prerelease.gascity.com/beads/api/v0/projects/<project id> --expect-project-id <project id>
gc init --template minimal --default-provider claude --no-start ~/mycity
```

`bd connect` prints the project's issue prefix. The city's beads carry it.

## Where each part of the city finds it

| Process | How it finds the credentials file |
|---|---|
| The orchestrator's in-process bead store | Your home directory's default path, `~/.config/beads/credentials`. The supervisor service carries `HOME`. |
| Agents' `bd` on the controller's machine | The same file, passed to each session by its absolute path. |
| Gates and conditions | The same file by its absolute path, because gates run with `HOME` set to the city directory. |
| Orders | The same file by its absolute path. |
| A credentials file somewhere else | Name it in `BEADS_CREDENTIALS_FILE`, with an absolute path, in the environment `gc start` runs in. Gas City passes it on to the supervisor, gates, orders and the sessions on the controller's machine. |
| Agents in Kubernetes pods, on ssh boxes, or under an exec runtime whose `protocol` handshake does not declare `"locality": "local"` (the bundled `gc-session-k8s` and `gc-session-docker` among them) | Not from the controller. See [Sessions that run elsewhere](#sessions-that-run-elsewhere). |

Use an absolute path: `bd` resolves a relative `BEADS_CREDENTIALS_FILE` against
each process's own working directory, and turns its token cache off for it. On
Windows the default path is `%APPDATA%\beads\credentials` rather than one under
your home directory.

The supervisor serves every city you run and reads one credentials file, and
a section names a host and port, not a city. So each Beads Cloud host gets
one API key per user account on the machine. For the orchestrator and that
city's agents on the controller's machine, Gas City ignores a
`BEADS_CREDENTIALS_FILE` set for one city in `[workspace.env]`, or in a
provider's or an agent's environment: they use the file named in the
environment `gc start` runs in, and `gc` warns once. Agents whose sessions run
elsewhere use the value you set (see
[Sessions that run elsewhere](#sessions-that-run-elsewhere)).

Behind an egress proxy, set `HTTPS_PROXY` (and `NO_PROXY`) in the environment
`gc start` runs in. In a city with a Beads Cloud store, Gas City carries them
to the supervisor, the gates and the sessions on the controller's machine. The
supervisor then uses the proxy for all of its outbound traffic, and keeps the
value it captured until the service file is rewritten.

## Sessions that run elsewhere

Sessions in Kubernetes pods, on ssh boxes, or under an exec runtime whose
`protocol` handshake does not declare `"locality": "local"` (a
`gc-session-docker` container on the controller's machine included) do not
receive the controller's credentials file, token command, CA file, plain-http
consent (`BEADS_HTTP_ALLOW_INSECURE`) or proxy settings, because those name
files and a network on the controller's machine. They get those settings only
as `[workspace.env]`, a provider's or an agent's env sets them, and otherwise
use the box's own. Gas City never sends them a raw `BEADS_HTTP_TOKEN`, even
one set there, because it would be stored in a pod spec or on the box. To
authenticate `bd` there:

- Put a credentials file and its key file on the box, in a directory that the
  user `bd` runs as owns and can write. Make both files mode 600 and owned by
  that user, and have `client_secret_file` name the key file's path on the
  box. `bd` keeps its token cache in that directory, so each box makes its own
  exchanges, about one every 80 seconds while it runs `bd`: some 80 busy boxes
  on one key reach its limit of 60 a minute.
- Set `BEADS_CREDENTIALS_FILE` in the agent's env to the file's absolute path
  on the box, written out in full: Gas City expands `$HOME` in an env value
  from the controller's environment.
- Run `bd` 1.5.0 or newer on the box. `gc start` and `gc doctor` check only
  the controller's `bd`.
- Kubernetes mounts a Secret read-only, with root-owned files of mode 0644, so
  `bd` refuses a key file there and keeps no token cache beside a credentials
  file there. With the native Kubernetes provider, mount the Secret at another
  path through `[session.k8s] secret_mounts`, and copy both files out with
  `install -m 600` in the agent's `pre_start`, which runs in the pod. List
  `{ secret = "claude-credentials", mount_path = "/tmp/claude-secret" }` too,
  because a non-empty `secret_mounts` replaces that default. The bundled
  `gc-session-k8s` mounts only `claude-credentials`, so the files must come
  from its image or be copied out of that secret the same way.
- Behind a proxy or a private certificate authority, set `HTTPS_PROXY` and
  `NO_PROXY`, or `BEADS_HTTP_CA_FILE`, in the same env, naming the box's proxy
  and files.

Gas City 1.6.0 does not test these session providers with a Beads Cloud store.

## Rigs in a Beads Cloud city

A rig keeps its beads in a store of its own. In a city whose work store is a
Beads Cloud project, that store is another Beads Cloud project. Such a city
takes only rigs on Beads Cloud projects: Gas City cannot create a project, and
it refuses a rig with a local store. `gc rig add` refuses a directory that is
not connected to a project, and writes nothing:

```text
gc rig add: this city's work store is the hosted project <city project id>, so a rig needs a hosted project of its own, and /home/you/src/app is not connected to one ...
```

The rig's project must meet three conditions, and `gc rig add` checks each
before it writes anything:

- **It is not the city's project.** Gas City keeps one store for the city and
  one for each rig, and two of them on one project would each read every bead
  in it.
- **Its issue prefix differs from the city project's and every other rig's.**
  Gas City routes a bead to its store by the prefix of its ID. `bd connect`
  prints a project's prefix, and `bd` cannot change it. Projects created
  before the Beads Cloud service update all share `bdp`, so at most one of a
  city's projects can be such a project. Projects created after the update get
  their own prefix. A rig whose project mints the city project's prefix is
  refused with `mints bead IDs with prefix "<prefix>", the prefix the city's
  own project mints`. One that mints another rig's prefix is refused because
  that rig holds it.
- **The city's key can read it.** The city and its rigs present the one
  `[host:port]` section of your credentials file, so its API key must reach
  both projects with the same scopes. On Beads Cloud, that means a project in
  the same organization. A rig whose project the key cannot read is refused
  with `cannot be read with this city's credentials`.

To add a rig:

1. Create a project for the rig in the Beads Cloud console, in the same
   organization as the city's project.
2. Connect the rig's directory to that project. Do not run `bd init` there.
   Check that the issue prefix `bd connect` prints differs from the city
   project's.

   ```bash
   cd ~/src/app
   bd connect https://api.prerelease.gascity.com/beads/api/v0/projects/<rig project id> --expect-project-id <rig project id>
   ```

3. Register the connected directory as a rig. The rig takes its project's
   issue prefix.

   ```bash
   gc rig add ~/src/app --adopt
   ```

The API's rig create cannot adopt a directory, so in a Beads Cloud city it
refuses every rig and names these steps.

An earlier Gas City could add a rig to a Beads Cloud city without a project of
its own. Such a rig has no store, and `gc rig list` shows it as `Beads: not
initialized`. None of its own pool sessions start, and work slung to it fails.
The rest of the city carries on, and the controller logs the rig. Remove it
promptly with `gc rig remove <rig>`, then add it again as above. While it stays
registered, the controller reads its session view as partial on every tick, so
city-wide housekeeping waits: retiring sessions no longer wanted, rolling back
stale pending creates, draining and parking seats, and releasing orphaned
work.

A rig whose project exists but cannot be read still stops new pool sessions
across the whole city, until the project can be read again. That happens, for
example, when the key no longer reaches the project. `gc rig suspend <rig>`
takes the rig out of those checks until `gc rig resume <rig>`. To take it out
for good, use `gc rig remove <rig>`.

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

Keep the city on its workspace connection and the credentials file. A login
that `bd remote login` saves does not authenticate the city: Gas City sets
`BD_NO_PERSONAL_REMOTES=1` for every `bd` it starts and in every agent
session, which makes `bd` ignore saved logins, and its in-process bead store
never reads them. A `BD_NO_PERSONAL_REMOTES` set in a city's
`[workspace.env]`, or in a provider's or agent's env, still wins in that
city's sessions.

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
  configured for the host. Run
  `BD_NO_PERSONAL_REMOTES=1 bd auth status <url> --check` to see the server's
  answer.
- **`gc doctor`** reports the `bd` the city runs against the range this `gc`
  supports. `gc start` and `gc doctor` refuse a section that uses `method`
  while the city runs a `bd` older than 1.5.0, unless the section also keeps a
  `password` for that older `bd`. `GC_BD_VERSION_GUARD=warn` turns the
  refusal into a warning.
- **A private certificate authority** needs two settings that name the same
  file. The orchestrator's in-process store reads the CA from the workspace
  connection (`bd connect <url> --ca-file /abs/ca.pem`). The key exchange
  reads it only from the environment
  (`BEADS_HTTP_CA_FILE=api.gascity.com=/abs/ca.pem`, set where `gc start`
  runs). `bd` refuses the two if they name different files.
- **To send every bead-store operation through `bd`**, set
  `native_transport = "off"` in `[beads]`. The orchestrator then stops
  opening the store in process. This isolates a problem rather than fixing
  it: both paths read the same credentials file.
