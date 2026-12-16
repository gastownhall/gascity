// Behavioral tests for the embedded OpenCode and MiMo Code plugins.
//
// Run directly with `node --test internal/hooks/opencode_plugin.test.mjs`;
// TestProviderPluginNodeSuite (plugin_node_test.go) runs the same file under
// `go test ./internal/hooks` whenever node is on PATH.
//
// The plugins resolve gc through GC_BIN at module load, so each suite points
// GC_BIN at a fake gc script before importing the plugin. The fake answers
// `prime --hook` with a fixed role prompt and `nudge drain --inject` with a
// clock line that changes on every call, mirroring the real command, which
// reads its hook input to EOF and then emits `Current time: ...` even when
// the queue is empty.

import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const ROLE = "ROLE PROMPT: you are the configured agent.";
const AGENT_PROMPT = "PROVIDER SYSTEM PROMPT";
const ENVIRONMENT = "AGENTS.md instructions\n\nskills";
const HEADER = `${AGENT_PROMPT}\n\n${ENVIRONMENT}`;
const MAIL = "You have unread mail.";
const CLOCK_PREFIX = "Current time: tick-";

// The suite deadline. The fake drain reads its stdin to EOF, so a plugin that
// leaves the child's stdin open stalls every drain until the plugin's 30s
// exec timeout; this budget fails the suite well before that adds up.
const SUITE_TIMEOUT_MS = 20000;

// Resolved from import.meta.url rather than import.meta.dirname (Node 20.11+):
// the PATH Bazel pins for tests can resolve an older system node.
const overlayDir = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "..",
  "bootstrap",
  "packs",
  "core",
  "overlay",
  "per-provider",
);

const plugins = [
  {
    name: "opencode",
    source: path.join(overlayDir, "opencode", ".opencode", "plugins", "gascity.js"),
  },
  {
    name: "mimocode",
    source: path.join(overlayDir, "mimocode", ".mimocode", "plugin", "gascity.js"),
  },
];

// Fake gc: state lives in files under the temp dir so successive drains
// observe each other and the tests can reset between cases. Every
// `nudge drain` call appends a line to the drain log, which drainCount
// counts; the clock counter only numbers the clock lines, because two
// overlapping drains can both read it before either writes it back. Every
// `prime --hook` call appends the GC_PROVIDER_SESSION_ID it was given to the
// prime log, and GC_FAKE_PRIME_STAMP marks the output the way the real
// command bakes the current time into its beacon, so a test can tell a
// refreshed prime from the cached one. Every call of any kind appends its
// arguments to the call log. `handoff --auto` fails when GC_ALIAS,
// GC_SESSION_ID and GC_AGENT are all blank, the first check the real command
// makes (cmd/gc/session_target.go). GC_FAKE_PRIME_FAIL makes `prime --hook`
// fail and GC_FAKE_PRIME_EMPTY makes it print nothing, as it does in a
// suspended city; both are still logged. GC_FAKE_MAIL_FAIL makes `mail check`
// fail. With GC_FAKE_RENDEZVOUS naming a listening port, `nudge drain` and
// `mail check` each wait up to 10s for the test to acknowledge both arrivals.
// Neither can finish before the other starts, so serial reads fail.
function writeFakeGc(dir) {
  const counter = path.join(dir, "drain-count");
  const drainLog = path.join(dir, "drain-log");
  const primeLog = path.join(dir, "prime-log");
  const callLog = path.join(dir, "call-log");
  const script = `#!/bin/sh
printf '%s\\n' "$*" >> "${callLog}"
rendezvous() {
  [ -n "\${GC_FAKE_RENDEZVOUS:-}" ] || return 0
  "${process.execPath}" -e '
    const net = require("node:net");
    const [port, self, peer] = process.argv.slice(1);
    const timer = setTimeout(() => {
      console.error(self + " ran without " + peer);
      process.exit(3);
    }, 10000).unref();
    const socket = net.createConnection({ host: "127.0.0.1", port: Number(port) }, () => {
      socket.write(self + "\\n");
    });
    let reply = "";
    socket.on("data", (data) => { reply += data; });
    socket.on("end", () => {
      clearTimeout(timer);
      if (reply !== "ready\\n") process.exit(3);
    });
    socket.on("error", (err) => {
      console.error(err.message);
      process.exit(3);
    });
  ' "$GC_FAKE_RENDEZVOUS" "$1" "$2" || exit 3
}
case "$1 $2" in
  "prime --hook")
    printf '%s\\n' "\${GC_PROVIDER_SESSION_ID:-<unset>}" >> "${primeLog}"
    if [ -n "\${GC_FAKE_PRIME_FAIL:-}" ]; then exit 1; fi
    if [ -n "\${GC_FAKE_PRIME_EMPTY:-}" ]; then exit 0; fi
    printf '%s' '${ROLE}'
    if [ -n "\${GC_FAKE_PRIME_STAMP:-}" ]; then printf ' (stamp %s)' "\${GC_FAKE_PRIME_STAMP}"; fi
    ;;
  "nudge drain")
    # Read the hook input to EOF first, as the real command does: a plugin
    # that leaves the child's stdin open blocks here (#5562).
    while IFS= read -r line; do :; done
    rendezvous nudge mail
    printf 'drain\\n' >> "${drainLog}"
    if [ "\${GC_INJECT_CLOCK:-}" = "0" ]; then exit 0; fi
    n=0
    if [ -f "${counter}" ]; then n=$(cat "${counter}"); fi
    n=$((n + 1))
    printf '%s' "$n" > "${counter}"
    printf '%s%s (epoch %s)' '${CLOCK_PREFIX}' "$n" "$n"
    ;;
  "mail check")
    if [ -n "\${GC_FAKE_MAIL_FAIL:-}" ]; then exit 1; fi
    rendezvous mail nudge
    if [ -n "\${GC_FAKE_MAIL:-}" ]; then printf '%s' "\${GC_FAKE_MAIL}"; fi
    ;;
  "handoff --auto")
    if [ -z "$(printf '%s' "\${GC_ALIAS:-}\${GC_SESSION_ID:-}\${GC_AGENT:-}" | tr -d '[:space:]')" ]; then
      printf '%s\\n' 'gc handoff: not in session context (GC_ALIAS/GC_SESSION_ID not set)' >&2
      exit 1
    fi
    printf '%s' 'Handoff: sent auto mail (restart skipped).'
    ;;
  *)
    ;;
esac
`;
  const bin = path.join(dir, "gc");
  fs.writeFileSync(bin, script, { mode: 0o755 });
  return { bin, counter, drainLog, primeLog, callLog };
}

