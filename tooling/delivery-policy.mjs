import assert from "node:assert/strict";
import fs from "node:fs";
import { parseDocument } from "yaml";
import {
  CHANGES_OUTPUTS,
  CHANGES_STEPS,
  CHECKS_STEPS,
  LINUX_ELECTRON_JOB,
  REQUIRED_RUN,
  REVIEWED_JOBS,
  SETUP_CI,
  WARM_JOB,
} from "./reviewed-ci-steps.mjs";
import { coreParts } from "./core-test-plan.mjs";
import { portableParts } from "./portable-test-plan.mjs";

export function readWorkflow(file) {
  const document = parseDocument(fs.readFileSync(file, "utf8"), {
    uniqueKeys: true,
  });
  assert.equal(document.errors.length, 0, `${file}: invalid YAML`);
  return document.toJS();
}

const OWNER_GUARD = "/usr/bin/python3 -I scripts/assert-owner-untouched.py --";
const CLEAN_TREE_GUARD = `git diff --check
status=$(git status --porcelain=v1)
test -z "$status"
test "$(git rev-parse HEAD)" = "$GITHUB_SHA"
`;
// For a pull_request the checkout leaves HEAD detached at github.sha. This
// detects revision drift in the working tree only; it does not make code of
// the candidate trustworthy.
const IDENTITY_STEP = {
  name: "Require the checked-out candidate",
  run: 'test "$(git rev-parse HEAD)" = "$GITHUB_SHA"',
};
const FAILED_SCOPE_PRINT =
  "node tooling/print-failed-scope.mjs _output/evidence/test-scopes";
// `portable` and `portable_core` hold no work: each succeeds when every part
// of it did.
const CORE_PARTS = Object.keys(coreParts);
const CORE_JOBS = CORE_PARTS.map((part) => `portable_core_${part}`);
const PORTABLE_PARTS = Array.from({ length: portableParts }, (_, i) => i + 1);
const PORTABLE_JOBS = PORTABLE_PARTS.map((n) => `portable_tests_${n}`);
const AGGREGATES = { portable: PORTABLE_JOBS, portable_core: CORE_JOBS };
const HEAVY_JOBS = [...PORTABLE_JOBS, ...CORE_JOBS, "native"];
// `internal` only hides a task from the command line.
const TASK_KEYS = ["desc", "cmds", "platforms", "internal"];
const CORE_GATE =
  "/usr/bin/python3 -I ./scripts/assert-owner-untouched.py -- node tooling/check-core.mjs";
const share = (number) =>
  `npm run test:cloud -- --part=${number}/${portableParts}`;
// What each part of the portable tests runs, its share of the files first of
// all. With `checks` they run everything of `ci:cloud:portable`.
const portableTask = (number) => [
  ...(number === 1 ? [{ task: "release:preflight" }] : []),
  `/usr/bin/python3 -I ./scripts/assert-owner-untouched.py -- ${share(number)}`,
  ...(number === 1 ? [{ task: "test:tooling" }] : []),
  ...(number === 2 ? [{ task: "vm:test" }] : []),
];
const CHECKOUT_USES =
  "actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683";
const WORKFLOW_KEYS = ["name", "on", "permissions", "concurrency", "jobs"];
const JOB_KEYS = [
  "runs-on",
  "timeout-minutes",
  "needs",
  "if",
  "outputs",
  "steps",
];
const STEP_KEYS = ["name", "id", "uses", "with", "env", "run", "if"];
const PLATFORM = { "ubuntu-24.04": "linux", "macos-26": "darwin" };

// Expand one Taskfile task into the ordered shell commands it executes on a
// platform. A `task:` reference expands in place; a task whose `platforms`
// exclude the platform is skipped, as Task itself skips it.
export function taskCommands(taskfile, name, platform, stack = []) {
  const task = taskfile.tasks?.[name];
  assert.ok(task, `Taskfile: unknown task ${name}`);
  assert.ok(!stack.includes(name), `Taskfile: task cycle at ${name}`);
  // Only what this expansion models. Anything else could change what runs
  // (status, sources, preconditions, ignore_error, run, defer, ...).
  for (const key of Object.keys(task))
    assert.ok(
      TASK_KEYS.includes(key),
      `Taskfile: ${name} uses unmodeled key ${key}`,
    );
  assert.ok(Array.isArray(task.cmds), `Taskfile: ${name} cmds`);
  assert.ok(
    task.platforms === undefined ||
      (Array.isArray(task.platforms) &&
        task.platforms.every((item) => typeof item === "string")),
    `Taskfile: ${name} platforms`,
  );
  if (task.platforms && !task.platforms.includes(platform)) return [];
  const commands = [];
  for (const cmd of task.cmds) {
    if (typeof cmd === "string") commands.push(cmd.trim());
    else {
      assert.deepEqual(Object.keys(cmd), ["task"], `Taskfile: ${name} cmd`);
      commands.push(
        ...taskCommands(taskfile, cmd.task, platform, [...stack, name]),
      );
    }
  }
  return commands;
}

