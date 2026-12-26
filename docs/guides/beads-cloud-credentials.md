---
title: "Authenticate a City to Beads Cloud"
description: Give a city's bead store, its agents and its gates one Beads Cloud API key through bd's credentials file, and share one short-lived token between them.
---

A city whose workspace is connected to Beads Cloud reaches it from several
places at once:

- the orchestrator, which opens the bead store in process;
- every `bd` your agents run;
- every `bd` that gates and orders run.

All of them read the same **credentials file**: bd's per-user file of
`[host:port]` sections. So one section configures the whole city.

With Beads 1.5, that section can hold an API key instead of a token. Each
process then exchanges the key for a short-lived token, and **every process
shares that token**. A city of hundreds of sessions makes about one exchange
per key every 80 seconds, however many processes it runs.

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

2. Add a section for the Beads Cloud host to `~/.config/beads/credentials`:

   ```ini
   [api.gascity.com:443]
   method             = client_credentials
   token_endpoint     = https://api.gascity.com/sts/v0/key-token
   # the key id from the console
   client_id          = <key id>
   # an absolute path to the file from step 1
   client_secret_file = /home/you/.config/beads/beads-cloud.key
   scope              = beads:issues.read beads:issues.create beads:issues.update beads:issues.close beads:issues.reopen beads:issues.claim beads:issues.claimnext beads:issues.release beads:issues.metadata.cas beads:issues.batchapply beads:issues.batchclose beads:dependencies.add beads:dependencies.remove beads:config.read beads:config.set beads:config.unset beads:memories.read beads:memories.remember beads:memories.forget beads:events.read beads:events.stream
   audience           = beads
   ```

   Some rules for this file:

   - `#` starts a comment anywhere on a line, so no value can contain `#`.
   - `bd` refuses a secret written inline; the secret always lives in its own file.
   - `bd` refuses a secret file that other users can read.

3. Check that the key works. Neither command prints a token or the key.

   ```bash
   bd auth login https://api.gascity.com          # exchanges the key once and prints when the token expires
   bd auth status https://api.gascity.com --check # which section and method answer, and whether the server accepts them
   ```

   `gc bd auth status --check` does the same for the city's own workspace,
   without naming the URL.

## Where each part of the city finds it

| Process | How it finds the credentials file |
|---|---|
| The orchestrator's in-process bead store | Your home directory's default path, `~/.config/beads/credentials`. The supervisor service carries `HOME`. |
| Agents' `bd` | The same default path. Agent sessions run with your home directory. |
| Gates and conditions | Gas City passes them the credentials file's absolute path, because they run with `HOME` set to the city directory. |
| A credentials file somewhere else | Name it in `BEADS_CREDENTIALS_FILE`, as an **absolute** path. Gas City passes it on to the supervisor, sessions and gates. |

A relative `BEADS_CREDENTIALS_FILE` still works, but each process then caches
its token alone instead of sharing it.

## How the token is shared

Each process reuses a token until shortly before it expires; a 90-second token
is reused for about 80 seconds. Processes running as the same user share it
through a cache file under the credentials file's directory, in `auth/cc/`.
That directory is created mode 0700 and each entry 0600.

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

## Moving off the token command

A city can also authenticate with `BEADS_HTTP_TOKEN_COMMAND`, a command that
exchanges the key with `curl` and prints a token. That still works with `bd`
1.4 and earlier. But every `bd` process runs the command for itself, and a
busy city can exceed the 60 exchanges per key per minute that Beads Cloud
allows. Replace it with the `client_credentials` section above.

`BEADS_HTTP_TOKEN` and `BEADS_HTTP_TOKEN_COMMAND` take precedence over the
credentials file, so unset them once the section works.

## When something is refused

- **A refusal names its credential.** It says which environment variable,
  section or method supplied the refused credential, or that none was
  configured for the host. Run `bd auth status <url> --check` to see the
  server's answer.
- **`gc doctor`** reports the `bd` the city runs against the range this `gc`
  supports.
- **To send every bead-store operation through `bd`**, set
  `native_transport = "off"` in `[beads]`. The orchestrator then stops
  opening the store in process. This is a way to isolate a problem, not a
  fix: both paths read the same credentials file.
