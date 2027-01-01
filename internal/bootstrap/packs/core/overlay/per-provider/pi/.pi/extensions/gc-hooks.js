// Gas City hooks for Pi Coding Agent.
// Installed by gc into {workDir}/.pi/extensions/gc-hooks.js
// Managed by `gc hooks install`; put custom Pi hooks in separate extension
// files so upgrades can replace this file safely.
//
// Pi 0.70+ extension API uses a factory function and pi.on(...)
// subscriptions. Keep this file as .js for existing Gas City provider args
// and auto-discovery paths.
//
// Events:
//   session_start    → gc prime --hook (load context side effects)
//   session_compact  → gc prime --hook + gc handoff --auto "context cycle"
//   before_agent_start → gc hook --inject + queued nudges + unread mail, as
//                        system prompt sections (see setContextSections)

const { execFileSync } = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");

const GC_PI_HOOK_VERSION = 11;
// Managed sessions supply the authoritative binary and PATH. Do not prepend
// ambient host locations here: gc's descendants must inherit the same runtime.
const GC_BIN = process.env.GC_BIN || "gc";
let mirrorTempCounter = 0;
// `gc prime --hook` writes the session's startup context to stdout. pi has no
// session_start hook surface that can inject into the model's context, so the
// SessionStart output is parked here and drained into a system prompt section by
// the next before_agent_start. Dropping it would consume auto-handoff mail (gc
// archives it once the write succeeds) without ever delivering it.
let pendingPrimeContext = "";

function run(args, cwd, extraEnv = {}) {
  try {
    return execFileSync(GC_BIN, args, {
      cwd: cwd || process.cwd(),
      encoding: "utf-8",
      timeout: 30000,
      stdio: ["ignore", "pipe", "inherit"],
      env: {
        ...process.env,
        ...extraEnv,
      },
    }).trim();
  } catch (err) {
    logRunFailure(args, cwd, err);
    return "";
  }
}

function logRunFailure(args, cwd, err) {
  try {
    const detail =
      (err && (err.code || err.signal || err.message)) || "unknown error";
    console.error(
      "gc-hooks run:",
      `gc ${args.join(" ")}`,
      "cwd",
      cwd || process.cwd(),
      "failed:",
      detail,
    );
  } catch {
    // Keep Pi hooks non-fatal even if stderr is unavailable.
  }
}

function safeSessionID(sessionID) {
  // Keep this filename contract in sync with safePiSessionID in
  // internal/sessionlog/pi_reader.go.
  return String(sessionID || "").replace(/[^A-Za-z0-9_.-]/g, "_");
}

function mirrorTempPath(dst) {
  mirrorTempCounter += 1;
  return `${dst}.tmp.${process.pid}.${Date.now()}.${mirrorTempCounter}`;
}

function sessionManagerHeader(manager, cwd) {
  try {
    const header = manager.getHeader && manager.getHeader();
    if (header && typeof header === "object") {
      return { ...header, cwd: header.cwd || cwd };
    }
  } catch {
    // Continue to the fallback header below.
  }
  return {
    type: "session",
    version: 3,
    id: manager.getSessionId && manager.getSessionId(),
    timestamp: new Date().toISOString(),
    cwd,
  };
}

function providerSessionEnv(ctx) {
  const sessionID = ctx?.sessionManager?.getSessionId?.() || "";
  const env = { GC_PROVIDER_SESSION_ID_REQUIRED: "pi" };
  if (!sessionID) {
    return env;
  }
  env.GC_PROVIDER_SESSION_ID = String(sessionID);
  return env;
}

// gc identifies a managed hook invocation by GC_MANAGED_SESSION_HOOK and
// routes on GC_HOOK_EVENT_NAME, exactly as the claude settings.json hook does.
// Without both, `gc prime --hook` cannot tell that gc already delivered the
// startup prompt inline and re-emits the entire prompt on top of it.
function hookEnv(ctx, eventName) {
  return {
    ...providerSessionEnv(ctx),
    GC_MANAGED_SESSION_HOOK: "1",
    GC_HOOK_EVENT_NAME: eventName,
  };
}

