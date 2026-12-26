import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import * as prettier from "prettier";
import { afterAll, describe, expect, it } from "vitest";

const script = new URL("../scripts/gen-read-catalog.mjs", import.meta.url).pathname;
const specPath = new URL("../../../internal/api/openapi.json", import.meta.url).pathname;
const reviewPath = new URL("../read-catalog.review.json", import.meta.url).pathname;
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "gc-mcp-catalog-"));
afterAll(() => fs.rmSync(tmp, { recursive: true, force: true }));

interface Spec {
  paths: Record<string, Record<string, unknown>>;
}
interface Review {
  allow: string[];
  exclude: Record<string, string>;
}

const readJson = <T>(p: string): T => JSON.parse(fs.readFileSync(p, "utf8")) as T;
const write = (name: string, value: unknown): string => {
  const p = path.join(tmp, name);
  fs.writeFileSync(p, JSON.stringify(value));
  return p;
};
// Contents only: under Bazel the committed file is read-only in runfiles.
const copyReview = (name: string): string => {
  const p = path.join(tmp, name);
  fs.writeFileSync(p, fs.readFileSync(reviewPath));
  return p;
};
const run = (...args: string[]) =>
  spawnSync(process.execPath, [script, ...args], { encoding: "utf8" });

describe("gen-read-catalog.mjs --check", () => {
  it("passes against the committed spec and review", () => {
    const r = run("--check", "--spec", specPath, "--review", reviewPath);
    expect(r.stderr).toBe("");
    expect(r.status).toBe(0);
    expect(r.stdout).toMatch(/all reviewed/);
  });

  it("fails on a city GET operation nobody reviewed, saying exactly what to run", () => {
    const spec = readJson<Spec>(specPath);
    spec.paths["/v0/city/{cityName}/brand-new"] = {
      get: {
        operationId: "get-brand-new",
        description: "Lists brand new things. Paged.",
        parameters: [],
      },
    };
    const r = run("--check", "--spec", write("spec-new.json", spec), "--review", reviewPath);
    expect(r.status).toBe(1);
    // Written for an API author who has never seen gc-mcp: the operation, its
    // route, what gc-mcp is, the file and the two one-line choices.
    expect(r.stderr).toContain(
      "1 city GET operation in internal/api/openapi.json has not been reviewed for gc-mcp:\n" +
        "    get-brand-new\n" +
        "      GET /v0/city/{cityName}/brand-new (Lists brand new things.)\n",
    );
    expect(r.stderr).toContain("gc-mcp (contrib/gc-mcp) is an MCP server");
    expect(r.stderr).toContain("Nothing new is exposed until you choose");
    expect(r.stderr).toContain(
      "    node contrib/gc-mcp/scripts/gen-read-catalog.mjs --allow get-brand-new\n" +
        '    node contrib/gc-mcp/scripts/gen-read-catalog.mjs --exclude get-brand-new "<reason>"\n',
    );
    expect(r.stderr).toContain("Either edits contrib/gc-mcp/read-catalog.review.json");
    expect(r.stderr).toMatch(
      /Then re-run: bazel test \/\/contrib\/gc-mcp:read_catalog_review_test\n$/,
    );
  });

  it("records a decision in one line, after which the check passes", async () => {
    const spec = readJson<Spec>(specPath);
    spec.paths["/v0/city/{cityName}/brand-new"] = {
      get: { operationId: "get-brand-new", parameters: [] },
    };
    const specFile = write("spec-decide.json", spec);
    for (const choice of [
      ["--allow", "get-brand-new"],
      ["--exclude", "get-brand-new", "returns secrets"],
    ]) {
      const review = copyReview("review-decide.json");
      const r = run("--spec", specFile, "--review", review, ...choice);
      expect(r.stderr).toBe("");
      expect(r.status).toBe(0);
      const after = readJson<Review>(review);
      if (choice[0] === "--allow") {
        expect(after.allow).toContain("get-brand-new");
        expect(after.allow).toEqual([...after.allow].sort());
      } else {
        expect(after.exclude["get-brand-new"]).toBe("returns secrets");
        expect(after.allow).not.toContain("get-brand-new");
      }
      expect(run("--check", "--spec", specFile, "--review", review).status).toBe(0);
      // The edited file stays in the committed style, so format_test keeps passing.
      const text = fs.readFileSync(review, "utf8");
      const options = await prettier.resolveConfig(reviewPath);
      expect(await prettier.check(text, { ...options, filepath: reviewPath })).toBe(true);
      // Only the one decision changed.
      const before = readJson<Review>(reviewPath);
      expect(after.allow.filter((id) => id !== "get-brand-new")).toEqual(before.allow);
      const { ["get-brand-new"]: _added, ...rest } = after.exclude;
      expect(rest).toEqual(before.exclude);
    }
  });

  it("refuses a decision about an operation the spec does not have", () => {
    const review = copyReview("review-unknown.json");
    const r = run("--spec", specPath, "--review", review, "--allow", "get-no-such-thing");
    expect(r.status).toBe(1);
    expect(r.stderr).toContain("get-no-such-thing is not a city GET operation");
    expect(fs.readFileSync(review, "utf8")).toBe(fs.readFileSync(reviewPath, "utf8"));
  });

  it("refuses an exclusion without a reason", () => {
    const review = copyReview("review-noreason.json");
    const id = readJson<Review>(reviewPath).allow[0];
    const r = run("--spec", specPath, "--review", review, "--exclude", id);
    expect(r.status).toBe(1);
    expect(r.stderr).toMatch(/usage: .*--exclude/);
    expect(fs.readFileSync(review, "utf8")).toBe(fs.readFileSync(reviewPath, "utf8"));
  });

  it("does not expose an unreviewed operation when generating", () => {
    const spec = readJson<Spec>(specPath);
    spec.paths["/v0/city/{cityName}/brand-new"] = {
      get: { operationId: "get-brand-new", parameters: [] },
    };
    const out = path.join(tmp, "read-catalog.ts");
    const r = run("--spec", write("spec-gen.json", spec), "--review", reviewPath, "--out", out);
    expect(r.status).toBe(0);
    const generated = fs.readFileSync(out, "utf8");
    expect(generated).not.toContain("get-brand-new");
    expect(generated).toContain("get-v0-city-by-city-name-status");
  });

  it("fails when the review names an operation the spec no longer has, and --remove fixes it", () => {
    const review = readJson<Review>(reviewPath);
    review.allow = [...review.allow, "zz-removed-operation"].sort();
    const file = write("review-stale.json", review);
    const r = run("--check", "--spec", specPath, "--review", file);
    expect(r.status).toBe(1);
    expect(r.stderr).toContain(
      "node contrib/gc-mcp/scripts/gen-read-catalog.mjs --remove zz-removed-operation",
    );
    expect(
      run("--spec", specPath, "--review", file, "--remove", "zz-removed-operation").status,
    ).toBe(0);
    expect(run("--check", "--spec", specPath, "--review", file).status).toBe(0);
  });

  it("fails when an operation is both allowed and excluded", () => {
    const review = readJson<Review>(reviewPath);
    review.exclude[review.allow[0]] = "duplicate";
    const r = run("--check", "--spec", specPath, "--review", write("review-both.json", review));
    expect(r.status).toBe(1);
    expect(r.stderr).toMatch(/both allowed and excluded/);
  });
});