// The ordered commands a job executes on its runner: every line of every
// unconditional run step, `task <name>` lines expanded through the Taskfile.
// The clean-tree guard and the failure-only diagnostics are framing, not
// work, and are asserted separately.
export function jobCommands(job, taskfile) {
  const platform = PLATFORM[job["runs-on"]];
  assert.ok(platform, `unknown runner ${job["runs-on"]}`);
  const commands = [];
  for (const step of job.steps) {
    if (!step.run || step.if) continue;
    if (step.run === CLEAN_TREE_GUARD || step.run === IDENTITY_STEP.run)
      continue;
    for (const raw of step.run.split("\n")) {
      const line = raw.trim();
      if (!line || line.startsWith("#")) continue;
      const ref = /^task ([A-Za-z0-9:_-]+)$/u.exec(line);
      if (ref) commands.push(...taskCommands(taskfile, ref[1], platform));
      else {
        assert.doesNotMatch(line, /^task /u, `unsupported task line: ${line}`);
        commands.push(line);
      }
    }
  }
  return commands.map((command) => `${platform}\t${command}`);
}

// Every command of the pull request graph with its platform, sorted so that
// two graphs compare as multisets.
export function graphCommands(pr, taskfile, jobs) {
  return jobs.flatMap((id) => jobCommands(pr.jobs[id], taskfile)).sort();
}

