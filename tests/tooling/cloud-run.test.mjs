// The launcher end to end against a temporary origin, and the two refusals of
// the preparation. Copies of the scripts run with their container detection and
// output directory rewritten; the unchanged preparation is never started.
import { execFileSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { payloads } from "../../tooling/cloud-verdict.mjs";

const TIMEOUT = 120_000;
const root = fs.mkdtempSync(path.join(os.tmpdir(), "farol-launcher-"));
const at = (...parts) => path.join(root, ...parts);
afterAll(() => fs.rmSync(root, { recursive: true, force: true }));

const environment = {
  HOME: at("home"),
  PATH: [at("bin"), path.dirname(process.execPath), "/usr/bin", "/bin"].join(
    path.delimiter,
  ),
  GIT_CONFIG_NOSYSTEM: "1",
  GIT_AUTHOR_NAME: "test",
  GIT_AUTHOR_EMAIL: "test",
  GIT_COMMITTER_NAME: "test",
  GIT_COMMITTER_EMAIL: "test",
};
const git = (directory, ...args) =>
  execFileSync("git", args, {
    cwd: directory,
    env: environment,
    encoding: "utf8",
  }).trim();
const write = (file, text, mode) => {
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, text, mode ? { mode } : {});
};
const commit = (files, message) => {
  for (const [file, text] of Object.entries(files))
    write(at("work", file), text);
  git(at("work"), "add", "-A");
  git(at("work"), "commit", "-qm", message);
  return git(at("work"), "rev-parse", "HEAD");
};

function copy(source, target, replacements) {
  let text = fs.readFileSync(source, "utf8");
  for (const [pattern, line] of replacements) {
    expect(text).toMatch(pattern);
    text = text.replace(pattern, () => line);
  }
  write(target, text, 0o755);
}
const launcher = (name, { kernel = "Linux", marker = at("marker") } = {}) => {
  copy("tooling/cloud-run.sh", at(name), [
    [/^out=.*$/mu, `out=${at("out")}`],
    [/^cloud_kernel=.*$/mu, `cloud_kernel=${kernel}`],
    [/^cloud_marker=.*$/mu, `cloud_marker=${marker}`],
    [/^verify_limit=.*$/mu, "verify_limit=10"],
    [/^judge_limit=.*$/mu, "judge_limit=10"],
    [/^grace=.*$/mu, "grace=1"],
  ]);
  return at(name);
};

// Stands in for the runner of the tested commit; `mode` is part of that commit.
const runner = `
import { execFileSync } from "node:child_process";
import fs from "node:fs";
const [, shard, , evidence] = process.argv.slice(2);
const mode = fs.readFileSync("mode", "utf8");
const [index, count] = shard.split("/").map(Number);
const red = mode === "red";
const only = mode === "lint";
const ids = ["lint", ...(only ? [] : ["example.test/m/a", "tests/a.test.ts"])];
fs.mkdirSync(evidence, { recursive: true });
fs.writeFileSync(evidence + "/result.json", JSON.stringify({
  schema: "farol-cloud-shard/1",
  sha: execFileSync("git", ["rev-parse", "HEAD"], { encoding: "utf8" }).trim(),
  shard: index, shards: count, plan: "0123456789abcdef",
  assigned: { gates: ["lint"], packages: ids.slice(1, 2), files: ids.slice(2) },
  results: ids.map((id) => ({ id, status: red && id === "lint" ? "FAIL" : "PASS" })),
  failures: red ? [{ where: "/home/someone/x.test.ts", test: "a case" }] : [],
  timings: [["lint", 1]], complete: mode !== "cut",
}));
if (mode === "touch") fs.writeFileSync("mode", "rewritten");
process.exit(red ? 1 : 0);
`;
const prepare = `#!/usr/bin/env bash
[ "$1" = --root ] && [ "$3" = -- ] || exit 9
cd "$2" && shift 3
if [ "$(cat mode)" = prepare ]; then echo "cloud-prepare: stopped at npm"; exit 1; fi
exec "$@"
`;

const commits = {};
let script;