function mirrorTranscript(ctx) {
  const exportDir = process.env.GC_PI_TRANSCRIPT_DIR || "";
  const manager = ctx && ctx.sessionManager;
  if (!exportDir || !manager) {
    return;
  }
  let tmp = "";
  try {
    const cwd = (manager.getCwd && manager.getCwd()) || ctx.cwd || process.cwd();
    const sessionID = safeSessionID(manager.getSessionId && manager.getSessionId());
    if (!sessionID) {
      return;
    }
    fs.mkdirSync(exportDir, { recursive: true });
    const dst = path.join(exportDir, `${sessionID}.jsonl`);
    tmp = mirrorTempPath(dst);
    const sessionFile = manager.getSessionFile && manager.getSessionFile();
    if (sessionFile && fs.existsSync(sessionFile)) {
      fs.copyFileSync(sessionFile, tmp);
      fs.renameSync(tmp, dst);
      return;
    }
    const header = sessionManagerHeader(manager, cwd);
    const entries = manager.getEntries ? manager.getEntries() : [];
    const lines = [header, ...entries].map((entry) => JSON.stringify(entry));
    fs.writeFileSync(tmp, `${lines.join("\n")}\n`, "utf8");
    fs.renameSync(tmp, dst);
  } catch (err) {
    if (tmp) {
      try {
        fs.rmSync(tmp, { force: true });
      } catch {
        // Keep the original mirror error as the useful diagnostic.
      }
    }
    try {
      console.error(
        "gc-hooks mirrorTranscript:",
        err && err.message ? err.message : String(err),
      );
    } catch {
      // Keep Pi hooks non-fatal even if stderr is unavailable.
    }
  }
}

function appendSystemPrompt(systemPrompt, additions) {
  const extras = additions.filter(Boolean);
  if (extras.length === 0) {
    return systemPrompt;
  }
  return [systemPrompt, ...extras].filter(Boolean).join("\n\n");
}

// The per-prompt context changes between prompts. Returning `systemPrompt`
// replaces the whole leading system prompt, so every provider misses its prompt
// cache for the full conversation whenever that text changes. Pi diffs named
// sections against what the model already has and appends one patch message
// per changed section, which keeps the cached prefix on models that set Pi's
// supportsMidConvoSystemMessages flag. Models without it get the sections folded
// into the leading prompt, so they still lose the cached prefix when a section
// changes. An empty value removes its section.
const CONTEXT_SECTIONS = ["gc-prime", "gc-work", "gc-nudges", "gc-mail"];
// The session's startup context stays a section for the whole session:
// dropping it after the first prompt would cost a removal patch and withdraw
// context the model still needs.
let sessionPrimeContext = "";

function setContextSections(sections, values) {
  CONTEXT_SECTIONS.forEach((name, index) => {
    if (values[index]) {
      sections[name] = values[index];
    } else {
      delete sections[name];
    }
  });
}

module.exports = function gascityPiExtension(pi) {
  pi.on("session_start", (_event, ctx) => {
    pendingPrimeContext = run(["prime", "--hook"], ctx.cwd, hookEnv(ctx, "SessionStart"));
    sessionPrimeContext = "";
    mirrorTranscript(ctx);
  });

  pi.on("session_compact", (_event, ctx) => {
    run(["prime", "--hook"], ctx.cwd, hookEnv(ctx, "PreCompact"));
    run(["handoff", "--auto", "context cycle"], ctx.cwd);
    mirrorTranscript(ctx);
  });

  pi.on("before_agent_start", (event, ctx) => {
    const prime = pendingPrimeContext;
    pendingPrimeContext = "";
    const work = run(["hook", "--inject"], ctx.cwd);
    const nudges = run(["nudge", "drain", "--inject"], ctx.cwd);
    const mail = run(["mail", "check", "--inject"], ctx.cwd);
    const sections = event.systemPromptOptions && event.systemPromptOptions.sections;
    if (sections && typeof sections === "object") {
      sessionPrimeContext = prime || sessionPrimeContext;
      setContextSections(sections, [sessionPrimeContext, work, nudges, mail]);
      return;
    }
    // Pi without structured sections: replace the prompt as before.
    const systemPrompt = appendSystemPrompt(event.systemPrompt, [prime, work, nudges, mail]);
    if (systemPrompt !== event.systemPrompt) {
      return { systemPrompt };
    }
  });

  pi.on("message_end", (_event, ctx) => {
    mirrorTranscript(ctx);
  });

  pi.on("agent_end", (_event, ctx) => {
    mirrorTranscript(ctx);
  });

  pi.on("session_shutdown", (_event, ctx) => {
    mirrorTranscript(ctx);
  });
};