export function assertDeliveryPolicy(
  policy,
  pr,
  release,
  setup,
  taskfile = readWorkflow("Taskfile.yml"),
  scripts = JSON.parse(fs.readFileSync("package.json", "utf8")).scripts,
) {
  assert.deepEqual(policy, {
    schema: 1,
    integration: "pr",
    defaultBranch: "main",
    mergeMethod: "merge",
    ci: "pull_request",
    release: "version-tag",
    deploy: "verified-tag",
    requiredChecks: [
      "changes",
      "checks",
      "portable",
      "portable_core",
      "native",
      "required",
    ],
    releaseJobs: ["build", "publish"],
    tagPattern: "v*",
    versionSource: "package.json",
    prerelease: "version-channel",
  });
  assert.deepEqual(Object.keys(pr.on), [policy.ci]);
  assert.deepEqual(Object.keys(pr.on.pull_request), ["types"]);
  assert.deepEqual(pr.on.pull_request.types, [
    "opened",
    "synchronize",
    "reopened",
    "ready_for_review",
  ]);
  // The required names, and before each aggregate the parts it stands for.
  assert.deepEqual(
    Object.keys(pr.jobs),
    policy.requiredChecks.flatMap((id) => [...(AGGREGATES[id] ?? []), id]),
  );
  assert.deepEqual(Object.keys(release.on), ["push", "workflow_dispatch"]);
  assert.deepEqual(release.on.push, { tags: [policy.tagPattern] });
  const inputs = release.on.workflow_dispatch.inputs;
  assert.deepEqual(Object.keys(inputs), [
    "action",
    "candidate_run_id",
    "draft_release_id",
    "manifest_sha256",
  ]);
  assert.equal(inputs.action.required, true);
  assert.equal(inputs.action.type, "choice");
  assert.deepEqual(inputs.action.options, ["prepare", "publish"]);
  assert.equal(inputs.action.default, "prepare");
  for (const key of ["candidate_run_id", "draft_release_id", "manifest_sha256"])
    assert.equal(inputs[key].type, "string");
  assert.deepEqual(Object.keys(release.jobs), policy.releaseJobs);
  assert.equal(
    pr.concurrency.group,
    "pr-${{ github.event.pull_request.number }}",
  );
  assert.equal(pr.concurrency["cancel-in-progress"], true);
  assert.equal(release.concurrency.group, "tagged-prerelease");
  assert.equal(release.concurrency["cancel-in-progress"], false);
  for (const workflow of [pr, release]) {
    assert.deepEqual(workflow.permissions, { contents: "read" });
    for (const [id, job] of Object.entries(workflow.jobs)) {
      if (workflow === release && id === "publish")
        assert.deepEqual(job.permissions, {
          contents: "write",
          actions: "read",
        });
      else assert.equal(job.permissions, undefined);
      assert.ok(
        Number.isInteger(job["timeout-minutes"]) && job["timeout-minutes"] > 0,
      );
      assert.ok(["ubuntu-24.04", "macos-26"].includes(job["runs-on"]));
      for (const step of job.steps) {
        if (step.uses === "./.github/actions/setup-ci") continue;
        if (step.uses)
          assert.match(step.uses, /^actions\/[a-z-]+@[a-f0-9]{40}$/u);
        if (step.uses?.startsWith("actions/checkout@")) {
          assert.equal(step.with["fetch-depth"], 0);
          assert.equal(step.with["persist-credentials"], false);
        }
      }
    }
    assert.doesNotMatch(
      JSON.stringify(workflow),
      /secrets\.|pull_request_target|workflow_run/u,
    );
  }
  // The setup action alone may name the two halves of the cache action.
  for (const step of setup.runs.steps)
    if (step.uses)
      assert.match(
        step.uses,
        /^actions\/(?:[a-z-]+|cache\/(?:restore|save))@[a-f0-9]{40}$/u,
      );
  const commands = (job) => job.steps.map((step) => step.run ?? "").join("\n");
  assert.match(commands(pr.jobs.checks), /task scan:secrets/u);
  // Docs-only candidates skip only the heavy jobs, never the cheap checks.
  for (const check of [
    "typecheck",
    "lint",
    "format:check",
    "architecture",
    "runtime:check",
    "docs:check",
  ])
    assert.ok(commands(pr.jobs.checks).includes(`npm run ${check}\n`), check);
  // The skip decision comes from the base branch's classifier.
  const classify = commands(pr.jobs.changes);
  assert.ok(
    classify.includes('git show "$PR_BASE_SHA:tooling/ci-paths.mjs"'),
    "base classifier",
  );
  assert.doesNotMatch(classify, /node tooling\/ci-paths\.mjs/u);
  // Go comes from the verified official archive, never a toolcache SDK, and
  // caches hold downloads only, never the Go build cache.
  assert.ok(
    !setup.runs.steps.some((step) =>
      step.uses?.startsWith("actions/setup-go@"),
    ),
    "no setup-go",
  );
  const installGo = setup.runs.steps.find(
    (step) => step.name === "Install the official Go SDK",
  );
  assert.match(installGo?.run ?? "", /https:\/\/go\.dev\/dl\/\$archive/u);
  assert.match(installGo?.run ?? "", /shasum -a 256 -c -/u);
  // Only a run of main saves: a cache of a pull request or of a scratch branch
  // serves no other pull request and pushes main's out of the quota. setup-node
  // and the combined cache action would save in every run.
  for (const step of setup.runs.steps) {
    if (step.uses?.startsWith("actions/setup-node@"))
      assert.equal(step.with.cache, undefined, "setup-node cache");
    if (!/^actions\/cache[@/]/u.test(step.uses ?? "")) continue;
    assert.doesNotMatch(String(step.with.path), /go-build|GOCACHE|_output/u);
    assert.match(step.uses, /^actions\/cache\/(?:restore|save)@/u);
    if (step.uses.startsWith("actions/cache/save@"))
      assert.match(
        step.if ?? "",
        /^github\.ref == 'refs\/heads\/main' && /u,
        "cache save outside main",
      );
  }
  assert.match(commands(pr.jobs.checks), /delivery-policy\.test\.mjs/u);
  assertPullRequestGraph(pr, taskfile, setup);
  assertPortableGate(policy, pr, setup, taskfile, scripts);
  assert.equal(release.jobs.build["runs-on"], "macos-26");
  assert.equal(
    release.jobs.build.if,
    "github.event_name == 'push' || inputs.action == 'prepare'",
  );
  assert.equal(
    release.jobs.publish.if,
    "github.event_name == 'workflow_dispatch' && inputs.action == 'publish'",
  );
  assert.equal(release.jobs.publish.needs, undefined);
  const build = commands(release.jobs.build);
  assert.match(
    build,
    /refs\/tags\/\$RELEASE_TAG:refs\/farol\/published-release-tag/u,
  );
  assert.match(build, /node tooling\/release-candidate\.mjs prepare/u);
  assert.match(build, /tooling\/ci-go-inputs\.mjs/u);
  assert.match(build, /task ci\n/u);
  assert.match(build, /task package -- --go-inputs=/u);
  assert.match(build, /tooling\/prepare-release-archive\.py/u);
  assert.match(build, /tooling\/verify-release-assets\.mjs/u);
  // Release preparation must never transfer unqualified bytes through Actions
  // artifacts, caches, logs or a release fallback. Keep its exact step contract.
  assert.deepEqual(
    release.jobs.build.steps.map((step) => step.uses ?? step.name),
    [
      release.jobs.build.steps[0].uses,
      "Fetch the pushed tag object as published",
      "./.github/actions/setup-ci",
      "Verify exact release channel, source and accepted-main ancestry",
      "Provision approved backend build inputs",
      "Run the full unchanged source gate including secret scans",
      "Build the exact clean candidate",
      "D16 — Developer ID signing and notarization placeholder",
      "Prepare and verify the three public assets",
    ],
  );
  assert.doesNotMatch(
    JSON.stringify(release),
    /actions\/(?:upload|download)-artifact|actions\/cache|gh release|curl|wget/u,
  );
  assert.doesNotMatch(build, /base64|cat |tee |git push/u);
  const publish = release.jobs.publish;
  assert.deepEqual(publish.steps.map((step) => step.run).filter(Boolean), [
    "node tooling/release-candidate.mjs publish",
  ]);
  assert.equal(publish.steps.length, 3);
  assert.ok(publish.steps[0].uses.startsWith("actions/checkout@"));
  assert.ok(publish.steps[1].uses.startsWith("actions/setup-node@"));
  assert.deepEqual(publish.steps[2].env, { GH_TOKEN: "${{ github.token }}" });
  assertFullMacGate(release, release.jobs.build, { run: "task ci" }, taskfile);
}

