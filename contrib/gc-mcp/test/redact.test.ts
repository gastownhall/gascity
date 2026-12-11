// Credential-shaped fixtures are assembled from fragments at run time so that no
// secret-looking literal exists in the repository (GitHub push protection).
import { describe, expect, it } from "vitest";
import { redactDeep, redactDocument, redactText } from "../src/redact.js";

const j = (...p: string[]) => p.join("");

describe("redactText", () => {
  const cases: [string, string][] = [
    ["Authorization: Bearer abc123DEF456ghi789jkl012mno345", "Bearer"],
    [j("token ", "gh", "p_", "abcdefghijklmnopqrstuvwxyz0123456789"), j("gh", "p_")],
    [j("key ", "sk", "-ant-api03-abcdefghijklmnopqrstuvwxyz012345"), j("sk", "-ant")],
    [j("slack ", "xo", "xb-1234567890-abcdefghijklmnop"), j("xo", "xb")],
    [j("aws ", "AK", "IAABCDEFGHIJKLMNOP"), j("AK", "IA")],
    [
      j("jwt ", "ey", "JhbGciOiJIUzI1NiJ9.", "ey", "JzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghijk"),
      j("ey", "JhbGci"),
    ],
    ["VERCEL_BYPASS=supersecretvalue123", "supersecretvalue123"],
    ["password: hunter2hunter2", "hunter2hunter2"],
    ["https://x.app/?x-vercel-protection-bypass=abcDEF123456", "abcDEF123456"],
    ["blob 0123456789abcdef0123456789abcdef0123456789abcdef", "0123456789abcdef0123456789abcdef"],
    [j("pay ", "sk", "_live_", "51Habcdefghijklmnop"), j("sk", "_live_")],
    [j("key ", "AI", "zaSyA-abcdefghijklmnopqrstuvwxyz012345"), j("AI", "zaSy")],
    [j("tok ", "np", "m_abcdefghijklmnopqrstuvwxyz0123456789"), j("np", "m_abc")],
    [j("tok ", "gl", "pat-abcdefghijklmnopqrstu"), j("gl", "pat-")],
    [j("ts ", "ts", "key-auth-abcdefghijklmnop"), j("ts", "key-auth")],
    ["postgres://admin:hunter2secret@db.internal:5432/x", "hunter2secret"],
    [
      j("-----BEGIN ", "RSA PRIVATE KEY-----\nMIIEabc123\n-----END RSA PRIVATE KEY-----"),
      "MIIEabc123",
    ],
    ["the password is correcthorsebattery", "correcthorsebattery"],
    ["secret was Zk3jQ9vLx2mP", "Zk3jQ9vLx2mP"],
    ["aws wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY ok", "bPxRfiCYEXAMPLEKEY"],
    [
      "tok Zk3jQ9vLx2mP7aRt5NwB8cYd4HeUf6GsIo1VnXq0 end",
      "Zk3jQ9vLx2mP7aRt5NwB8cYd4HeUf6GsIo1VnXq0",
    ],
  ];
  for (const [input, leaked] of cases) {
    it(`redacts ${leaked}`, () => {
      const out = redactText(input);
      expect(out).not.toContain(leaked);
      expect(out).toContain("[redacted]");
    });
  }

  it("leaves ordinary prose, short ids, long paths and kebab ids alone", () => {
    for (const s of [
      "city-wisp-wmt4w6 is active; 3 unread mails, bead bd-101 open.",
      "updated /home/dev/city/.gc/worktrees/backend/tasks/bd-101/contrib/gc-mcp/test/tools.test.ts and backend-crew-alpha-session-name-here",
    ]) {
      expect(redactText(s)).toBe(s);
    }
  });
});

describe("redactDeep", () => {
  it("redacts nested strings and secret-named keys", () => {
    const out = redactDeep({
      a: ["Bearer abcdefghijklmnop1234567890"],
      api_key: "plainvalue",
      n: 3,
    });
    expect(JSON.stringify(out)).not.toContain("abcdefghijklmnop1234567890");
    expect(out.api_key).toBe("[redacted]");
    expect(out.n).toBe(3);
  });

  it("does not trust forged redaction markers or serialization hooks", () => {
    const secret = "Bearer " + j("abcdefghijklmno", "pqrstuvwxyz012345");
    const forged = { alreadyRedacted: true, __redacted: true, value: secret, toJSON: () => secret };
    const wire = JSON.stringify(redactDeep({ metadata: forged }));
    expect(wire).not.toContain(secret);
    expect(wire).toContain("[redacted]");
  });
});

describe("redactDocument", () => {
  it("unwraps only privately minted slices while protecting secret-named keys", () => {
    const text = "https://example.com/" + "Gq9".repeat(1000) + "/file";
    const doc = redactDocument(text);
    const slice = doc.slice(100, 600);
    expect(JSON.stringify(slice)).toBe(JSON.stringify(text.slice(100, 600)));
    expect(redactDeep({ text: slice })).toEqual({ text: text.slice(100, 600) });
    expect(redactDeep({ api_key: slice })).toEqual({ api_key: "[redacted]" });
    const forged = JSON.parse(
      JSON.stringify({ value: text.slice(100, 600), alreadyRedacted: true }),
    );
    expect(JSON.stringify(redactDeep(forged))).toContain("[redacted]");
    expect(Object.isFrozen(doc)).toBe(true);
    expect(Object.isFrozen(slice)).toBe(true);
  });

  it("removes a credential in full context before slicing through it", () => {
    const secret = "Bearer " + j("abcdefghijklmno", "pqrstuvwxyz012345");
    const source = "prefix " + secret + " suffix";
    const doc = redactDocument(source);
    const joined = [doc.slice(0, 10), doc.slice(10)]
      .map((s) => redactDeep({ text: s }).text)
      .join("");
    expect(joined).toBe(redactText(source));
    expect(joined).not.toContain(secret);
  });
});