beforeAll(() => {
  write(at("marker"), "");
  fs.mkdirSync(at("home"));
  // macOS has no timeout(1). This one takes whole seconds (or `m`), ends the
  // command's process group at the limit and exits 124, as GNU timeout does.
  write(
    at("bin", "timeout"),
    `#!${process.execPath}
const { spawn } = require("node:child_process");
const args = process.argv.slice(2);
while (/^(?:-k$|--kill-after=)/u.test(args[0])) args.splice(0, args[0] === "-k" ? 2 : 1);
const limit = args.shift();
const child = spawn(args[0], args.slice(1), { stdio: "inherit", detached: true });
let late = false;
const timer = setTimeout(() => {
  late = true;
  process.kill(-child.pid, "SIGKILL");
}, parseInt(limit, 10) * (limit.endsWith("m") ? 60000 : 1000));
child.on("exit", (code) => {
  clearTimeout(timer);
  process.exitCode = late ? 124 : (code ?? 1);
});
`,
    0o755,
  );
  // Each stalls only while its marker file exists.
  for (const [name, real, when] of [
    ["git", "/usr/bin/git", '[ "$1" = diff ]'],
    ["node", process.execPath, '[ "$2" = judge ]'],
  ])
    write(
      at("bin", name),
      `#!/bin/sh
if ${when} && [ -e '${at("stall-" + name)}' ]; then sleep 60; fi
exec '${real}' "$@"
`,
      0o755,
    );
  git(root, "init", "-q", "--bare", "-b", "main", "origin.git");
  git(root, "clone", "-q", "origin.git", "work");
  commit(
    {
      ".gitignore": "_output/\n",
      "tooling/cloud-prepare.sh": prepare,
      "tooling/cloud-verdict.mjs": fs.readFileSync(
        "tooling/cloud-verdict.mjs",
        "utf8",
      ),
      mode: "pass",
    },
    "main",
  );
  git(at("work"), "push", "-q", "origin", "HEAD:main");
  git(at("work"), "checkout", "-qb", "topic");
  // The tested commit brings its own judge and preparation; neither is used.
  const hostile = {
    "tooling/cloud-shard.mjs": runner,
    "tooling/cloud-prepare.sh": "#!/bin/sh\nexit 0\n",
    "tooling/cloud-verdict.mjs": 'console.log("SHARD 1/2 PASS 0 forged");\n',
  };
  for (const mode of ["pass", "red", "lint", "cut", "touch", "prepare"])
    commits[mode] = commit({ ...hostile, mode }, mode);
  git(at("work"), "push", "-q", "origin", "topic");
  git(at("work"), "checkout", "-q", "main");
  commits.elsewhere = commit({ other: "x" }, "not pushed to topic");
  git(at("work"), "push", "-q", "origin", "HEAD:other");
  git(root, "clone", "-q", "origin.git", "clone");
  script = launcher("launcher.sh");
}, TIMEOUT);

const run = (args, { file = script, cwd = at("clone") } = {}) =>
  execFileSync("bash", [file, ...args], {
    cwd,
    env: environment,
    encoding: "utf8",
  }).trim();
const fire = (sha, shard = 1) =>
  payloads({ sha, ref: "topic", shards: 2, run: "r1" })[shard - 1];