// A pull request tests only platform Go packages on the Mac, so the tagged and
// daily builds keep the whole core running there. The step that starts
// `task ci` is pinned, and `ci` is expanded as Task would run it on macOS:
// nothing on the way may skip the core gate or ignore its failure.
function assertFullMacGate(workflow, job, { run, env }, taskfile) {
  assert.equal(job["runs-on"], "macos-26", "full gate runner");
  for (const key of ["defaults", "env"])
    assert.equal(workflow[key], undefined, `full gate workflow ${key}`);
  for (const key of ["continue-on-error", "defaults", "strategy", "container"])
    assert.equal(job[key], undefined, `full gate job ${key}`);
  assert.deepEqual(job.env, env, "full gate job env");
  const steps = job.steps.filter((step) => /^task ci$/mu.test(step.run ?? ""));
  assert.deepEqual(
    steps,
    [
      {
        name: "Run the full unchanged source gate including secret scans",
        run,
      },
    ],
    "full gate step",
  );
  assert.deepEqual(
    Object.keys(taskfile),
    ["version", "tasks"],
    "Taskfile: top-level keys",
  );
  assert.ok(
    taskCommands(taskfile, "ci", "darwin").includes(CORE_GATE),
    "ci runs the full core on macOS",
  );
}

// The parts of `portable` repeat nothing that `checks` runs on the same commit:
// the static checks and the secret scan of the whole portable gate are only
// there. So every command of `ci:cloud:portable` must run in a part or in
// `checks`, its setup included, and `checks` must stay a required job that
// nothing skips.
export function assertPortableGate(policy, pr, setup, taskfile, scripts) {
  assert.ok(policy.requiredChecks.includes("checks"), "checks is required");
  const { required } = pr.jobs;
  assert.ok(required.needs.includes("checks"), "required waits for checks");
  assert.equal(required.steps[0].env.CHECKS, "${{ needs.checks.result }}");
  assert.match(
    required.steps[0].run,
    /^test "\$CHECKS" = success$/mu,
    "required holds checks",
  );
  assert.equal(pr.jobs.checks.if, undefined, "checks condition");
  const unguarded = (line) =>
    line.replace(/^.*scripts\/assert-owner-untouched\.py -- /u, "");
  const work = (job) =>
    jobCommands(job, taskfile).map((line) =>
      unguarded(line.slice(line.indexOf("\t") + 1)),
    );
  const setupLines = setup.runs.steps
    .filter((step) => step.if === undefined)
    .flatMap((step) => (step.run ?? "").split("\n"))
    .map((line) => line.trim());
  const parts = PORTABLE_JOBS.map((id) => work(pr.jobs[id]));
  // The test files are covered only when every share of them runs.
  const tests = parts.every((lines, index) => lines.includes(share(index + 1)));
  assert.equal(
    scripts["test:cloud"],
    "node tooling/test-scopes.mjs --scope=cloud",
    "test:cloud script",
  );
  const covered = new Set([
    ...work(pr.jobs.checks),
    ...setupLines,
    ...parts.flat(),
    ...(tests ? ["npm run test:cloud"] : []),
  ]);
  assert.doesNotMatch(scripts["ci:cloud"], /[|;]/u, "ci:cloud is a chain");
  const whole = taskCommands(taskfile, "ci:cloud:portable", "linux")
    .map(unguarded)
    .flatMap((line) =>
      line === "npm run ci:cloud" ? scripts["ci:cloud"].split(" && ") : [line],
    );
  assert.deepEqual(
    whole.filter((line) => !covered.has(line)),
    [],
    "a command of ci:cloud:portable that no required job runs",
  );
}

