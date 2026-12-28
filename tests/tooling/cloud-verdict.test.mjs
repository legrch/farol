// What leaves a cloud container, and what the join of the shards accepts.
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import {
  formatVerdict,
  joinVerdicts,
  judge,
  main,
  payloads,
  redact,
  verdictLimit,
} from "../../tooling/cloud-verdict.mjs";

const SHA = "a".repeat(40);
const PLAN = "0123456789abcdef";

const line = (shard, options = {}) => {
  const {
    shards = 4,
    status = "PASS",
    sha = SHA,
    run = "r1",
    plan = PLAN,
    items = "6+60+280",
  } = options;
  return (
    `SHARD ${shard}/${shards} ${status} 7 sha=${sha.slice(0, 12)} run=${run}` +
    (plan ? ` plan=${plan}` : "") +
    (items ? ` items=${items}` : "")
  );
};
const all = [1, 2, 3, 4].map((shard) => line(shard));
const joined = (texts) => joinVerdicts({ sha: SHA, shards: 4, texts });

describe("join", () => {
  it("passes four shards of one commit, run and plan, and prints their seconds", () => {
    const result = joined([
      all[0] + "\ntimes: lint=4 modules/a=20",
      "The verdict:\n  " + all[1] + "\ntimes: typecheck=31",
      all[2],
      all[3],
    ]);
    expect(result.refusals).toEqual([]);
    expect(result.ok).toBe(true);
    expect(result.text).toContain(`PASS 4/4 sha=${SHA.slice(0, 12)} run=r1`);
    expect(result.text).toContain("shard 1/4 PASS 7 min items=6+60+280");
    expect(result.text).toContain("items: gates=24 packages=240 files=1120");
    expect(result.text).toContain("  31 typecheck\n  20 modules/a\n  4 lint");
  });

  it.each([
    ["a missing shard", all.slice(0, 3), "shard 4/4 is missing"],
    ["a doubled shard", [...all, all[0]], "shard 1/4 reported twice"],
    [
      "a shard of another split",
      [...all.slice(0, 3), line(4, { shards: 5 })],
      "shard 4/5 is from another split",
    ],
    [
      "another commit",
      [...all.slice(0, 3), line(4, { sha: "b".repeat(40) })],
      "shard 4/4 ran another commit",
    ],
    [
      "a failed shard",
      [...all.slice(0, 3), line(4, { status: "FAIL" })],
      "shard 4/4 failed",
    ],
    [
      "a pass without a plan",
      [...all.slice(0, 3), line(4, { plan: null })],
      "shard 4/4 has no plan digest",
    ],
    [
      "a pass without item counts",
      [...all.slice(0, 3), line(4, { items: null })],
      "shard 4/4 has no item counts",
    ],
    [
      "a pass with a kind of work counted as none",
      [...all.slice(0, 3), line(4, { items: "6+0+280" })],
      "shard 4/4 has no item counts",
    ],
    [
      "another run",
      [...all.slice(0, 3), line(4, { run: "r2" })],
      "the shards are from different runs",
    ],
    [
      "another plan",
      [...all.slice(0, 3), line(4, { plan: "f".repeat(16) })],
      "the shards followed different plans",
    ],
  ])("refuses %s", (_name, texts, refusal) => {
    const result = joined(texts);
    expect(result.refusals).toEqual([refusal]);
    expect(result.ok).toBe(false);
    expect(result.text.startsWith("FAIL")).toBe(true);
  });

  const head = `sha=${SHA.slice(0, 12)} run=r1`;
  it.each([
    "SHARD ?/? FAIL 0 sha=none run=none step=busy",
    "SHARD 2/4 FAIL 0 " + head + " step=fetch",
    "SHARD ?/? FAIL 0 sha=none run=none step=no-verdict",
    "SHARD 3/4 FAIL 0 " + head + " step=verify-timeout",
    "SHARD 4/4 FAIL 0 " + head + " step=judge-timeout",
    line(1).slice(0, 30),
    line(1) + " and more",
    "SHARD 1/4 passed",
  ])("fails on %s beside four passing shards", (broken) => {
    const result = joined([...all, "  " + broken]);
    expect(result.ok).toBe(false);
    expect(result.refusals).toEqual([`not a verdict: "${broken}"`]);
  });

  it("takes a launcher refusal or no verdict at all as a missing shard", () => {
    const refused = "SHARD ?/? FAIL 0 sha=none run=none step=busy";
    expect(joined([refused]).refusals).toHaveLength(5);
    expect(joined([]).ok).toBe(false);
  });

  it("reads files from the command line and fails with a status", () => {
    const directory = fs.mkdtempSync(path.join(os.tmpdir(), "farol-join-"));
    try {
      const file = path.join(directory, "verdicts.txt");
      fs.writeFileSync(file, all.join("\n"));
      const written = [];
      const args = ["join", "--sha", SHA, "--shards", "4", file];
      expect(main(args, (text) => written.push(text))).toBe(0);
      fs.writeFileSync(file, all.slice(1).join("\n"));
      expect(main(args, (text) => written.push(text))).toBe(1);
      expect(written[1]).toContain("shard 1/4 is missing");
    } finally {
      fs.rmSync(directory, { recursive: true });
    }
  });
});