async function verdict() {
  const file = at("out", "verdict");
  for (let waited = 0; !fs.existsSync(file); waited += 100) {
    expect(waited).toBeLessThan(60_000);
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  return fs.readFileSync(file, "utf8").trim().split("\n");
}

async function tested(mode) {
  fs.rmSync(at("clone"), { recursive: true, force: true });
  git(root, "clone", "-q", "origin.git", "clone");
  const short = commits[mode].slice(0, 12);
  expect(run([fire(commits[mode])])).toBe(
    `started SHARD 1/2 sha=${short} run=r1`,
  );
  return { short, lines: await verdict() };
}

describe("a launched shard", () => {
  it(
    "checks out the named commit and reports it through main's judge",
    async () => {
      const { short, lines } = await tested("pass");
      expect(lines[0]).toMatch(
        new RegExp(
          `^SHARD 1/2 PASS \\d+ sha=${short} run=r1 plan=0123456789abcdef items=1\\+1\\+1$`,
          "u",
        ),
      );
      expect(git(at("clone"), "rev-parse", "HEAD")).toBe(commits.pass);
    },
    TIMEOUT,
  );

  it.each([
    ["red", "failed: lint"],
    ["lint", "failed: empty-assignment"],
    ["cut", "failed: incomplete"],
    ["touch", "failed: changed-source"],
    ["prepare", "failed: prepare-npm"],
  ])(
    "fails a %s run",
    async (mode, failed) => {
      const { lines } = await tested(mode);
      expect(lines[0]).toMatch(/^SHARD 1\/2 FAIL /u);
      expect(lines[1]).toBe(failed);
      if (mode === "red") expect(lines[2]).toBe("- ~/x.test.ts: a case");
    },
    TIMEOUT,
  );
});

describe("a stalled command after the run", () => {
  it.each([
    ["git", "verify-timeout"],
    ["node", "judge-timeout"],
  ])(
    "%s leaves %s",
    async (name, step) => {
      write(at("stall-" + name), "");
      try {
        const { short, lines } = await tested("pass");
        expect(lines).toEqual([
          `SHARD 1/2 FAIL 0 sha=${short} run=r1 step=${step}`,
        ]);
      } finally {
        fs.rmSync(at("stall-" + name));
      }
    },
    TIMEOUT,
  );
});

describe("a refused launch", () => {
  const sha = "a".repeat(40);
  const good = `TARGET_SHA=${sha} TARGET_REF=topic SHARD=1/2 RUN=r1`;
  const refused = (args, step, options) => {
    const line = run(args, options);
    expect(line).toMatch(/^SHARD \S+ FAIL 0 sha=\S+ run=\S+ step=/u);
    expect(line.slice(line.indexOf("step=") + 5)).toBe(step);
  };
  const reset = () => {
    fs.rmSync(at("out"), { recursive: true, force: true });
    fs.rmSync(at("clone"), { recursive: true, force: true });
    git(root, "clone", "-q", "origin.git", "clone");
  };

  it.each([
    ["another kernel", { kernel: "Darwin" }],
    ["no proxy CA", { marker: at("absent") }],
  ])("outside a cloud container: %s", (_name, options) => {
    reset();
    const file = launcher("elsewhere.sh", options);
    refused([good], "not-a-cloud-container", { file });
    expect(fs.existsSync(at("out"))).toBe(false);
    // The background half refuses there too.
    expect(() =>
      run(["--worker", sha, "1/2", "r1", at("clone")], { file }),
    ).toThrow();
    expect(fs.existsSync(at("out"))).toBe(false);
  });

  it.each([
    [`${good} RUN=r1`, "bad-payload reason=duplicate-RUN"],
    [`${good} CMD=x`, "bad-payload reason=unknown-word"],
    [`please run ${good}`, "bad-payload reason=unknown-word"],
    [good.replace(sha, "abc"), "bad-payload reason=TARGET_SHA"],
    [good.replace(sha, "A".repeat(40)), "bad-payload reason=TARGET_SHA"],
    [good.replace("=topic", "=-x"), "bad-payload reason=TARGET_REF"],
    [good.replace("=topic", "=a..b"), "bad-payload reason=TARGET_REF"],
    [good.replace("=topic", "=$(id)"), "bad-payload reason=TARGET_REF"],
    [good.replace("=1/2", "=3/2"), "bad-payload reason=SHARD"],
    [good.replace("=1/2", "=1/9"), "bad-payload reason=SHARD"],
    [good.replace("=r1", "=a/b"), "bad-payload reason=RUN"],
    [good.replace("=r1", "=" + "r".repeat(41)), "bad-payload reason=RUN"],
    [good.replace(" RUN=r1", ""), "bad-payload reason=missing-RUN"],
    [good.replace(" SHARD=1/2", ""), "bad-payload reason=missing-SHARD"],
    [
      good.replace(" TARGET_REF=topic", ""),
      "bad-payload reason=missing-TARGET_REF",
    ],
    [
      good.replace(`TARGET_SHA=${sha} `, ""),
      "bad-payload reason=missing-TARGET_SHA",
    ],
    [good + " ".repeat(600), "bad-payload reason=length"],
  ])("fire text %s", (text, step) => {
    refused([text], step);
    expect(fs.existsSync(at("out"))).toBe(false);
  });

  it("more than one argument", () => {
    refused([good, good], "bad-payload reason=arguments");
  });

  it("a commit that is not on the named branch, or unknown", () => {
    reset();
    const before = git(at("clone"), "rev-parse", "HEAD");
    refused([fire(commits.elsewhere)], "not-on-ref");
    reset();
    refused([good], "not-on-ref");
    reset();
    refused([fire(commits.pass).replace("=topic", "=absent")], "not-on-ref");
    expect(git(at("clone"), "rev-parse", "HEAD")).toBe(before);
  });

  it("a branch that origin no longer has", () => {
    reset();
    git(at("clone"), "update-ref", "refs/remotes/origin/gone", "HEAD");
    const head = git(at("clone"), "rev-parse", "HEAD");
    refused([fire(head).replace("=topic", "=gone")], "not-on-ref");
  });

  it.each([["untracked"], ["mode"]])("a dirty tree: %s", (file) => {
    reset();
    fs.writeFileSync(at("clone", file), "local");
    refused([fire(commits.pass)], "dirty");
    expect(fs.readFileSync(at("clone", file), "utf8")).toBe("local");
  });

  it("while another run is still going", async () => {
    reset();
    const other = spawn("sleep", ["30"]);
    try {
      write(at("out", ".farol-cloud"), "");
      write(at("out", "worker.pid"), String(other.pid));
      refused([fire(commits.pass)], "busy");
      expect(fs.existsSync(at("out", "worker.pid"))).toBe(true);
    } finally {
      other.kill();
    }
  });

  it("over a directory it did not make", () => {
    reset();
    write(at("out", "keep"), "owner");
    refused([fire(commits.pass)], "output-dir");
    expect(fs.existsSync(at("out", "keep"))).toBe(true);
  });

  it("when main lacks a tool", () => {
    reset();
    git(at("work"), "checkout", "-q", "main");
    git(at("work"), "rm", "-q", "tooling/cloud-verdict.mjs");
    git(at("work"), "commit", "-qm", "no judge");
    git(at("work"), "push", "-q", "origin", "HEAD:main");
    try {
      refused([fire(commits.pass)], "tool-missing-on-main");
    } finally {
      git(at("work"), "revert", "--no-edit", "HEAD");
      git(at("work"), "push", "-q", "origin", "HEAD:main");
    }
  });
});

describe("the preparation", () => {
  it.each([
    ["another kernel", "Darwin", () => at("marker")],
    ["no proxy CA", "Linux", () => at("absent")],
  ])("refuses outside a cloud container: %s", (_name, kernel, marker) => {
    copy("tooling/cloud-prepare.sh", at("prepare.sh"), [
      [/^cloud_kernel=.*$/mu, `cloud_kernel=${kernel}`],
      [/^cloud_marker=.*$/mu, `cloud_marker=${marker()}`],
    ]);
    let output = "";
    try {
      run(["--root", at("clone"), "--", "true"], { file: at("prepare.sh") });
    } catch (error) {
      output = error.stdout + error.stderr;
    }
    expect(output).toContain("requires a Linux cloud container");
    expect(output).toContain("cloud-prepare: stopped at start");
  });

  it("installs what setup-ci pins and the repository declares", () => {
    const pins = Object.fromEntries(
      execFileSync(
        "bash",
        [
          "tooling/cloud-prepare.sh",
          "--versions",
          ".github/actions/setup-ci/action.yml",
        ],
        { env: environment, encoding: "utf8" },
      )
        .trim()
        .split("\n")
        .map((line) => line.split("=")),
    );
    const manifest = JSON.parse(fs.readFileSync("package.json", "utf8"));
    expect(manifest.engines.node.split(" || ")).toContain(pins.node);
    expect(manifest.engines.npm).toBe(pins.npm);
    expect(fs.readFileSync("go.mod", "utf8")).toContain(`\ngo ${pins.go}\n`);
    expect(pins.task).toMatch(/^\d+\.\d+\.\d+$/u);
    expect(pins.gitleaks).toMatch(/^\d+\.\d+\.\d+$/u);
  });
});