// The pull request graph: the heavy jobs run in parallel, `portable` and
// `portable_core` gate their parts and `required` gates everything. Together
// they must run exactly what the single portable and native jobs ran, each
// static check once; tests/tooling/delivery-policy.test.mjs compares the
// expanded command lists with the reviewed pre-split fixture,
// tooling/portable-test-plan.mjs divides the test files and
// tooling/core-test-plan.mjs the core gate.
function assertPullRequestGraph(pr, taskfile, setupAction) {
  const commands = (job) => job.steps.map((step) => step.run ?? "").join("\n");
  // Execution semantics, not only command text. Nothing may change how a job
  // or step runs, fails or reports: no continue-on-error, defaults, shell,
  // strategy or other key outside the reviewed set.
  assert.deepEqual(
    Object.keys(taskfile),
    ["version", "tasks"],
    "Taskfile: top-level keys",
  );
  for (const key of Object.keys(pr))
    assert.ok(WORKFLOW_KEYS.includes(key), `workflow key ${key}`);
  for (const [id, job] of Object.entries(pr.jobs)) {
    for (const key of Object.keys(job))
      assert.ok(JOB_KEYS.includes(key), `${id}: job key ${key}`);
    for (const step of job.steps) {
      for (const key of Object.keys(step))
        assert.ok(STEP_KEYS.includes(key), `${id}: step key ${key}`);
      // Only the failed-scope print may be conditional, and only on failure.
      if (step.if !== undefined)
        assert.ok(
          step.if === "failure()" && [...PORTABLE_JOBS, "native"].includes(id),
          `${id}: step condition ${step.if}`,
        );
      // Environment is reviewed only where a step reads job results.
      if (step.env)
        assert.ok(
          (id === "changes" && step.id === "paths") ||
            Object.hasOwn(AGGREGATES, id) ||
            id === "required",
          `${id}: step env`,
        );
    }
  }
  // Every job that consumes source starts with exactly one reviewed checkout of
  // the candidate: unconditional, no ref, repository, path or token.
  for (const id of ["changes", "checks", ...HEAVY_JOBS]) {
    const steps = pr.jobs[id].steps;
    const checkouts = steps.filter((step) =>
      step.uses?.startsWith("actions/checkout@"),
    );
    assert.equal(checkouts.length, 1, `${id}: exactly one checkout`);
    assert.equal(steps[0], checkouts[0], `${id}: checkout is first`);
    assert.deepEqual(
      Object.keys(steps[0]).sort(),
      ["uses", "with"],
      `${id}: checkout keys`,
    );
    assert.equal(steps[0].uses, CHECKOUT_USES, `${id}: checkout action`);
    assert.deepEqual(
      steps[0].with,
      { "fetch-depth": 0, "persist-credentials": false },
      `${id}: checkout inputs`,
    );
  }
  for (const id of [...Object.keys(AGGREGATES), "required"])
    assert.ok(
      !pr.jobs[id].steps.some((step) => step.uses),
      `${id} uses no action`,
    );
  // The skip decision: `changes` is pinned exactly, down to the classifier
  // invocation and the output it exposes, and `checks` is pinned step by step.
  assert.deepEqual(
    Object.keys(pr.jobs.changes).sort(),
    ["outputs", "runs-on", "steps", "timeout-minutes"],
    "changes keys",
  );
  assert.deepEqual(pr.jobs.changes.outputs, CHANGES_OUTPUTS, "changes outputs");
  assert.deepEqual(pr.jobs.changes.steps, CHANGES_STEPS, "changes steps");
  assert.equal(pr.jobs.checks.if, undefined, "checks condition");
  assert.equal(pr.jobs.checks.needs, undefined, "checks needs");
  assert.deepEqual(pr.jobs.checks.steps, CHECKS_STEPS, "checks steps");
  assert.equal(pr.jobs.required.steps[0].run, REQUIRED_RUN, "required script");
  // BEGIN R3 candidate identity: the checked-out HEAD is github.sha before any
  // workload runs, and the final guard repeats the comparison afterwards.
  for (const id of ["checks", ...HEAVY_JOBS]) {
    assert.deepEqual(pr.jobs[id].steps[2], IDENTITY_STEP, `${id} identity`);
    assert.equal(
      pr.jobs[id].steps.filter((step) => step.name === IDENTITY_STEP.name)
        .length,
      1,
      `${id} identity count`,
    );
    assert.ok(
      pr.jobs[id].steps
        .at(-1)
        .run.endsWith('test "$(git rev-parse HEAD)" = "$GITHUB_SHA"\n'),
      `${id} guard identity`,
    );
  }
  // END R3 candidate identity
  // BEGIN R3 exact jobs: every job of the workflow equals its reviewed copy.
  assert.deepEqual(Object.keys(pr.jobs), Object.keys(REVIEWED_JOBS), "job set");
  for (const [id, reviewed] of Object.entries(REVIEWED_JOBS))
    assert.deepEqual(pr.jobs[id], reviewed, `${id} reviewed definition`);
  // END R3 exact jobs
  // Actions appear only where reviewed: the checkout first, then the setup
  // action in every job that builds or tests, and nowhere else.
  const usesAt = (id) =>
    pr.jobs[id].steps.flatMap((step, index) => (step.uses ? [index] : []));
  assert.deepEqual(usesAt("changes"), [0], "changes actions");
  assert.deepEqual(usesAt("required"), [], "required actions");
  for (const id of Object.keys(AGGREGATES))
    assert.deepEqual(usesAt(id), [], `${id} actions`);
  for (const id of ["checks", ...HEAVY_JOBS]) {
    assert.deepEqual(usesAt(id), [0, 1], `${id} actions`);
    assert.equal(
      pr.jobs[id].steps[1].uses,
      "./.github/actions/setup-ci",
      `${id} setup action`,
    );
  }
  // The setup action cannot move the checkout to another revision: its steps
  // are pinned exactly and may not contain a checkout or a git command that
  // changes the working tree or fetches other history.
  assert.deepEqual(
    {
      name: setupAction.name,
      description: setupAction.description,
      inputs: setupAction.inputs,
      using: setupAction.runs.using,
      steps: setupAction.runs.steps,
    },
    SETUP_CI,
    "setup-ci action",
  );
  // No pre or post hook, no other runs key.
  assert.deepEqual(Object.keys(setupAction.runs), ["using", "steps"]);
  assert.deepEqual(Object.keys(setupAction), [
    "name",
    "description",
    "inputs",
    "runs",
  ]);
  for (const step of setupAction.runs.steps) {
    assert.ok(!step.uses?.startsWith("actions/checkout@"), "setup-ci checkout");
    assert.doesNotMatch(
      step.run ?? "",
      /git\s+(?:checkout|switch|reset|restore|fetch|worktree|pull|merge)\b/u,
      "setup-ci git command",
    );
  }
  const runners = {
    changes: "ubuntu-24.04",
    checks: "ubuntu-24.04",
    ...Object.fromEntries(PORTABLE_JOBS.map((id) => [id, "ubuntu-24.04"])),
    portable: "ubuntu-24.04",
    ...Object.fromEntries(CORE_JOBS.map((id) => [id, "ubuntu-24.04"])),
    portable_core: "ubuntu-24.04",
    native: "macos-26",
    required: "ubuntu-24.04",
  };
  for (const [id, runner] of Object.entries(runners))
    assert.equal(pr.jobs[id]["runs-on"], runner, `${id} runner`);
  for (const name of HEAVY_JOBS) {
    assert.equal(pr.jobs[name].needs, "changes", `${name} needs`);
    assert.equal(
      pr.jobs[name].if,
      "needs.changes.outputs.docs_only != 'true'",
      `${name} if`,
    );
  }
  // Every job that checks out source ends on the exact clean-tree guard.
  for (const name of ["checks", ...HEAVY_JOBS]) {
    const last = pr.jobs[name].steps.at(-1);
    assert.equal(last.name, "Require unchanged source", `${name} guard`);
    assert.equal(last.if, undefined, `${name} guard condition`);
    assert.equal(last.run, CLEAN_TREE_GUARD, `${name} guard`);
  }
  // The Darwin jobs select the Apple developer tools and the Electron runtime.
  for (const name of HEAVY_JOBS) {
    const setups = pr.jobs[name].steps.filter(
      (step) => step.uses === "./.github/actions/setup-ci",
    );
    assert.equal(setups.length, 1, `${name} setup`);
    assert.deepEqual(
      setups[0].with,
      name.startsWith("native") ? { native: "true" } : undefined,
      `${name} setup input`,
    );
  }
  // Failure diagnostics for the jobs that write test-scope evidence.
  for (const name of [...PORTABLE_JOBS, "native"]) {
    const print = pr.jobs[name].steps.filter((step) => step.if === "failure()");
    assert.equal(print.length, 1, `${name} failed-scope print`);
    assert.equal(print[0].run, FAILED_SCOPE_PRINT);
  }
  for (const id of CORE_JOBS)
    assert.ok(!commands(pr.jobs[id]).includes("failed-scope"), id);
  const work = (name) => jobCommands(pr.jobs[name], taskfile);
  const runs = (id) =>
    pr.jobs[id].steps
      .filter((step) => step.run && !step.if)
      .map((step) => step.run);
  const split = (id, job, task) => {
    assert.deepEqual(runs(job), [
      IDENTITY_STEP.run,
      `task ${task}`,
      CLEAN_TREE_GUARD,
    ]);
    assert.equal(taskfile.tasks[task].platforms, undefined, `${id} platforms`);
  };
  // Each part has its job and its task.
  for (const [index, number] of PORTABLE_PARTS.entries()) {
    const task = `ci:portable:${number}`;
    split("portable", PORTABLE_JOBS[index], task);
    assert.deepEqual(taskfile.tasks[task].cmds, portableTask(number), task);
  }
  for (const [index, part] of CORE_PARTS.entries()) {
    const task = `test:core:${part}`;
    split("portable_core", CORE_JOBS[index], task);
    assert.deepEqual(taskfile.tasks[task].cmds, [
      `${CORE_GATE} --part=${part}`,
    ]);
  }
  // An aggregate waits for all of its parts and accepts nothing but success.
  for (const [id, jobs] of Object.entries(AGGREGATES)) {
    const aggregate = pr.jobs[id];
    const awaited = ["changes", ...jobs];
    const variables = [
      "CHANGES",
      ...jobs.map((job) => job.slice(id.length + 1).toUpperCase()),
    ];
    assert.deepEqual(aggregate.needs, awaited, `${id} needs`);
    assert.equal(
      aggregate.if,
      "always() && needs.changes.outputs.docs_only != 'true'",
      `${id} if`,
    );
    assert.equal(aggregate.steps.length, 1, `${id} steps`);
    assert.deepEqual(
      Object.keys(aggregate.steps[0]).sort(),
      ["env", "name", "run"],
      `${id} step keys`,
    );
    assert.deepEqual(
      aggregate.steps[0].env,
      Object.fromEntries(
        variables.map((name, index) => [
          name,
          `\${{ needs.${awaited[index]}.result }}`,
        ]),
      ),
    );
    assert.equal(
      aggregate.steps[0].run,
      variables.map((name) => `test "$${name}" = success\n`).join(""),
      `${id} script`,
    );
  }
  assert.deepEqual(
    pr.jobs.native.steps
      .filter((step) => step.run && !step.if)
      .flatMap((step) => step.run.split("\n"))
      .map((line) => line.trim())
      .filter((line) => line && !line.startsWith("#")),
    [
      IDENTITY_STEP.run,
      `${OWNER_GUARD} node tooling/ci-native.mjs`,
      "task test:core:native",
      "task test:witness-inputs",
      "task test:e2e:chatgpt-startup-readiness",
      `${OWNER_GUARD} node tests/e2e/deep-test-ipc-order.e2e.mjs`,
      "git diff --check",
      "status=$(git status --porcelain=v1)",
      'test -z "$status"',
      'test "$(git rev-parse HEAD)" = "$GITHUB_SHA"',
    ],
  );
  assert.ok(
    work("native").some((line) => line.includes("--check-witness-inputs")),
    "witness inputs expand on Darwin",
  );
  // The Mac job tests only what differs by platform; the full core gate keeps
  // its meaning.
  assert.deepEqual(taskfile.tasks["test:core"].cmds, [CORE_GATE]);
  assert.equal(taskfile.tasks["test:core"].platforms, undefined);
  assert.deepEqual(taskfile.tasks["test:core:native"].cmds, [
    "/usr/bin/python3 -I ./scripts/assert-owner-untouched.py -- node tooling/check-core-native.mjs {{.CLI_ARGS}}",
  ]);
  assert.deepEqual(taskfile.tasks["test:core:native"].platforms, ["darwin"]);
  // Task names the split: ci:cloud is its portable part plus the core gate.
  assert.deepEqual(taskfile.tasks["ci:cloud"].cmds, [
    { task: "ci:cloud:portable" },
    { task: "test:core" },
  ]);
  assert.deepEqual(taskfile.tasks["ci:cloud:portable"].cmds, [
    { task: "release:preflight" },
    "/usr/bin/python3 -I ./scripts/assert-owner-untouched.py -- npm run ci:cloud",
    { task: "test:tooling" },
    { task: "vm:test" },
    { task: "scan:secrets" },
  ]);
  assert.equal(pr.jobs.required.if, "always()");
  assert.deepEqual(pr.jobs.required.needs, [
    "changes",
    "checks",
    "portable",
    "portable_core",
    "native",
  ]);
  assert.equal(pr.jobs.required.steps.length, 1);
  // The aggregate step is unconditional and cannot be neutralized.
  assert.deepEqual(
    Object.keys(pr.jobs.required.steps[0]).sort(),
    ["env", "name", "run"],
    "required aggregate step keys",
  );
  assert.deepEqual(pr.jobs.required.steps[0].env, {
    CHANGES: "${{ needs.changes.result }}",
    CHECKS: "${{ needs.checks.result }}",
    DOCS_ONLY: "${{ needs.changes.outputs.docs_only }}",
    PORTABLE: "${{ needs.portable.result }}",
    PORTABLE_CORE: "${{ needs.portable_core.result }}",
    NATIVE: "${{ needs.native.result }}",
  });
}