describe("payloads", () => {
  it("prints one fire text per shard", () => {
    expect(
      payloads({ sha: SHA, ref: "ci/topic", shards: 2, run: "r1" }),
    ).toEqual([
      `TARGET_SHA=${SHA} TARGET_REF=ci/topic SHARD=1/2 RUN=r1`,
      `TARGET_SHA=${SHA} TARGET_REF=ci/topic SHARD=2/2 RUN=r1`,
    ]);
    const generated = payloads({ sha: SHA, ref: "main" });
    expect(generated).toHaveLength(4);
    expect(generated[0]).toMatch(/ RUN=r[0-9a-f]{10}$/u);
  });

  it.each([
    [{ sha: "abc", ref: "main" }, "CLOUD_SHA_INVALID"],
    [{ sha: SHA, ref: "a b" }, "CLOUD_REF_INVALID"],
    [{ sha: SHA, ref: "a..b" }, "CLOUD_REF_INVALID"],
    [{ sha: SHA, ref: "main", shards: 9 }, "CLOUD_SHARD_COUNT_INVALID"],
    [{ sha: SHA, ref: "main", run: "a b" }, "CLOUD_RUN_INVALID"],
  ])("refuses %o", (input, code) => {
    expect(() => payloads(input)).toThrow(code);
  });
});

describe("what leaves the container", () => {
  // Assembled at run time so the secret scan sees no token in this file.
  const secrets = [
    "ghp_" + "A1b2C3d4E5f6G7h8".repeat(2),
    "sk-" + "proj-" + "Z9".repeat(16),
    "eyJ" + "hbGciOiJIUzI1" + ".eyJzdWIiOiIx" + ".c2lnbmF0dXJl",
    "9f".repeat(32),
  ];
  const assigned = "abcdef" + "123456";
  const bearer = "abcdefgh" + "12345678";

  it("cuts home paths, addresses and token-like values", () => {
    const text = [
      "/home/someone/farol/x.test.ts",
      "/Users/Somebody/x",
      "/root/.ccr/ca",
      "person@example.org",
      "https://user:pass@proxy.local:1/x",
      "token=" + assigned,
      "Bearer " + bearer,
      ...secrets,
    ].join(" | ");
    const clean = redact(text);
    for (const value of [
      "someone",
      "Somebody",
      "/root",
      "person@",
      "user:pass",
      assigned,
      bearer,
      ...secrets,
    ])
      expect(clean).not.toContain(value);
    expect(clean).toContain("~/farol/x.test.ts");
    expect(redact("refuses a token that expired")).toBe(
      "refuses a token that expired",
    );
    expect(redact("apps/engine/modules/computer/infra/repos/mutation")).toBe(
      "apps/engine/modules/computer/infra/repos/mutation",
    );
  });

  it.each([
    "tests/unit/task-delegation-recovery.test.mjs",
    "tests/unit/disk-retention-report.test.mjs",
    "apps/desktop/renderer/computer/folder/root.test.ts",
    "apps/desktop/home/panel-state.test.tsx",
  ])("leaves the name %s as it is", (name) => {
    expect(redact(name)).toBe(name);
  });

  it("keeps a verdict in one message of at most 1000 characters", () => {
    const text = formatVerdict({
      shard: "1/4",
      status: "FAIL",
      minutes: 12,
      sha: SHA,
      run: "r1",
      plan: PLAN,
      items: [25, 243, 1128],
      steps: Array(60).fill("root-go-vet"),
      failures: Array(9).fill({
        where: "tests/" + "long-name/".repeat(20),
        test: "a case\nwith lines " + "x ".repeat(200) + secrets[0],
      }),
      timings: Array.from({ length: 300 }, (_, i) => ["modules/n" + i, 9]),
    });
    expect(text.length).toBeLessThanOrEqual(verdictLimit);
    const lines = text.split("\n");
    expect(lines[0]).toBe(
      `SHARD 1/4 FAIL 12 sha=${SHA.slice(0, 12)} run=r1 plan=${PLAN} items=25+243+1128`,
    );
    expect(lines.filter((one) => one.startsWith("- "))).toHaveLength(5);
    expect(lines).toContain("(+4 more)");
    expect(text).not.toContain(secrets[0]);
  });
});