function readLines(file) {
  if (!fs.existsSync(file)) {
    return [];
  }
  return fs.readFileSync(file, "utf-8").split("\n").filter(Boolean);
}

function readPrimeLog(fake) {
  return readLines(fake.primeLog);
}

function drainCount(fake) {
  return readLines(fake.drainLog).length;
}

function resetDrains(fake) {
  fs.rmSync(fake.counter, { force: true });
  fs.rmSync(fake.drainLog, { force: true });
}

function userMessageEvent(sessionID, messageID) {
  return {
    event: {
      type: "message.updated",
      properties: {
        sessionID,
        info: { id: messageID, sessionID, role: "user", time: { created: 1 } },
      },
    },
  };
}

function sessionEvent(type, sessionID, info) {
  const properties = { sessionID };
  if (info) {
    properties.info = { id: sessionID, ...info };
  }
  return { event: { type, properties } };
}

function stagePlugin(dir, plugin) {
  const stage = path.join(dir, plugin.name);
  fs.mkdirSync(stage, { recursive: true });
  // Write the bytes rather than copyFileSync: that carries over the source's
  // mode, and Bazel's remote runfiles are read-only, so staging the same
  // plugin a second time could not overwrite the first copy.
  fs.writeFileSync(path.join(stage, "gascity.js"), fs.readFileSync(plugin.source));
  // OpenCode loads workdir plugins as ES modules; the module-type package.json
  // gives the staged copy the same semantics outside a package.
  fs.writeFileSync(path.join(stage, "package.json"), '{"type":"module"}');
  return path.join(stage, "gascity.js");
}

function countOccurrences(haystack, needle) {
  return haystack.split(needle).length - 1;
}

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "gc-plugin-test-"));
const fake = writeFakeGc(tmp);
process.env.GC_BIN = fake.bin;
// The plugins register hooks only in a session gc started, so the suite runs
// as one.
process.env.GC_SESSION_ID = "managed-test-session";
// Both plugins mirror session transcripts through the client, and MiMo Code
// mirrors by default into the user's Gas City data directory, so keep every
// mirror under the suite's temp dir.
const transcriptDir = path.join(tmp, "transcripts");
process.env.GC_OPENCODE_TRANSCRIPT_DIR = transcriptDir;
process.env.GC_MIMOCODE_TRANSCRIPT_DIR = transcriptDir;

after(() => {
  fs.rmSync(tmp, { recursive: true, force: true });
});