// The dry unstable build: read-only and unpublished. Like release preparation,
// it never transfers unqualified bytes through Actions artifacts or caches.
export function assertUnstablePolicy(
  unstable,
  taskfile = readWorkflow("Taskfile.yml"),
) {
  assert.deepEqual(Object.keys(unstable.on), ["schedule", "workflow_dispatch"]);
  assert.equal(unstable.on.schedule.length, 1);
  assert.match(unstable.on.schedule[0].cron, /^\d+ \d+ \* \* \*$/u);
  assert.deepEqual(Object.keys(unstable.on.workflow_dispatch.inputs), [
    "force",
  ]);
  assert.equal(unstable.on.workflow_dispatch.inputs.force.type, "boolean");
  assert.equal(unstable.on.workflow_dispatch.inputs.force.default, false);
  assert.deepEqual(unstable.permissions, { contents: "read" });
  assert.equal(unstable.concurrency.group, "unstable-main");
  assert.equal(unstable.concurrency["cancel-in-progress"], false);
  assert.deepEqual(Object.keys(unstable.jobs), ["decide", "build", "warm"]);
  const { decide, build, warm } = unstable.jobs;
  assert.deepEqual(warm, WARM_JOB, "warm definition");
  assert.equal(decide.if, "github.repository == 'legrch/farol'");
  assert.deepEqual(decide.permissions, { contents: "read", actions: "read" });
  assert.equal(build.permissions, undefined);
  assert.equal(build.needs, "decide");
  assert.equal(build.if, "needs.decide.outputs.build == 'true'");
  assert.equal(decide["runs-on"], "ubuntu-24.04");
  assert.equal(build["runs-on"], "macos-26");
  for (const job of [decide, build]) {
    assert.ok(
      Number.isInteger(job["timeout-minutes"]) && job["timeout-minutes"] > 0,
    );
    for (const step of job.steps) {
      if (step.uses === "./.github/actions/setup-ci") continue;
      if (step.uses)
        assert.match(step.uses, /^actions\/[a-z-]+@[a-f0-9]{40}$/u);
      if (step.uses?.startsWith("actions/checkout@")) {
        assert.equal(step.with["fetch-depth"], 0);
        assert.equal(step.with["persist-credentials"], false);
      }
    }
  }
  assert.equal(decide.steps[0].with.ref, "${{ github.sha }}");
  assert.equal(
    build.steps[0].with.ref,
    "${{ needs.decide.outputs.source_sha }}",
  );
  const text = JSON.stringify(unstable);
  assert.doesNotMatch(
    text,
    /secrets\.|pull_request_target|workflow_run|"write"|id-token|attestations|gh release|releases|git push|git tag|actions\/cache|download-artifact|curl|wget|base64/u,
  );
  const decideStep = decide.steps.find((step) => step.id === "decide");
  assert.equal(decideStep.run, "node tooling/unstable-build.mjs decide");
  assert.deepEqual(decideStep.env, {
    GH_TOKEN: "${{ github.token }}",
    UNSTABLE_FORCE: "${{ inputs.force == true }}",
  });
  const commands = build.steps.map((step) => step.run ?? "").join("\n");
  for (const gate of [
    'merge-base --is-ancestor "$SOURCE_SHA" refs/remotes/origin/main',
    "node tooling/release-preflight.mjs",
    "node tooling/ci-go-inputs.mjs",
    "task ci\n",
    "task package -- --go-inputs=",
    "tooling/prepare-release-archive.py",
    "tooling/verify-release-assets.mjs",
  ])
    assert.ok(commands.includes(gate), gate);
  assert.ok(
    commands.indexOf("task ci\n") < commands.indexOf("task package"),
    "source gate before package",
  );
  assert.doesNotMatch(
    text,
    /actions\/(?:upload|download)-artifact|actions\/cache/u,
  );
  assert.deepEqual(Object.keys(build.outputs).sort(), [
    "manifest_sha256",
    "source_sha",
    "version",
  ]);
  assertFullMacGate(
    unstable,
    build,
    {
      run: `start=$(date +%s)
task ci
printf 'source gate (task ci)\\t%s\\n' "$(( $(date +%s) - start ))" >> "$DURATIONS"
`,
      env: { SOURCE_SHA: "${{ needs.decide.outputs.source_sha }}" },
    },
    taskfile,
  );
}