describe("judge", () => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), "farol-judge-"));
  afterEach(() => fs.rmSync(directory, { recursive: true, force: true }));
  const ids = ["lint", "example.test/m/a", "tests/a.test.ts"];
  const record = (id, status = "PASS") => ({ id, status });
  const evidence = {
    schema: "farol-cloud-shard/1",
    sha: SHA,
    shard: 1,
    shards: 4,
    plan: PLAN,
    assigned: { gates: [ids[0]], packages: [ids[1]], files: [ids[2]] },
    results: ids.map((id) => record(id)),
    failures: [],
    timings: [["lint", 4]],
    complete: true,
  };
  const results = (...more) => ({ ...evidence, results: more });
  const assigned = (change) => ({
    ...evidence,
    assigned: { ...evidence.assigned, ...change },
  });
  const green = ids.map((id) => record(id));
  const input = {
    sha: SHA,
    shard: "1/4",
    run: "r1",
    evidence,
    exit: 0,
    seconds: 61,
    changed: false,
  };

  it("passes only a finished run of every assigned item", () => {
    expect(judge(input)).toBe(
      `SHARD 1/4 PASS 2 sha=${SHA.slice(0, 12)} run=r1 plan=${PLAN} items=1+1+1\ntimes: lint=4`,
    );
  });

  it.each([
    ["no evidence", { evidence: null }, "no-evidence"],
    [
      "a stopped preparation",
      { evidence: null, exit: 1, log: "cloud-prepare: stopped at npm\n" },
      "prepare-npm",
    ],
    [
      "cut evidence",
      { evidence: { ...evidence, complete: false } },
      "incomplete",
    ],
    [
      "a step without a result",
      { evidence: results(green[1], green[2]) },
      "lint",
    ],
    [
      "a package without a result",
      { evidence: results(green[0], green[2]) },
      "go-packages",
    ],
    [
      "a failed file",
      { evidence: results(green[0], green[1], record(ids[2], "FAIL")) },
      "test-files",
    ],
    [
      "an extra result",
      { evidence: results(...green, record("other")) },
      "results-mismatch",
    ],
    [
      "a doubled result",
      { evidence: results(...green, green[0]) },
      "lint, results-mismatch",
    ],
    [
      "contradictory results",
      { evidence: results(...green, record("lint", "FAIL")) },
      "lint, results-mismatch",
    ],
    [
      "a status that is neither",
      { evidence: results(record("lint", "SKIP"), green[1], green[2]) },
      "lint, results-mismatch",
    ],
    [
      "an item assigned twice",
      { evidence: assigned({ gates: ["lint", "lint"] }) },
      "results-mismatch",
    ],
    [
      "a failure listed beside success",
      { evidence: { ...evidence, failures: [{ where: "a", test: "b" }] } },
      "failures-listed",
    ],
    [
      "no gate step",
      {
        evidence: {
          ...assigned({ gates: [] }),
          results: green.slice(1),
        },
      },
      "empty-assignment",
    ],
    [
      "no Go package",
      {
        evidence: {
          ...assigned({ packages: [] }),
          results: [green[0], green[2]],
        },
      },
      "empty-assignment",
    ],
    [
      "no test file",
      {
        evidence: {
          ...assigned({ files: [] }),
          results: green.slice(0, 2),
        },
      },
      "empty-assignment",
    ],
    ["a time-out", { exit: 124 }, "timeout"],
    ["a failing status", { exit: 3 }, "exit-3"],
    ["a changed checkout", { changed: true }, "changed-source"],
    [
      "another commit's evidence",
      { evidence: { ...evidence, sha: "b".repeat(40) } },
      "no-evidence",
    ],
    [
      "another shard's evidence",
      { evidence: { ...evidence, shard: 2 } },
      "no-evidence",
    ],
  ])("fails on %s", (_name, change, step) => {
    const lines = judge({ ...input, ...change }).split("\n");
    expect(lines[0]).toMatch(/^SHARD 1\/4 FAIL /u);
    expect(lines[1]).toBe("failed: " + step);
  });

  it("fails on a cut evidence file", () => {
    fs.mkdirSync(directory, { recursive: true });
    const file = path.join(directory, "result.json");
    fs.writeFileSync(file, JSON.stringify(evidence).slice(0, 80));
    const written = [];
    main(
      [
        "judge",
        ...["--sha", SHA, "--shard", "1/4", "--run", "r1"],
        ...["--evidence", file, "--log", path.join(directory, "none")],
        ...["--exit", "0", "--seconds", "5", "--changed", "0"],
      ],
      (text) => written.push(text),
    );
    expect(written[0]).toContain("FAIL");
    expect(written[0]).toContain("failed: no-evidence");
  });
});