for (const plugin of plugins) {
  describe(`${plugin.name} plugin experimental.chat.system.transform`, { timeout: SUITE_TIMEOUT_MS }, () => {
    let hooks;

    before(async () => {
      const staged = stagePlugin(tmp, plugin);
      const { default: gascityPlugin } = await import(pathToFileURL(staged).href);
      hooks = await gascityPlugin({ directory: tmp, client: {} });
    });

    beforeEach(() => {
      resetDrains(fake);
      delete process.env.GC_FAKE_MAIL;
    });

    async function transform(system, sessionID = "ses_test") {
      const output = { system };
      const input = { model: {} };
      if (sessionID !== null) {
        input.sessionID = sessionID;
      }
      await hooks["experimental.chat.system.transform"](input, output);
      return output.system;
    }

    it("keeps system[0] byte-identical across turns while the clock line moves", async () => {
      const first = await transform([HEADER]);
      const second = await transform([HEADER]);

      assert.equal(first[0], second[0], "stable system[0] changed between turns");
      assert.ok(first[0].startsWith(ROLE), "role prompt must open system[0]");
      assert.ok(first[0].endsWith(HEADER), "provider system text must follow the role");
      assert.equal(countOccurrences(first[0], CLOCK_PREFIX), 0, "clock line leaked into system[0]");

      assert.equal(first.length, 2, `expected [stable, volatile], got ${JSON.stringify(first)}`);
      assert.equal(first[1], `${CLOCK_PREFIX}1 (epoch 1)`);
      assert.equal(second[1], `${CLOCK_PREFIX}2 (epoch 2)`);
    });

    it("places every volatile line after all stable system text", async () => {
      process.env.GC_FAKE_MAIL = MAIL;
      const system = await transform([HEADER]);

      assert.equal(system.length, 2);
      const stableEnd = system[0].length;
      const joined = system.join("\n");
      assert.ok(joined.indexOf(CLOCK_PREFIX) > stableEnd, "clock line precedes stable text");
      assert.ok(joined.indexOf(MAIL) > stableEnd, "mail precedes stable text");
      assert.equal(system[1], `${CLOCK_PREFIX}1 (epoch 1)\n\n${MAIL}`);
    });

    it("injects the role prompt exactly once", async () => {
      process.env.GC_FAKE_MAIL = MAIL;
      const system = await transform([HEADER]);
      assert.equal(countOccurrences(system.join("\n"), ROLE), 1);
    });

    it("adds no trailing entry when nothing volatile was returned", async () => {
      // GC_INJECT_CLOCK=0 silences the real clock line; the fake honors it the
      // same way, so with an empty queue and no mail the drain prints nothing.
      process.env.GC_INJECT_CLOCK = "0";
      try {
        const system = await transform([HEADER]);
        assert.deepEqual(system, [`${ROLE}\n\n${HEADER}`]);
      } finally {
        delete process.env.GC_INJECT_CLOCK;
      }
    });

    it("seeds an empty system list with the role first and the clock last", async () => {
      const system = await transform([]);
      assert.deepEqual(system, [ROLE, `${CLOCK_PREFIX}1 (epoch 1)`]);
    });

    it("leaves the user message's system field alone in chat.message", async () => {
      // OpenCode persists output.message.system on the user message and joins
      // it into the tail of system[0] on every generation of that turn, so any
      // per-turn text written here re-enters the stable header and defeats the
      // transform's split. The hook may exist, but it must not write the field.
      process.env.GC_FAKE_MAIL = MAIL;
      const output = { message: { system: undefined }, parts: [] };
      await hooks["chat.message"]?.({ sessionID: "ses_test" }, output);
      assert.equal(output.message.system, undefined);
    });

    // Reproduces LLMRequestPrep.prepare (opencode session/llm/request.ts):
    // system[0] is the join of the agent prompt, the environment text and the
    // persisted user.system; the transform runs; then system[1..] is folded
    // into one entry only while system[0] still equals the pre-hook header.
    async function generate(message, sessionID = "ses_test") {
      const system = [[AGENT_PROMPT, ENVIRONMENT, message.system].filter(Boolean).join("\n")];
      const header = system[0];
      await hooks["experimental.chat.system.transform"]({ sessionID, model: {} }, { system });
      if (system.length > 2 && system[0] === header) {
        const rest = system.slice(1);
        system.length = 0;
        system.push(header, rest.join("\n"));
      }
      return system;
    }

    // One user turn: chat.message fires once when the message is created,
    // then every generation in the turn (the first call and each tool-call
    // continuation) rebuilds the system list from the persisted message.
    async function turn() {
      const message = { system: undefined };
      await hooks["chat.message"]?.({ sessionID: "ses_test" }, { message, parts: [] });
      return [await generate(message), await generate(message)];
    }

    it("keeps system[0] identical across turns when chat.message runs first", async () => {
      process.env.GC_FAKE_MAIL = MAIL;
      const [turnOneFirst, turnOneSecond] = await turn();
      const [turnTwoFirst, turnTwoSecond] = await turn();

      for (const system of [turnOneFirst, turnOneSecond, turnTwoFirst, turnTwoSecond]) {
        assert.equal(system[0], turnOneFirst[0], "system[0] drifted between generations");
        assert.equal(system[0], `${ROLE}\n\n${AGENT_PROMPT}\n${ENVIRONMENT}`);
        assert.equal(countOccurrences(system.join("\n"), ROLE), 1, "role prompt repeated");
        assert.equal(countOccurrences(system[0], CLOCK_PREFIX), 0, "clock line inside system[0]");
      }
      assert.equal(turnOneFirst[1], `${CLOCK_PREFIX}1 (epoch 1)\n\n${MAIL}`);
      assert.equal(turnTwoSecond[1], `${CLOCK_PREFIX}4 (epoch 4)\n\n${MAIL}`);
    });

    // The plugin is instantiated once per directory, so the sessions below all
    // share one closure; every assertion about "no cross-talk" is an assertion
    // about state that used to be a single pair of module-level variables.

    it("drains once per turn per session and repeats the turn's volatile text", async () => {
      process.env.GC_FAKE_MAIL = MAIL;
      await hooks.event(userMessageEvent("ses_a", "msg_a1"));
      await hooks.event(userMessageEvent("ses_b", "msg_b1"));

      const a1 = await transform([HEADER], "ses_a");
      const b1 = await transform([HEADER], "ses_b");
      const a2 = await transform([HEADER], "ses_a");

      assert.equal(drainCount(fake), 2, "each session drains its own turn exactly once");
      assert.equal(a1[1], `${CLOCK_PREFIX}1 (epoch 1)\n\n${MAIL}`, "A drained first");
      assert.equal(b1[1], `${CLOCK_PREFIX}2 (epoch 2)\n\n${MAIL}`, "B drained second, not A's text");
      assert.deepEqual(a2, a1, "a later generation of A's turn repeats A's system messages verbatim");

      // A new user message in A opens a new turn there and leaves B alone.
      await hooks.event(userMessageEvent("ses_a", "msg_a2"));
      const a3 = await transform([HEADER], "ses_a");
      const b2 = await transform([HEADER], "ses_b");
      assert.equal(a3[1], `${CLOCK_PREFIX}3 (epoch 3)\n\n${MAIL}`);
      assert.deepEqual(b2, b1, "B's turn is untouched by A's new turn");
      assert.equal(drainCount(fake), 3);
    });

    it("keeps a child session's user message from reopening the parent's turn", async () => {
      await hooks.event(userMessageEvent("ses_parent", "msg_p1"));
      const p1 = await transform([HEADER], "ses_parent");
      assert.equal(drainCount(fake), 1);

      // The task tool creates a child session and submits a user message to
      // it; before per-session state that message rewrote the shared turn id
      // and the parent's next generation drained again.
      await hooks.event(userMessageEvent("ses_child", "msg_c1"));
      const p2 = await transform([HEADER], "ses_parent");
      assert.equal(drainCount(fake), 1, "child user message must not drain for the parent");
      assert.deepEqual(p2, p1);

      const c1 = await transform([HEADER], "ses_child");
      assert.equal(drainCount(fake), 2, "the child drains its own turn once");
      assert.equal(c1[1], `${CLOCK_PREFIX}2 (epoch 2)`);
      const c2 = await transform([HEADER], "ses_child");
      assert.deepEqual(c2, c1);
      assert.equal(drainCount(fake), 2);
    });

    it("registers no chat.message hook and opens the turn from message.updated alone", async () => {
      // OpenCode persists the user message (publishing message.updated) and
      // only then starts the turn's first generation, so message.updated is
      // sufficient to open the turn. chat.message would arrive earlier still,
      // but any hook registered there risks writing output.message.system,
      // which OpenCode folds back into system[0] every generation.
      assert.equal(hooks["chat.message"], undefined);

      // OpenCode invokes the event hook as `void hook.event(...)` and does not
      // wait for it; the turn must be recorded before the first await.
      const pending = hooks.event(userMessageEvent("ses_order", "msg_o1"));
      const first = await transform([HEADER], "ses_order");
      const second = await transform([HEADER], "ses_order");
      await pending;
      assert.equal(drainCount(fake), 1, "turn was not open when the first generation ran");
      assert.deepEqual(second, first);

      // The same user message updated again (the same id) is the same turn.
      await hooks.event(userMessageEvent("ses_order", "msg_o1"));
      const third = await transform([HEADER], "ses_order");
      assert.equal(drainCount(fake), 1);
      assert.deepEqual(third, first);
    });

    it("keeps every generation of a turn on identical system messages under the fold", async () => {
      // The generate() reproduction above, with the user message persisted
      // the way OpenCode does it: message.updated before the first generation.
      process.env.GC_FAKE_MAIL = MAIL;
      async function realTurn(messageID) {
        const message = { system: undefined };
        void hooks.event(userMessageEvent("ses_fold", messageID));
        return [await generate(message, "ses_fold"), await generate(message, "ses_fold")];
      }
      const [turnOneFirst, turnOneSecond] = await realTurn("msg_t1");
      const [turnTwoFirst, turnTwoSecond] = await realTurn("msg_t2");

      for (const system of [turnOneFirst, turnOneSecond, turnTwoFirst, turnTwoSecond]) {
        assert.equal(system[0], `${ROLE}\n\n${AGENT_PROMPT}\n${ENVIRONMENT}`);
        assert.equal(system.length, 2);
      }
      assert.deepEqual(turnOneSecond, turnOneFirst, "second generation of turn one differs");
      assert.deepEqual(turnTwoSecond, turnTwoFirst, "second generation of turn two differs");
      assert.equal(turnOneFirst[1], `${CLOCK_PREFIX}1 (epoch 1)\n\n${MAIL}`);
      assert.equal(turnTwoFirst[1], `${CLOCK_PREFIX}2 (epoch 2)\n\n${MAIL}`);
      assert.equal(drainCount(fake), 2);
    });

    // OpenCode also emits message.updated for an OLDER user message when a
    // background fiber finishes its diff summary (session/summary.ts
    // summarize → updateMessage(target.info), forked from
    // session/processor.ts after the assistant step), which can land after
    // a newer user message opened the next turn. Such an update must not
    // rewind the current turn.

    it("ignores a delayed update to the previous user message before the new turn drained", async () => {
      process.env.GC_FAKE_MAIL = MAIL;
      await hooks.event(userMessageEvent("ses_late", "msg_l1"));
      const first = await transform([HEADER], "ses_late");
      assert.equal(drainCount(fake), 1);

      await hooks.event(userMessageEvent("ses_late", "msg_l2"));
      // The summary update for msg_l1 arrives after msg_l2 opened turn two.
      await hooks.event(userMessageEvent("ses_late", "msg_l1"));
      const second = await transform([HEADER], "ses_late");
      assert.equal(drainCount(fake), 2, "turn two never drained: the late update rewound to turn one");
      assert.equal(second[1], `${CLOCK_PREFIX}2 (epoch 2)\n\n${MAIL}`);
      assert.notDeepEqual(second, first);
    });

    it("ignores a delayed update to the previous user message after the new turn drained", async () => {
      await hooks.event(userMessageEvent("ses_late2", "msg_m1"));
      await transform([HEADER], "ses_late2");
      await hooks.event(userMessageEvent("ses_late2", "msg_m2"));
      const first = await transform([HEADER], "ses_late2");
      assert.equal(drainCount(fake), 2);

      await hooks.event(userMessageEvent("ses_late2", "msg_m1"));
      const second = await transform([HEADER], "ses_late2");
      assert.equal(drainCount(fake), 2, "late update caused another consumptive drain");
      assert.deepEqual(second, first, "system text changed mid-turn");

      // A genuinely new message still advances the turn.
      await hooks.event(userMessageEvent("ses_late2", "msg_m3"));
      const third = await transform([HEADER], "ses_late2");
      assert.equal(drainCount(fake), 3);
      assert.equal(third[1], `${CLOCK_PREFIX}3 (epoch 3)`);
    });

    // The summary fiber is forked and never joined, and promptAsync does not
    // wait for the session to go idle, so the late update can be for a
    // message more than one turn back.

    it("ignores a delayed update to a user message two turns back before the new turn drained", async () => {
      await hooks.event(userMessageEvent("ses_far", "msg_n1"));
      await transform([HEADER], "ses_far");
      await hooks.event(userMessageEvent("ses_far", "msg_n2"));
      await hooks.event(userMessageEvent("ses_far", "msg_n3"));
      await hooks.event(userMessageEvent("ses_far", "msg_n1"));
      const third = await transform([HEADER], "ses_far");
      assert.equal(drainCount(fake), 2, "turn three never drained: the late update rewound to turn one");
      assert.equal(third[1], `${CLOCK_PREFIX}2 (epoch 2)`);
    });

    it("ignores a delayed update to a user message two turns back after the new turn drained", async () => {
      await hooks.event(userMessageEvent("ses_far2", "msg_o1"));
      await transform([HEADER], "ses_far2");
      await hooks.event(userMessageEvent("ses_far2", "msg_o2"));
      await hooks.event(userMessageEvent("ses_far2", "msg_o3"));
      const first = await transform([HEADER], "ses_far2");
      assert.equal(drainCount(fake), 2);

      await hooks.event(userMessageEvent("ses_far2", "msg_o1"));
      const second = await transform([HEADER], "ses_far2");
      assert.equal(drainCount(fake), 2, "late update caused another consumptive drain");
      assert.deepEqual(second, first, "system text changed mid-turn");
    });

    // Real OpenCode ids: the 12 hex digits after `msg_` are the low 48 bits of
    // the creation time in 1/4096 ms, so they wrapped on 2026-08-14 and a
    // message created after that sorts below one created before it.
    // CLOCK_STEP_ID was created after POST_WRAP_ID once the clock stepped back
    // 412 ms; LATER_ID was created 5 s after POST_WRAP_ID and sorts above it.
    const PRE_WRAP_ID = "msg_f4d541459001u0Kb7U0n31y156";
    const POST_WRAP_ID = "msg_10001428c001o7DH2T7BpAk6CR";
    const CLOCK_STEP_ID = "msg_1000140f0001Qm4TzR8vXc2LpA";
    const LATER_ID = "msg_100015614001Vb9KcT3wQe7NhZ";

    it("opens a turn for every new user message whatever order the ids sort in", async () => {
      const ids = [PRE_WRAP_ID, POST_WRAP_ID, CLOCK_STEP_ID];
      for (const [i, id] of ids.entries()) {
        const n = i + 1;
        await hooks.event(userMessageEvent("ses_wrap", id));
        const first = await transform([HEADER], "ses_wrap");
        assert.equal(drainCount(fake), n, `user message ${id} did not open a turn`);
        assert.equal(first[1], `${CLOCK_PREFIX}${n} (epoch ${n})`);
        const second = await transform([HEADER], "ses_wrap");
        assert.equal(drainCount(fake), n, "a later generation of the turn drained again");
        assert.deepEqual(second, first);
      }
    });

    for (const [order, earlier, later] of [
      ["above", PRE_WRAP_ID, POST_WRAP_ID],
      ["below", POST_WRAP_ID, LATER_ID],
    ]) {
      it(`ignores a delayed update to a user message whose id sorts ${order} the current turn's`, async () => {
        const sessionID = `ses_wrap_${order}`;
        await hooks.event(userMessageEvent(sessionID, earlier));
        await transform([HEADER], sessionID);
        await hooks.event(userMessageEvent(sessionID, later));
        // The earlier message's summary update lands before turn two drained.
        await hooks.event(userMessageEvent(sessionID, earlier));
        const first = await transform([HEADER], sessionID);
        assert.equal(drainCount(fake), 2, "turn two never drained");
        assert.equal(first[1], `${CLOCK_PREFIX}2 (epoch 2)`);

        // And again after it drained.
        await hooks.event(userMessageEvent(sessionID, earlier));
        const second = await transform([HEADER], sessionID);
        assert.equal(drainCount(fake), 2, "late update caused another consumptive drain");
        assert.deepEqual(second, first, "system text changed mid-turn");
      });
    }

    it("forgets the oldest user messages so a session's memory stays bounded", async () => {
      const ids = Array.from({ length: 1000 }, (_, i) => `msg_bound${String(i).padStart(4, "0")}`);
      for (const id of ids) {
        await hooks.event(userMessageEvent("ses_bound", id));
      }
      await transform([HEADER], "ses_bound");
      assert.equal(drainCount(fake), 1);

      // A recent message is still known, so its late update is ignored.
      await hooks.event(userMessageEvent("ses_bound", ids.at(-2)));
      await transform([HEADER], "ses_bound");
      assert.equal(drainCount(fake), 1, "a recent message's late update opened a turn");

      // The first message aged out long ago: its late update opens a turn and
      // costs one extra drain rather than the session keeping every id.
      await hooks.event(userMessageEvent("ses_bound", ids[0]));
      await transform([HEADER], "ses_bound");
      assert.equal(drainCount(fake), 2, "the session still remembers its first message");
    });

    it("shares one pending drain between concurrent generations of a turn", async () => {
      await hooks.event(userMessageEvent("ses_race", "msg_r1"));
      const [g1, g2] = await Promise.all([
        transform([HEADER], "ses_race"),
        transform([HEADER], "ses_race"),
      ]);
      assert.equal(drainCount(fake), 1);
      assert.deepEqual(g1, g2);
      assert.equal(g1[1], `${CLOCK_PREFIX}1 (epoch 1)`);
    });

    it("drains every generation when no turn is known", async () => {
      // No session id on the transform input (OpenCode's Agent.generate sends
      // only the model) and a session that never reported a user message
      // both fall back to draining each time so nudges are never silently
      // withheld.
      const noSession1 = await transform([HEADER], null);
      const noSession2 = await transform([HEADER], null);
      assert.equal(noSession1[1], `${CLOCK_PREFIX}1 (epoch 1)`);
      assert.equal(noSession2[1], `${CLOCK_PREFIX}2 (epoch 2)`);

      const noTurn1 = await transform([HEADER], "ses_no_turn");
      const noTurn2 = await transform([HEADER], "ses_no_turn");
      assert.equal(noTurn1[1], `${CLOCK_PREFIX}3 (epoch 3)`);
      assert.equal(noTurn2[1], `${CLOCK_PREFIX}4 (epoch 4)`);
    });
  });

  describe(`${plugin.name} plugin turn order under transcript mirroring`, { timeout: SUITE_TIMEOUT_MS }, () => {
    beforeEach(() => {
      resetDrains(fake);
    });

    it("opens the turn before the event handler awaits the transcript mirror", async () => {
      // message.updated mirrors the transcript after opening the turn, and
      // the mirror waits on client round trips (MiMo Code mirrors in every
      // default session). This client holds them until both generations of
      // the turn have run, so a turn opened after the mirror is seen late.
      let release;
      const released = new Promise((resolve) => {
        release = resolve;
      });
      let mirrorStarted = false;
      const client = {
        session: {
          get: async ({ path: { id } }) => {
            mirrorStarted = true;
            await released;
            return { data: { id } };
          },
          messages: async () => {
            await released;
            return { data: [] };
          },
        },
      };
      const staged = stagePlugin(tmp, plugin);
      const { default: gascityPlugin } = await import(pathToFileURL(staged).href);
      const hooks = await gascityPlugin({ directory: tmp, client });
      async function generate() {
        const output = { system: [HEADER] };
        await hooks["experimental.chat.system.transform"]({ sessionID: "ses_mirror", model: {} }, output);
        return output.system;
      }

      const pending = hooks.event(userMessageEvent("ses_mirror", "msg_x1"));
      const first = await generate();
      const second = await generate();
      assert.ok(mirrorStarted, "the handler never reached the client, so nothing held it");
      release();
      await pending;

      assert.equal(drainCount(fake), 1, "turn was not open when the first generation ran");
      assert.deepEqual(second, first);
      assert.ok(
        fs.existsSync(path.join(transcriptDir, "ses_mirror.json")),
        "the mirror wrote outside the suite's temp dir",
      );
    });
  });

  describe(`${plugin.name} plugin session lifecycle events`, { timeout: SUITE_TIMEOUT_MS }, () => {
    // A fresh plugin instance per test: the prime cache is per instance and
    // these tests stamp it.
    const known = new Map();
    const client = {
      session: {
        get: async ({ path: { id } }) => {
          if (!known.has(id)) {
            throw new Error(`unknown session ${id}`);
          }
          return { data: { id, ...known.get(id) } };
        },
        messages: async () => ({ data: [] }),
      },
    };
    let hooks;

    before(async () => {
      const staged = stagePlugin(tmp, plugin);
      const { default: gascityPlugin } = await import(pathToFileURL(staged).href);
      hooks = await gascityPlugin({ directory: tmp, client });
    });

    beforeEach(() => {
      resetDrains(fake);
      fs.rmSync(fake.primeLog, { force: true });
      known.clear();
      delete process.env.GC_FAKE_MAIL;
      delete process.env.GC_FAKE_PRIME_STAMP;
    });

    async function stableSystem(sessionID) {
      const output = { system: [HEADER] };
      await hooks["experimental.chat.system.transform"]({ sessionID, model: {} }, output);
      return output.system[0];
    }

    it("refreshes the prime with the root session id and never with a child's", async () => {
      process.env.GC_FAKE_PRIME_STAMP = "root";
      await hooks.event(sessionEvent("session.created", "ses_root", { directory: tmp }));
      assert.deepEqual(readPrimeLog(fake), ["ses_root"]);
      const rootPrime = await stableSystem("ses_root");
      assert.ok(rootPrime.startsWith(`${ROLE} (stamp root)`), rootPrime);

      // A subagent session: session.created carries info.parentID. Running
      // `gc prime --hook` here would hand the child id to
      // persistPrimeHookProviderSessionKey as the resume key and re-bake the
      // shared prime, changing the parent's system[0] mid-turn.
      process.env.GC_FAKE_PRIME_STAMP = "child";
      await hooks.event(
        sessionEvent("session.created", "ses_child", { parentID: "ses_root", directory: tmp }),
      );
      assert.deepEqual(readPrimeLog(fake), ["ses_root"], "child session.created must not run prime --hook");
      assert.equal(await stableSystem("ses_root"), rootPrime, "child creation changed the shared prime");

      // session.compacted carries only the id; the child was seen above.
      await hooks.event(sessionEvent("session.compacted", "ses_child"));
      assert.deepEqual(readPrimeLog(fake), ["ses_root"], "child session.compacted must not run prime --hook");
      assert.equal(await stableSystem("ses_root"), rootPrime);

      // A child never seen through session.created (resumed subagent) is
      // resolved through the client.
      known.set("ses_child_resumed", { parentID: "ses_root", directory: tmp });
      await hooks.event(sessionEvent("session.compacted", "ses_child_resumed"));
      assert.deepEqual(readPrimeLog(fake), ["ses_root"], "resolved child must not run prime --hook");
      assert.equal(await stableSystem("ses_root"), rootPrime);

      // The root's own compaction still refreshes.
      process.env.GC_FAKE_PRIME_STAMP = "compacted";
      await hooks.event(sessionEvent("session.compacted", "ses_root"));
      assert.deepEqual(readPrimeLog(fake), ["ses_root", "ses_root"]);
      assert.ok((await stableSystem("ses_root")).startsWith(`${ROLE} (stamp compacted)`));
    });

    it("treats a session the client cannot resolve as a root session", async () => {
      // session.compacted with no info, unknown to the client: the refresh
      // must not be withheld from what may be the agent's own session.
      await hooks.event(sessionEvent("session.compacted", "ses_unknown"));
      assert.deepEqual(readPrimeLog(fake), ["ses_unknown"]);
    });
  });

  describe(`${plugin.name} plugin optional injection`, { timeout: SUITE_TIMEOUT_MS }, () => {
    let hooks;
    let warnings;
    let savedWarn;

    before(async () => {
      const staged = stagePlugin(tmp, plugin);
      const { default: gascityPlugin } = await import(pathToFileURL(staged).href);
      hooks = await gascityPlugin({ directory: tmp, client: {} });
    });

    beforeEach(() => {
      resetDrains(fake);
      warnings = [];
      savedWarn = console.warn;
      console.warn = (...args) => warnings.push(args.join(" "));
    });

    afterEach(() => {
      console.warn = savedWarn;
      delete process.env.GC_FAKE_MAIL;
      delete process.env.GC_FAKE_MAIL_FAIL;
      delete process.env.GC_FAKE_RENDEZVOUS;
    });

    // With no session id the transform reads the per-turn text every time.
    async function transform() {
      const output = { system: [HEADER] };
      await hooks["experimental.chat.system.transform"]({ model: {} }, output);
      return output.system;
    }

    it("runs nudge drain and mail check at the same time", async (t) => {
      const sockets = new Set();
      const arrivals = new Map();
      // Hold the listening port through teardown. Acknowledgement is sent only
      // after both real children arrive; filesystem notifications can be lost.
      const server = net.createServer((socket) => {
        sockets.add(socket);
        let message = "";
        socket.on("data", (data) => {
          message += data;
          if (!message.endsWith("\n")) return;
          const name = message.trim();
          assert.ok(name === "nudge" || name === "mail", message);
          assert.ok(!arrivals.has(name), `duplicate arrival: ${name}`);
          arrivals.set(name, socket);
          if (arrivals.size === 2) {
            for (const child of arrivals.values()) {
              if (!child.destroyed && !child.writableEnded) child.end("ready\n");
            }
          }
        });
      });
      t.after(async () => {
        for (const socket of sockets) socket.destroy();
        if (server.listening) await new Promise((resolve) => server.close(resolve));
      });
      await new Promise((resolve, reject) => {
        server.once("error", reject);
        server.listen(0, "127.0.0.1", () => {
          server.off("error", reject);
          resolve();
        });
      });
      process.env.GC_FAKE_RENDEZVOUS = String(server.address().port);
      process.env.GC_FAKE_MAIL = MAIL;
      const system = await transform();
      assert.deepEqual([...arrivals.keys()].sort(), ["mail", "nudge"]);
      assert.deepEqual(
        { volatile: system[1], warnings },
        { volatile: `${CLOCK_PREFIX}1 (epoch 1)\n\n${MAIL}`, warnings: [] },
      );
    });

    it("reports a failed read and how long it ran against the timeout", async () => {
      process.env.GC_FAKE_MAIL_FAIL = "1";
      const system = await transform();
      assert.equal(system[1], `${CLOCK_PREFIX}1 (epoch 1)`, "the drain must still land");
      assert.equal(warnings.length, 1, `want one warning, got ${JSON.stringify(warnings)}`);
      assert.match(
        warnings[0],
        new RegExp(`^gascity ${plugin.name} plugin: \\S+ mail check --inject cwd \\S+ failed after \\d+ms \\(timeout 30000ms\\): 1$`),
      );
    });
  });

  describe(`${plugin.name} plugin prime cache`, { timeout: SUITE_TIMEOUT_MS }, () => {
    // Each test makes its own plugin instance: the prime cache is per
    // instance.
    let gascityPlugin;
    let warnings;
    let savedWarn;

    before(async () => {
      const staged = stagePlugin(tmp, plugin);
      ({ default: gascityPlugin } = await import(pathToFileURL(staged).href));
    });

    beforeEach(() => {
      resetDrains(fake);
      fs.rmSync(fake.primeLog, { force: true });
      warnings = [];
      savedWarn = console.warn;
      console.warn = (...args) => warnings.push(args.join(" "));
    });

    afterEach(() => {
      console.warn = savedWarn;
      delete process.env.GC_FAKE_PRIME_FAIL;
      delete process.env.GC_FAKE_PRIME_EMPTY;
      delete process.env.GC_FAKE_PRIME_STAMP;
    });

    async function stableSystem(hooks, sessionID = "ses_prime") {
      const output = { system: [HEADER] };
      await hooks["experimental.chat.system.transform"]({ sessionID, model: {} }, output);
      return output.system[0];
    }

    it("asks for the prime again on the next turn after a failed read, not before", async () => {
      const hooks = await gascityPlugin({ directory: tmp, client: {} });
      await hooks.event(userMessageEvent("ses_prime", "msg_p1"));
      process.env.GC_FAKE_PRIME_FAIL = "1";
      assert.equal(await stableSystem(hooks), HEADER);
      delete process.env.GC_FAKE_PRIME_FAIL;
      // A later generation of the same turn does not ask again, so a gc that
      // keeps failing or hangs costs one call per turn.
      assert.equal(await stableSystem(hooks), HEADER);
      assert.equal(readPrimeLog(fake).length, 1, "the failed turn asked for the prime again");
      await hooks.event(userMessageEvent("ses_prime", "msg_p2"));
      const next = await stableSystem(hooks);
      assert.ok(next.startsWith(ROLE), `the next turn has no role: ${JSON.stringify(next)}`);
      assert.equal(readPrimeLog(fake).length, 2);
    });

    it("asks again every generation while the session's turn is unknown", async () => {
      // No message.updated reached the plugin, so it cannot tell turns apart;
      // like readTurnVolatile it then asks every time rather than never.
      const hooks = await gascityPlugin({ directory: tmp, client: {} });
      process.env.GC_FAKE_PRIME_FAIL = "1";
      assert.equal(await stableSystem(hooks), HEADER);
      delete process.env.GC_FAKE_PRIME_FAIL;
      const next = await stableSystem(hooks);
      assert.ok(next.startsWith(ROLE), `the next generation has no role: ${JSON.stringify(next)}`);
      assert.equal(readPrimeLog(fake).length, 2);
    });

    it("remembers a failed read's turn per session", async () => {
      const hooks = await gascityPlugin({ directory: tmp, client: {} });
      await hooks.event(userMessageEvent("ses_prime", "msg_parent"));
      await hooks.event(userMessageEvent("ses_sub", "msg_sub"));
      process.env.GC_FAKE_PRIME_FAIL = "1";
      await stableSystem(hooks, "ses_prime");
      await stableSystem(hooks, "ses_sub");
      // The subagent's failure must not clear the parent's: the parent's next
      // generation in the same turn does not ask again.
      await stableSystem(hooks, "ses_prime");
      assert.equal(readPrimeLog(fake).length, 2);
    });

    it("keeps an empty prime, which gc prints on purpose for some sessions", async () => {
      // A client's provider chat and a suspended agent get no prompt; asking
      // again every generation would only repeat that answer's store work.
      const hooks = await gascityPlugin({ directory: tmp, client: {} });
      process.env.GC_FAKE_PRIME_EMPTY = "1";
      assert.equal(await stableSystem(hooks), HEADER);
      delete process.env.GC_FAKE_PRIME_EMPTY;
      await hooks.event(userMessageEvent("ses_prime", "msg_e2"));
      assert.equal(await stableSystem(hooks), HEADER);
      assert.deepEqual({ reads: readPrimeLog(fake).length, warnings }, { reads: 1, warnings: [] });
    });

    it("shares one prime read between generations that ask at once", async () => {
      const hooks = await gascityPlugin({ directory: tmp, client: {} });
      const [first, second] = await Promise.all([stableSystem(hooks), stableSystem(hooks)]);
      assert.ok(first.startsWith(ROLE), first);
      assert.equal(second, first);
      assert.equal(readPrimeLog(fake).length, 1);
    });

    it("keeps the last prime when a refresh fails", async () => {
      const hooks = await gascityPlugin({ directory: tmp, client: {} });
      process.env.GC_FAKE_PRIME_STAMP = "created";
      await hooks.event(sessionEvent("session.created", "ses_prime", { directory: tmp }));
      process.env.GC_FAKE_PRIME_FAIL = "1";
      await hooks.event(sessionEvent("session.compacted", "ses_prime"));
      delete process.env.GC_FAKE_PRIME_FAIL;
      const system0 = await stableSystem(hooks);
      assert.ok(system0.startsWith(`${ROLE} (stamp created)`), `the failed refresh dropped the role: ${JSON.stringify(system0)}`);
      assert.deepEqual(readPrimeLog(fake), ["ses_prime", "ses_prime"], "the cached prime must not be read again");
    });

    it("reports a failed prime read", async () => {
      const hooks = await gascityPlugin({ directory: tmp, client: {} });
      process.env.GC_FAKE_PRIME_FAIL = "1";
      await stableSystem(hooks);
      assert.equal(warnings.length, 1, `want one warning, got ${JSON.stringify(warnings)}`);
      assert.match(
        warnings[0],
        new RegExp(`^gascity ${plugin.name} plugin: \\S+ prime --hook cwd \\S+ failed after \\d+ms \\(timeout 30000ms\\): 1$`),
      );
    });
  });

  describe(`${plugin.name} plugin outside a gc-managed session`, { timeout: SUITE_TIMEOUT_MS }, () => {
    // gc puts GC_SESSION_ID and GC_SESSION_NAME in every session it starts,
    // with GC_ALIAS, GC_AGENT and GC_TEMPLATE where the session has them. A
    // session started by hand in the same work dir has none of them, and the
    // provider loads this plugin for it all the same.
    const identityKeys = ["GC_SESSION_ID", "GC_SESSION_NAME", "GC_ALIAS", "GC_AGENT", "GC_TEMPLATE"];
    let gascityPlugin;
    let savedIdentity;

    function setIdentity(values) {
      for (const key of identityKeys) {
        if (values[key] === undefined) {
          delete process.env[key];
        } else {
          process.env[key] = values[key];
        }
      }
    }

    before(async () => {
      const staged = stagePlugin(tmp, plugin);
      ({ default: gascityPlugin } = await import(pathToFileURL(staged).href));
    });

    beforeEach(() => {
      savedIdentity = Object.fromEntries(identityKeys.map((key) => [key, process.env[key]]));
      fs.rmSync(fake.callLog, { force: true });
    });

    afterEach(() => {
      setIdentity(savedIdentity);
    });

    it("registers no hooks, runs no gc and logs nothing in a session started by hand", async () => {
      const registered = [];
      const warnings = [];
      const savedWarn = console.warn;
      console.warn = (...args) => warnings.push(args.join(" "));
      try {
        // Unset, empty and whitespace-only all mean no identity, as in gc.
        for (const value of [undefined, "", " \t\n"]) {
          setIdentity(Object.fromEntries(identityKeys.map((key) => [key, value])));
          const hooks = await gascityPlugin({ directory: tmp, client: {} });
          registered.push(...Object.keys(hooks));
          // Drive whatever was registered the way the provider drives a
          // session: creation, a user turn and its generation, a compaction.
          await hooks.event?.(sessionEvent("session.created", "ses_human", { directory: tmp }));
          await hooks.event?.(userMessageEvent("ses_human", "msg_h1"));
          await hooks["experimental.chat.system.transform"]?.(
            { sessionID: "ses_human", model: {} },
            { system: [HEADER] },
          );
          await hooks["experimental.session.compacting"]?.({ sessionID: "ses_human" }, { context: [] });
        }
      } finally {
        console.warn = savedWarn;
      }
      assert.deepEqual(
        { registered, gcCalls: readLines(fake.callLog), warnings },
        { registered: [], gcCalls: [], warnings: [] },
      );
    });

    for (const key of identityKeys) {
      it(`registers its hooks when only ${key} is set`, async () => {
        setIdentity({ [key]: "managed-test-session" });
        const hooks = await gascityPlugin({ directory: tmp, client: {} });
        assert.deepEqual(Object.keys(hooks).sort(), [
          "event",
          "experimental.chat.system.transform",
          "experimental.session.compacting",
        ]);
      });
    }
  });
}