// The on-demand Linux run: development feedback for a pushed branch, never a
// pull request check. Each job that repeats a pull request job is that reviewed
// job without its place in the graph, so the two cannot run different commands;
// the Electron job is reviewed on its own.
// Job id to its choice input, its name and the pull request job it repeats.
const LINUX_JOBS = {
  // The static checks are only in `checks`, so the `portable` scope runs it too.
  linux_dev_checks: {
    scope: "checks",
    also: ["portable"],
    title: "checks",
    source: "checks",
  },
  ...Object.fromEntries(
    PORTABLE_PARTS.map((number) => [
      `linux_dev_portable_${number}`,
      {
        scope: "portable",
        title: `portable ${number}`,
        source: `portable_tests_${number}`,
      },
    ]),
  ),
  ...Object.fromEntries(
    CORE_PARTS.map((part) => [
      `linux_dev_core_${part}`,
      {
        scope: "core",
        title: `core ${part}`,
        source: `portable_core_${part}`,
      },
    ]),
  ),
};

export function assertLinuxPolicy(linux) {
  assert.deepEqual(Object.keys(linux), WORKFLOW_KEYS, "linux workflow keys");
  assert.deepEqual(
    linux.on,
    {
      workflow_dispatch: {
        inputs: {
          scope: {
            description: "Which Linux checks to run",
            required: true,
            type: "choice",
            options: ["all", "portable", "core", "checks", "electron"],
            default: "all",
          },
        },
      },
    },
    "linux trigger",
  );
  assert.deepEqual(linux.permissions, { contents: "read" });
  assert.deepEqual(linux.concurrency, {
    group: "linux-dev-${{ github.ref }}",
    "cancel-in-progress": true,
  });
  assert.deepEqual(
    Object.keys(linux.jobs),
    [...Object.keys(LINUX_JOBS), "linux_dev_electron"],
    "job set",
  );
  assert.deepEqual(
    linux.jobs.linux_dev_electron,
    LINUX_ELECTRON_JOB,
    "linux_dev_electron definition",
  );
  for (const [id, { scope, also = [], title, source }] of Object.entries(
    LINUX_JOBS,
  )) {
    const reviewed = { ...REVIEWED_JOBS[source] };
    delete reviewed.needs;
    assert.deepEqual(
      linux.jobs[id],
      {
        ...reviewed,
        name: `linux-dev ${title}`,
        if: ["all", scope, ...also]
          .map((value) => `inputs.scope == '${value}'`)
          .join(" || "),
      },
      `${id} definition`,
    );
    assert.equal(linux.jobs[id]["runs-on"], "ubuntu-24.04", `${id} runner`);
  }
  assert.doesNotMatch(
    JSON.stringify(linux),
    /secrets\.|pull_request|workflow_run|"write"/u,
  );
}
