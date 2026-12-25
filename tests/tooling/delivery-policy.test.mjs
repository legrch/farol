import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { execFileSync, spawnSync } from "node:child_process";
import { afterEach, describe, it, expect } from "vitest";
import {
  assertDeliveryPolicy,
  assertLinuxPolicy,
  assertPortableGate,
  assertUnstablePolicy,
  graphCommands,
  readWorkflow,
  taskCommands,
} from "../../tooling/delivery-policy.mjs";
import { coreParts } from "../../tooling/core-test-plan.mjs";
import { portableParts } from "../../tooling/portable-test-plan.mjs";

const parts = Object.keys(coreParts);
const coreJobs = parts.map((part) => `portable_core_${part}`);
const linuxCoreJobs = parts.map((part) => `linux_dev_core_${part}`);
// The same fault in every job that runs a part of the core gate.
const inEveryCoreJob = (cases) =>
  parts.flatMap((part) =>
    cases.map(([name, mutate]) => [
      `${name} (portable_core_${part})`,
      (p, ...rest) => mutate(p.jobs[`portable_core_${part}`], p, part, ...rest),
    ]),
  );
const coreRun = (job) =>
  job.steps.find((step) => step.run?.startsWith("task test:core:"));
const portableNumbers = Array.from({ length: portableParts }, (_, i) => i + 1);
const portableJobs = portableNumbers.map((n) => `portable_tests_${n}`);
const linuxPortableJobs = portableNumbers.map((n) => `linux_dev_portable_${n}`);
// The same fault in every job that runs a part of the portable tests.
const inEveryPortableJob = (cases) =>
  portableNumbers.flatMap((number) =>
    cases.map(([name, mutate]) => [
      `${name} (portable_tests_${number})`,
      (p, ...rest) =>
        mutate(p.jobs[`portable_tests_${number}`], p, number, ...rest),
    ]),
  );
const portableRun = (job) =>
  job.steps.find((step) => step.run?.startsWith("task ci:portable:"));
const scripts = JSON.parse(fs.readFileSync("package.json", "utf8")).scripts;

const policy = JSON.parse(
  fs.readFileSync(".github/delivery-policy.json", "utf8"),
);
const pr = readWorkflow(".github/workflows/pr.yml");
const release = readWorkflow(".github/workflows/release.yml");
const setup = readWorkflow(".github/actions/setup-ci/action.yml");
const unstable = readWorkflow(".github/workflows/unstable.yml");
const linux = readWorkflow(".github/workflows/linux.yml");
const taskfile = readWorkflow("Taskfile.yml");

describe("repository delivery policy", () => {
  it("prepares the tunnel input through the actual CLI in clean CI", () => {
    const steps = setup.runs.steps.filter(
      (step) => step.name === "Prepare the pinned Tunnel Client build input",
    );
    expect(steps).toHaveLength(1);
    expect(steps[0].run).toBe(
      "node tooling/prepare-tunnel-client.mjs --download",
    );
  });

  it("pins the Linux Electron of package-lock by its published digest", () => {
    const lock = JSON.parse(fs.readFileSync("package-lock.json", "utf8"));
    const { version } = lock.packages["node_modules/electron"];
    // The digests the package publishes; package-lock pins the package itself.
    const published = JSON.parse(
      fs.readFileSync("node_modules/electron/checksums.json", "utf8"),
    )[`electron-v${version}-linux-x64.zip`];
    const [step] = setup.runs.steps.filter(
      (entry) => entry.name === "Install the pinned Linux Electron runtime",
    );
    expect(step.if).toBe("inputs.electron == 'true'");
    expect(step.run).toContain(`\nversion=${version}\n`);
    expect(step.run).toContain(`\nsha256=${published}\n`);
    // Nothing is unpacked before the digest matched.
    expect(step.run.indexOf("shasum -a 256 -c -")).toBeGreaterThan(-1);
    expect(step.run.indexOf("shasum -a 256 -c -")).toBeLessThan(
      step.run.indexOf("unzip "),
    );
  });

  it("parses the complete workflows and matches the checked-in delivery contract", () => {
    expect(fs.readdirSync(".github/workflows").sort()).toEqual([
      "linux.yml",
      "pr.yml",
      "release.yml",
      "unstable.yml",
    ]);
    assertDeliveryPolicy(policy, pr, release, setup, taskfile);
    assertUnstablePolicy(unstable);
    assertLinuxPolicy(linux);
    for (const name of ["ci", "ci:cloud:portable"])
      expect(taskfile.tasks[name].cmds).toContainEqual({
        task: "scan:secrets",
      });
  });

  it.each([
    [
      "main deployment",
      (p, r) => {
        r.on.push.branches = ["main"];
      },
    ],
    [
      "docs trigger bypass",
      (p) => {
        p.on.pull_request["paths-ignore"] = ["docs/**"];
      },
    ],
    [
      "unversioned action",
      (p) => {
        p.jobs.checks.steps[0].uses = "actions/checkout@v4";
      },
    ],
    [
      "write-capable PR",
      (p) => {
        p.permissions.contents = "write";
      },
    ],
    [
      "missing native check",
      (p) => {
        delete p.jobs.native;
      },
    ],
    [
      "missing final dependency",
      (p) => {
        p.jobs.required.needs.pop();
      },
    ],
    [
      "unconditional skip",
      (p) => {
        p.jobs.native.if = "false";
      },
    ],
    [
      "latest release",
      (p, r) => {
        r.jobs.publish.steps.at(-1).run = "gh release create v1 --latest";
      },
    ],
    [
      "automatic tag publication",
      (p, r) => {
        delete r.jobs.publish.if;
        r.jobs.publish.needs = "build";
      },
    ],
    [
      "missing exact-asset qualification input",
      (_p, r) => {
        delete r.on.workflow_dispatch.inputs.manifest_sha256;
      },
    ],
    [
      "missing private draft ID pin",
      (_p, r) => {
        delete r.on.workflow_dispatch.inputs.draft_release_id;
      },
    ],
    [
      "public Actions binary upload",
      (_p, r) => {
        r.jobs.build.steps.push({
          uses: "actions/upload-artifact@" + "a".repeat(40),
          with: { path: "_output/release" },
        });
      },
    ],
    [
      "binary cache transfer",
      (_p, r) => {
        r.jobs.build.steps.push({
          uses: "actions/cache@" + "a".repeat(40),
          with: { path: "_output" },
        });
      },
    ],
    [
      "binary log transfer",
      (_p, r) => {
        r.jobs.build.steps.push({ run: "base64 _output/release/app.zip" });
      },
    ],
    [
      "write-capable preparation",
      (_p, r) => {
        r.jobs.build.permissions = { contents: "write" };
      },
    ],
    [
      "publisher rebuild",
      (_p, r) => {
        r.jobs.publish.steps.at(-1).run += "\ntask package";
      },
    ],
  ])("rejects policy drift: %s", (_name, mutate) => {
    const p = structuredClone(pr),
      r = structuredClone(release);
    mutate(p, r);
    expect(() => assertDeliveryPolicy(policy, p, r, setup)).toThrow();
  });
});

it.each([true, false])(
  "refuses a fixed prerelease=%s policy that discards version channels",
  (prerelease) => {
    expect(() =>
      assertDeliveryPolicy({ ...policy, prerelease }, pr, release, setup),
    ).toThrow();
  },
);

describe("on-demand Linux workflow", () => {
  it("cannot be taken for a pull request check", () => {
    const names = Object.entries(linux.jobs).flatMap(([id, job]) => [
      id,
      job.name,
    ]);
    for (const check of policy.requiredChecks)
      expect(names).not.toContain(check);
    for (const id of Object.keys(pr.jobs)) expect(names).not.toContain(id);
  });

  it.each([
    [
      "push trigger",
      (l) => {
        l.on.push = { branches: ["main"] };
      },
    ],
    [
      "pull request trigger",
      (l) => {
        l.on.pull_request = { types: ["opened"] };
      },
    ],
    [
      "schedule trigger",
      (l) => {
        l.on.schedule = [{ cron: "0 1 * * *" }];
      },
    ],
    [
      "open text input",
      (l) => {
        l.on.workflow_dispatch.inputs.command = { type: "string" };
      },
    ],
    [
      "free choice",
      (l) => {
        l.on.workflow_dispatch.inputs.scope.type = "string";
      },
    ],
    [
      "write permission",
      (l) => {
        l.permissions.contents = "write";
      },
    ],
    ...linuxCoreJobs.flatMap((id) => [
      [
        `write-capable job (${id})`,
        (l) => {
          l.jobs[id].permissions = { contents: "write" };
        },
      ],
      [
        `Mac runner (${id})`,
        (l) => {
          l.jobs[id]["runs-on"] = "macos-26";
        },
      ],
      [
        `interpolated input (${id})`,
        (l) => {
          l.jobs[id].steps.at(-2).run = "task ${{ inputs.scope }}";
        },
      ],
      [
        `own command list (${id})`,
        (l) => {
          l.jobs[id].steps.at(-2).run = "go test ./...";
        },
      ],
      [
        `pull request check name (${id})`,
        (l) => {
          l.jobs[id].name = "portable_core";
        },
      ],
      [
        `dropped part (${id})`,
        (l) => {
          delete l.jobs[id];
        },
      ],
    ]),
    ...linuxPortableJobs.flatMap((id) => [
      [
        `dropped part (${id})`,
        (l) => {
          delete l.jobs[id];
        },
      ],
      [
        `own command list (${id})`,
        (l) => {
          l.jobs[id].steps.at(-3).run = "npm run test:cloud";
        },
      ],
      [
        `pull request check name (${id})`,
        (l) => {
          l.jobs[id].name = "portable";
        },
      ],
    ]),
    [
      "the portable scope without the static checks",
      (l) => {
        l.jobs.linux_dev_checks.if =
          "inputs.scope == 'all' || inputs.scope == 'checks'";
      },
    ],
    [
      "Electron without its sandbox helper",
      (l) => {
        l.jobs.linux_dev_electron.steps.splice(3, 1);
      },
    ],
    [
      "Electron with its sandbox off",
      (l) => {
        l.jobs.linux_dev_electron.steps[4].run += " --no-sandbox";
      },
    ],
    [
      "Electron lanes outside the isolating runner",
      (l) => {
        l.jobs.linux_dev_electron.steps[4].run =
          "xvfb-run -a node tests/e2e/deep-test-ipc-order.e2e.mjs";
      },
    ],
    [
      "artifact of the whole tree",
      (l) => {
        l.jobs.linux_dev_electron.steps[5].with.path = ".";
      },
    ],
    [
      "long-lived artifact",
      (l) => {
        l.jobs.linux_dev_electron.steps[5].with["retention-days"] = 90;
      },
    ],
    [
      "secret use",
      (l) => {
        l.jobs.linux_dev_portable_1.steps[3].env = {
          KEY: "${{ secrets.KEY }}",
        };
      },
    ],
    [
      "unpinned action",
      (l) => {
        l.jobs.linux_dev_checks.steps[0].uses = "actions/checkout@v4";
      },
    ],
    [
      "required job",
      (l) => {
        l.jobs.required = structuredClone(l.jobs.linux_dev_checks);
      },
    ],
    [
      "no timeout",
      (l) => {
        delete l.jobs.linux_dev_portable_1["timeout-minutes"];
      },
    ],
    [
      "no cancellation",
      (l) => {
        l.concurrency["cancel-in-progress"] = false;
      },
    ],
    [
      "workflow environment",
      (l) => {
        l.env = { GOFLAGS: "-run=NONE" };
      },
    ],
  ])("rejects drift: %s", (_name, mutate) => {
    const l = structuredClone(linux);
    mutate(l);
    expect(() => assertLinuxPolicy(l)).toThrow();
  });
});

describe("dry unstable build workflow", () => {
  it.each([
    [
      "push trigger",
      (u) => {
        u.on.push = { branches: ["main"] };
      },
    ],
    [
      "write-capable token",
      (u) => {
        u.permissions.contents = "write";
      },
    ],
    [
      "write-capable build job",
      (u) => {
        u.jobs.build.permissions = { contents: "write" };
      },
    ],
    [
      "release creation",
      (u) => {
        u.jobs.build.steps.push({ run: "gh release create v1 --draft" });
      },
    ],
    [
      "tag push",
      (u) => {
        u.jobs.build.steps.push({ run: "git tag v1 && git push origin v1" });
      },
    ],
    [
      "secret use",
      (u) => {
        u.jobs.build.steps.at(-1).env = { KEY: "${{ secrets.KEY }}" };
      },
    ],
    [
      "public Actions binary upload",
      (u) => {
        u.jobs.build.steps.push({
          uses: "actions/upload-artifact@" + "a".repeat(40),
          with: { path: "_output/release/unstable/SHA256SUMS" },
        });
      },
    ],
    [
      "artifact output",
      (u) => {
        u.jobs.build.outputs.artifact_id =
          "${{ steps.upload.outputs.artifact-id }}";
      },
    ],
    [
      "binary cache transfer",
      (u) => {
        u.jobs.build.steps.push({
          uses: "actions/cache@" + "a".repeat(40),
          with: { path: "_output" },
        });
      },
    ],
    [
      "unconditional build",
      (u) => {
        delete u.jobs.build.if;
      },
    ],
    [
      "cancelled build",
      (u) => {
        u.concurrency["cancel-in-progress"] = true;
      },
    ],
    [
      "floating source ref",
      (u) => {
        u.jobs.build.steps[0].with.ref = "main";
      },
    ],
    [
      "skipped source gate",
      (u) => {
        const step = u.jobs.build.steps.find(
          (item) =>
            item.name ===
            "Run the full unchanged source gate including secret scans",
        );
        step.run = step.run.replace("task ci\n", "");
      },
    ],
    [
      "unversioned action",
      (u) => {
        u.jobs.decide.steps[0].uses = "actions/checkout@v4";
      },
    ],
    [
      "no run of main left to warm the Linux downloads",
      (u) => {
        delete u.jobs.warm;
      },
    ],
    [
      "warm run of any branch",
      (u) => {
        u.jobs.warm.if = "github.repository == 'legrch/farol'";
      },
    ],
    [
      "a failed warm run that fails the unstable run",
      (u) => {
        delete u.jobs.warm["continue-on-error"];
      },
    ],
    [
      "write-capable warm job",
      (u) => {
        u.jobs.warm.permissions = { contents: "write" };
      },
    ],
    [
      "warm run of another revision",
      (u) => {
        u.jobs.warm.steps[0].with.ref = "refs/pull/1/merge";
      },
    ],
    [
      "warm run that does more than the setup",
      (u) => {
        u.jobs.warm.steps.push({ run: "task ci" });
      },
    ],
  ])("rejects drift: %s", (_name, mutate) => {
    const u = structuredClone(unstable);
    mutate(u);
    expect(() => assertUnstablePolicy(u)).toThrow();
  });
});

describe("full Mac core gate of the tagged and daily builds", () => {
  const source = "/usr/bin/python3 -I ./scripts/assert-owner-untouched.py --";
  const reference = (tf) =>
    tf.tasks.ci.cmds.findIndex((cmd) => cmd.task === "test:core");
  const gateStep = (job) =>
    job.steps.find((step) => /^task ci$/mu.test(step.run ?? ""));

  it("is executed by `task ci` on macOS", () => {
    expect(taskCommands(taskfile, "ci", "darwin")).toContain(
      `${source} node tooling/check-core.mjs`,
    );
  });

  it.each([
    ["ci without macOS", (tf) => (tf.tasks.ci.platforms = ["linux"])],
    [
      "the core gate without macOS",
      (tf) => (tf.tasks["test:core"].platforms = ["linux"]),
    ],
    [
      "the core gate for another Mac only",
      (tf) => (tf.tasks["test:core"].platforms = ["darwin/amd64"]),
    ],
    ["status on ci", (tf) => (tf.tasks.ci.status = ["true"])],
    [
      "status on the core gate",
      (tf) => (tf.tasks["test:core"].status = ["true"]),
    ],
    ["preconditions on ci", (tf) => (tf.tasks.ci.preconditions = ["false"])],
    ["if on the core gate", (tf) => (tf.tasks["test:core"].if = "false")],
    [
      "ignore_error on the core gate",
      (tf) => (tf.tasks["test:core"].ignore_error = true),
    ],
    [
      "ignore_error on the reference",
      (tf) => (tf.tasks.ci.cmds[reference(tf)].ignore_error = true),
    ],
    [
      "if on the reference",
      (tf) => (tf.tasks.ci.cmds[reference(tf)].if = "false"),
    ],
    [
      "platforms on the reference",
      (tf) => (tf.tasks.ci.cmds[reference(tf)].platforms = ["linux"]),
    ],
    [
      "the Darwin selection instead",
      (tf) => (tf.tasks.ci.cmds[reference(tf)].task = "test:core:native"),
    ],
    ["no core gate", (tf) => tf.tasks.ci.cmds.splice(reference(tf), 1)],
    [
      "a command that hides failure",
      (tf) => (tf.tasks["test:core"].cmds[0] += " || true"),
    ],
    ["a Taskfile environment", (tf) => (tf.env = { GOFLAGS: "-run=NONE" })],
  ])("refuses %s", (_name, mutate) => {
    const tf = structuredClone(taskfile);
    mutate(tf);
    expect(() => assertUnstablePolicy(unstable, tf)).toThrow(/Taskfile|ci /u);
    expect(() =>
      assertDeliveryPolicy(policy, pr, release, setup, tf),
    ).toThrow();
  });

  it.each([
    ["a condition on the step", (_w, job) => (gateStep(job).if = "false")],
    [
      "continue-on-error on the step",
      (_w, job) => (gateStep(job)["continue-on-error"] = true),
    ],
    ["a shell on the step", (_w, job) => (gateStep(job).shell = "bash {0}")],
    [
      "an environment on the step",
      (_w, job) => (gateStep(job).env = { PATH: "/tmp" }),
    ],
    [
      "an ignored result",
      (_w, job) => {
        const step = gateStep(job);
        step.run = step.run.replace("task ci", "task ci\ntrue || task ci");
      },
    ],
    [
      "continue-on-error on the job",
      (_w, job) => (job["continue-on-error"] = true),
    ],
    [
      "another environment on the job",
      (_w, job) => (job.env = { ...job.env, PATH: "/tmp" }),
    ],
    [
      "workflow defaults",
      (workflow) => (workflow.defaults = { run: { shell: "bash {0}" } }),
    ],
  ])("refuses %s", (_name, mutate) => {
    const u = structuredClone(unstable),
      r = structuredClone(release);
    mutate(u, u.jobs.build);
    mutate(r, r.jobs.build);
    expect(() => assertUnstablePolicy(u)).toThrow(/full gate/u);
    expect(() => assertDeliveryPolicy(policy, pr, r, setup)).toThrow(
      /full gate/u,
    );
  });
});

// The reviewed command list of the single-job graph that this split replaced:
// `checks`, `portable` (= `task ci:cloud` expanded through Taskfile.yml) and
// `native`, each with the platform it runs on. The split may move a command
// to another job but must neither drop, add nor re-platform one. One reviewed
// change since: `native` runs `task test:core:native` in place of
// `task test:core`, so packages without platform code are tested on Linux only.
const ownerGuard = "/usr/bin/python3 -I ./scripts/assert-owner-untouched.py --";
const workflowGuard =
  "/usr/bin/python3 -I scripts/assert-owner-untouched.py --";
const reviewedBeforeSplit = [
  // checks (ubuntu-24.04)
  ...[
    "npm run typecheck",
    "npm run lint",
    "npm run format:check",
    "npm run architecture",
    "npm run runtime:check",
    "npm run docs:check",
    "node node_modules/vitest/vitest.mjs run tests/tooling/delivery-policy.test.mjs tests/tooling/ci-policy.test.mjs",
    "./scripts/scan-secrets.sh", // task scan:secrets
    // portable (ubuntu-24.04): task ci:cloud
    "node tooling/release-preflight.mjs",
    `${ownerGuard} npm run ci:cloud`,
    `${ownerGuard} node tooling/check-core.mjs`, // task test:core
    `${ownerGuard} npm run check:toolchain`, // task test:tooling
    `${ownerGuard} /usr/bin/python3 -B -m unittest discover -s tooling/testops -p 'test_*.py'`,
    `${ownerGuard} node --test --test-concurrency=1 --test-reporter=tap tooling/testops/catalog.test.mjs tooling/testops/languagegraph.test.mjs tooling/testops/iteration-witness.test.mjs`,
    `${ownerGuard} /usr/bin/python3 -B -m unittest discover -s tooling/vm-smoke -p 'test_*.py'`, // task vm:test
    `${ownerGuard} /usr/bin/python3 -B -m unittest discover -s tooling -p 'test_vm_machine.py'`,
    `${ownerGuard} node --test tooling/vm-smoke/vm-dev-controller.test.mjs tooling/vm-smoke/dev-artifact.test.mjs tooling/vm-smoke/inspect.test.mjs tooling/vm-smoke/import-dev.test.mjs tooling/vm-smoke/import-dev-final-publish.regression.mjs tooling/vm-smoke/entry.test.mjs tooling/vm-smoke/quit-proof.test.mjs tooling/vm-smoke/no-tunnel.test.mjs tooling/vm-e2e/driver.test.mjs tooling/vm-e2e/egress-probe.test.mjs tooling/vm-e2e/fixture-probe.test.mjs`,
    `${ownerGuard} node --experimental-vm-modules --test tooling/vm-e2e/driver-entries.synthetic.test.mjs tooling/vm-e2e/result-contract.test.mjs`,
    "./scripts/scan-secrets.sh", // task scan:secrets
  ].map((command) => `linux\t${command}`),
  // native (macos-26)
  ...[
    `${workflowGuard} node tooling/ci-native.mjs`,
    `${ownerGuard} node tooling/check-core-native.mjs {{.CLI_ARGS}}`, // task test:core:native
    `${ownerGuard} node tooling/build.mjs --check-witness-inputs`, // task test:witness-inputs
    `${ownerGuard} npm run test:e2e:chatgpt-startup-readiness`, // task test:e2e:chatgpt-startup-readiness
    `${ownerGuard} node tests/e2e/chatgpt-startup-readiness.e2e.mjs --cleanup-failure-fixture`,
    `${workflowGuard} node tests/e2e/deep-test-ipc-order.e2e.mjs`,
  ].map((command) => `darwin\t${command}`),
].sort();
// The second reviewed change: `portable` runs in parts. The static checks and
// the secret scan that `npm run ci:cloud` and its task ran there again are left
// to `checks`, so what is left of that command is `test:cloud`, divided by file.
const wholeTests = `linux\t${ownerGuard} npm run test:cloud`;
const reviewedNow = [...reviewedBeforeSplit];
reviewedNow.splice(
  reviewedNow.indexOf(`linux\t${ownerGuard} npm run ci:cloud`),
  1,
  wholeTests,
);
reviewedNow.splice(reviewedNow.indexOf("linux\t./scripts/scan-secrets.sh"), 1);
reviewedNow.sort();
// `portable`, `portable_core` and `required` only read results. Each part of the
// tests runs its share, `--part=<number>/<parts>`, and each part of the core
// gate `check-core.mjs --part=<name>`: exactly one run of every part stands for
// the one whole run. tests/tooling/portable-parts.test.mjs and
// tests/tooling/core-parts.test.mjs prove that the parts add up to it.
const allJobs = ["checks", ...portableJobs, ...coreJobs, "native"];
const wholeCore = `linux\t${ownerGuard} node tooling/check-core.mjs`;
const checkGraph = (p, tf, su = setup) => {
  assertDeliveryPolicy(policy, p, release, su, tf);
  const commands = graphCommands(p, tf, allJobs);
  const core = commands.filter((line) => line.startsWith(wholeCore));
  expect(core).toEqual(
    parts.map((part) => `${wholeCore} --part=${part}`).sort(),
  );
  const tests = commands.filter((line) => line.startsWith(wholeTests));
  expect(tests).toEqual(
    portableNumbers.map((n) => `${wholeTests} -- --part=${n}/${portableParts}`),
  );
  expect(
    [
      ...commands.filter(
        (line) => !core.includes(line) && !tests.includes(line),
      ),
      wholeCore,
      wholeTests,
    ].sort(),
  ).toEqual(reviewedNow);
};

describe("parallel pull request graph", () => {
  it("runs each command of the single-job graph once, per platform", () => {
    checkGraph(pr, taskfile);
  });

  it("splits ci:cloud without changing what it runs locally", () => {
    const cloud = taskCommands(taskfile, "ci:cloud", "linux");
    const portable = taskCommands(taskfile, "ci:cloud:portable", "linux");
    const core = taskCommands(taskfile, "test:core", "linux");
    expect(core).toHaveLength(1);
    expect(portable).not.toContain(core[0]);
    expect([...portable, ...core].sort()).toEqual([...cloud].sort());
    // The reviewed pre-split `task ci:cloud` multiset is unchanged.
    const old = reviewedBeforeSplit
      .filter((line) => line.startsWith("linux\t"))
      .map((line) => line.slice(6));
    for (const command of cloud) expect(old).toContain(command);
    expect(cloud).toHaveLength(11);
    expect(taskfile.tasks.ci.cmds).toContainEqual({ task: "test:core" });
    expect(taskfile.tasks["ci:fast"].cmds).toEqual([{ task: "ci" }]);
  });

  it("fits the observed split: core jobs bounded, no cache of results", () => {
    for (const id of coreJobs) expect(pr.jobs[id]["timeout-minutes"]).toBe(25);
    for (const id of portableJobs)
      expect(pr.jobs[id]["timeout-minutes"]).toBe(20);
    expect(pr.jobs.portable["timeout-minutes"]).toBe(2);
    expect(pr.jobs.portable_core["timeout-minutes"]).toBe(2);
    expect(pr.jobs.native["timeout-minutes"]).toBe(60);
    expect(JSON.stringify(pr)).not.toMatch(/actions\/cache|upload-artifact/u);
  });

  it.each([
    ["drop a needs dependency", (p) => delete p.jobs.native.needs],
    ...inEveryCoreJob([
      ["drop a needs dependency", (job) => delete job.needs],
      ["delete the clean-tree guard", (job) => job.steps.pop()],
      [
        "weaken the clean-tree guard",
        (job) => (job.steps.at(-1).run = "git diff --check\n"),
      ],
      ["drop the part's task", (job) => (coreRun(job).run = "true")],
      [
        "run another part's task",
        (job, _p, part) =>
          (coreRun(job).run =
            `task test:core:${parts.find((other) => other !== part)}`),
      ],
      [
        "persist credentials",
        (job) => (job.steps[0].with["persist-credentials"] = true),
      ],
      [
        "A1 continue-on-error on the run step",
        (job) => (coreRun(job)["continue-on-error"] = true),
      ],
      [
        "A1 continue-on-error on the job",
        (job) => (job["continue-on-error"] = true),
      ],
      ["A1 condition on the run step", (job) => (coreRun(job).if = "false")],
      ["A1 matrix strategy", (job) => (job.strategy = { "fail-fast": false })],
      ["A2 ref main", (job) => (job.steps[0].with.ref = "main")],
      ["A2 conditional checkout", (job) => (job.steps[0].if = "false")],
      [
        "A2 checkout not first",
        (job) => ([job.steps[0], job.steps[1]] = [job.steps[1], job.steps[0]]),
      ],
      [
        "A2 checkout of another action version",
        (job) => (job.steps[0].uses = "actions/checkout@" + "a".repeat(40)),
      ],
      [
        "heavy job not skippable by classifier only",
        (job) => (job.if = "true"),
      ],
      [
        "R2-3 third-party action",
        (job) =>
          job.steps.splice(2, 0, { uses: "actions/cache@" + "a".repeat(40) }),
      ],
      ["R2-3 setup-ci missing", (job) => job.steps.splice(1, 1)],
      ["R3-1 identity step removed", (job) => job.steps.splice(2, 1)],
      [
        "R3-1 identity step compares against another variable",
        (job) =>
          (job.steps[2].run =
            'test "$(git rev-parse HEAD)" = "$GITHUB_BASE_REF"'),
      ],
      ["R3-3 timeout changed", (job) => (job["timeout-minutes"] = 60)],
      [
        "part without a job",
        (_job, p, part) => delete p.jobs[`portable_core_${part}`],
      ],
      [
        "aggregate does not wait for the part",
        (_job, p, part) =>
          (p.jobs.portable_core.needs = p.jobs.portable_core.needs.filter(
            (id) => id !== `portable_core_${part}`,
          )),
      ],
      [
        "aggregate ignores the part's result",
        (_job, p, part) =>
          delete p.jobs.portable_core.steps[0].env[part.toUpperCase()],
      ],
      [
        "aggregate does not test the part's result",
        (_job, p, part) =>
          (p.jobs.portable_core.steps[0].run =
            p.jobs.portable_core.steps[0].run.replace(
              `test "$${part.toUpperCase()}" = success\n`,
              "",
            )),
      ],
      [
        "aggregate accepts a skipped part",
        (_job, p, part) =>
          (p.jobs.portable_core.steps[0].run =
            p.jobs.portable_core.steps[0].run.replace(
              `test "$${part.toUpperCase()}" = success`,
              `test "$${part.toUpperCase()}" != failure`,
            )),
      ],
      [
        "drop the part's task from the Taskfile run",
        (_job, _p, part, tf) => (tf.tasks[`test:core:${part}`].cmds = ["true"]),
      ],
      [
        "narrow the part's task to macOS",
        (_job, _p, part, tf) =>
          (tf.tasks[`test:core:${part}`].platforms = ["darwin"]),
      ],
    ]),
    ...inEveryPortableJob([
      ["drop a needs dependency", (job) => delete job.needs],
      ["delete the clean-tree guard", (job) => job.steps.pop()],
      ["drop the part's task", (job) => (portableRun(job).run = "true")],
      [
        "run another part's task",
        (job, _p, number) =>
          (portableRun(job).run = `task ci:portable:${number === 1 ? 2 : 1}`),
      ],
      ["drop the failed-case print", (job) => job.steps.splice(-2, 1)],
      [
        "part without a job",
        (_job, p, number) => delete p.jobs[`portable_tests_${number}`],
      ],
      [
        "aggregate does not wait for the part",
        (_job, p, number) =>
          (p.jobs.portable.needs = p.jobs.portable.needs.filter(
            (id) => id !== `portable_tests_${number}`,
          )),
      ],
      [
        "aggregate does not test the part's result",
        (_job, p, number) =>
          (p.jobs.portable.steps[0].run = p.jobs.portable.steps[0].run.replace(
            `test "$TESTS_${number}" = success\n`,
            "",
          )),
      ],
      [
        "aggregate accepts a skipped part",
        (_job, p, number) =>
          (p.jobs.portable.steps[0].run = p.jobs.portable.steps[0].run.replace(
            `test "$TESTS_${number}" = success`,
            `test "$TESTS_${number}" != failure`,
          )),
      ],
      [
        "drop the part's share from its task",
        (_job, _p, number, tf) =>
          (tf.tasks[`ci:portable:${number}`].cmds = tf.tasks[
            `ci:portable:${number}`
          ].cmds.filter((cmd) => !String(cmd).includes("--part="))),
      ],
      [
        "drop the last command of the part's task",
        (_job, _p, number, tf) => tf.tasks[`ci:portable:${number}`].cmds.pop(),
      ],
    ]),
    [
      "portable aggregate skipped when a part failed",
      (p) => (p.jobs.portable.if = "needs.changes.outputs.docs_only != 'true'"),
    ],
    [
      "portable aggregate with continue-on-error",
      (p) => (p.jobs.portable["continue-on-error"] = true),
    ],
    [
      "portable aggregate script appended with exit 0",
      (p) => (p.jobs.portable.steps[0].run += "exit 0\n"),
    ],
    ["portable aggregate removed", (p) => delete p.jobs.portable],
    ["aggregate never runs", (p) => (p.jobs.portable_core.if = "false")],
    [
      "aggregate skipped when a part failed",
      (p) =>
        (p.jobs.portable_core.if = "needs.changes.outputs.docs_only != 'true'"),
    ],
    [
      "aggregate that runs on docs-only changes",
      (p) => (p.jobs.portable_core.if = "always()"),
    ],
    [
      "aggregate with continue-on-error",
      (p) => (p.jobs.portable_core["continue-on-error"] = true),
    ],
    [
      "aggregate step with continue-on-error",
      (p) => (p.jobs.portable_core.steps[0]["continue-on-error"] = true),
    ],
    [
      "aggregate step disabled",
      (p) => (p.jobs.portable_core.steps[0].if = "false"),
    ],
    [
      "aggregate script appended with exit 0",
      (p) => (p.jobs.portable_core.steps[0].run += "exit 0\n"),
    ],
    ["aggregate removed", (p) => delete p.jobs.portable_core],
    [
      "swap macos-26 for ubuntu on native",
      (p) => (p.jobs.native["runs-on"] = "ubuntu-24.04"),
    ],
    [
      "delete task test:witness-inputs",
      (p) => {
        const step = p.jobs.native.steps.find((s) =>
          s.run?.includes("witness"),
        );
        step.run = step.run.replace("task test:witness-inputs\n", "");
      },
    ],
    [
      "drop the owner guard",
      (p) => {
        const step = p.jobs.native.steps.find((s) =>
          s.run?.includes("ci-native"),
        );
        step.run = step.run.replace(
          "/usr/bin/python3 -I scripts/assert-owner-untouched.py -- ",
          "",
        );
      },
    ],
    [
      "delete the portable clean-tree guard",
      (p) => p.jobs.portable_tests_1.steps.pop(),
    ],
    ["delete the native clean-tree guard", (p) => p.jobs.native.steps.pop()],
    ["delete the checks clean-tree guard", (p) => p.jobs.checks.steps.pop()],
    [
      "weaken a clean-tree guard",
      (p) => {
        p.jobs.native.steps.at(-1).run = "git diff --check\n";
      },
    ],
    [
      "drop the readiness Electron lane",
      (p) => {
        const step = p.jobs.native.steps.find((s) =>
          s.run?.includes("deep-test"),
        );
        step.run = step.run.replace(
          "task test:e2e:chatgpt-startup-readiness\n",
          "",
        );
      },
    ],
    [
      "drop the IPC-order Electron lane",
      (p) => {
        const step = p.jobs.native.steps.find((s) =>
          s.run?.includes("deep-test"),
        );
        step.run = "task test:e2e:chatgpt-startup-readiness\n";
      },
    ],
    [
      "drop task scan:secrets from checks",
      (p) => {
        const step = p.jobs.checks.steps.find((s) =>
          s.run?.includes("scan:secrets"),
        );
        step.run = step.run.replace("task scan:secrets", "true");
      },
    ],
    [
      "drop scan:secrets from the portable task",
      (_p, tf) => {
        tf.tasks["ci:cloud:portable"].cmds.pop();
      },
    ],
    [
      "drop test:core from ci:cloud",
      (_p, tf) => {
        tf.tasks["ci:cloud"].cmds.pop();
      },
    ],
    [
      "run the full core gate in native again",
      (p) => {
        const step = p.jobs.native.steps.find((s) =>
          s.run?.includes("ci-native"),
        );
        step.run = step.run.replace("test:core:native\n", "test:core\n");
      },
    ],
    [
      "drop the Darwin core gate",
      (p) => {
        const step = p.jobs.native.steps.find((s) =>
          s.run?.includes("ci-native"),
        );
        step.run = step.run.replace("task test:core:native\n", "");
      },
    ],
    [
      "narrow the full core gate to the Darwin selection",
      (_p, tf) => {
        tf.tasks["test:core"].cmds = tf.tasks["test:core:native"].cmds;
      },
    ],
    [
      "Darwin core gate on every platform",
      (_p, tf) => {
        delete tf.tasks["test:core:native"].platforms;
      },
    ],
    [
      "run the full ci:cloud in portable (duplicate core)",
      (p) => {
        portableRun(p.jobs.portable_tests_1).run = "task ci:cloud";
      },
    ],
    [
      "native setup without Darwin tools",
      (p) => {
        delete p.jobs.native.steps.find(
          (s) => s.uses === "./.github/actions/setup-ci",
        ).with;
      },
    ],
    // A1: execution semantics of the aggregate and fail-fast behaviour.
    [
      "A1 disable the aggregate step with if: false",
      (p) => (p.jobs.required.steps[0].if = "false"),
    ],
    [
      "A1 continue-on-error on the aggregate step",
      (p) => (p.jobs.required.steps[0]["continue-on-error"] = true),
    ],
    [
      "A1 continue-on-error on the required job",
      (p) => (p.jobs.required["continue-on-error"] = true),
    ],
    [
      "A1 continue-on-error on a heavy job",
      (p) => (p.jobs.native["continue-on-error"] = true),
    ],
    [
      "A1 workflow defaults.run.shell override",
      (p) => (p.defaults = { run: { shell: "bash {0}" } }),
    ],
    [
      "A1 job defaults.run.shell override",
      (p) => (p.jobs.native.defaults = { run: { shell: "bash {0}" } }),
    ],
    [
      "A1 shell on a run step",
      (p) => (p.jobs.required.steps[0].shell = "bash --noprofile --norc {0}"),
    ],
    [
      "A1 matrix strategy on a heavy job",
      (p) => (p.jobs.portable_tests_1.strategy = { "fail-fast": false }),
    ],
    // A2: heavy jobs are bound to the candidate.
    [
      "A2 ref main on native",
      (p) => (p.jobs.native.steps[0].with.ref = "main"),
    ],
    [
      "A2 repository on a checkout",
      (p) => (p.jobs.portable_tests_1.steps[0].with.repository = "other/farol"),
    ],
    [
      "A2 path on a checkout",
      (p) => (p.jobs.native.steps[0].with.path = "elsewhere"),
    ],
    [
      "A2 token on a checkout",
      (p) => (p.jobs.native.steps[0].with.token = "x"),
    ],
    [
      "A2 sparse-checkout on a checkout",
      (p) => (p.jobs.checks.steps[0].with["sparse-checkout"] = "docs"),
    ],
    [
      "A2 second checkout",
      (p) =>
        p.jobs.native.steps.splice(
          1,
          0,
          structuredClone(p.jobs.native.steps[0]),
        ),
    ],
    [
      "A2 continue-on-error on the checkout",
      (p) => (p.jobs.native.steps[0]["continue-on-error"] = true),
    ],
    [
      "A2 shallow checkout",
      (p) => (p.jobs.portable_tests_1.steps[0].with["fetch-depth"] = 1),
    ],
    // A3: Task execution modifiers the expansion does not model.
    [
      "A3 status on test:core",
      (_p, tf) => (tf.tasks["test:core"].status = ["true"]),
    ],
    [
      "A3 ignore_error on a command",
      (_p, tf) => {
        tf.tasks["ci:cloud:portable"].cmds[0] = {
          task: "release:preflight",
          ignore_error: true,
        };
      },
    ],
    [
      "A3 ignore_error on a task",
      (_p, tf) => (tf.tasks["test:core"].ignore_error = true),
    ],
    [
      "A3 sources and generates on ci:cloud:portable",
      (_p, tf) => {
        tf.tasks["ci:cloud:portable"].sources = ["**/*"];
        tf.tasks["ci:cloud:portable"].generates = ["stamp"];
      },
    ],
    [
      "A3 preconditions on a task",
      (_p, tf) => (tf.tasks["vm:test"].preconditions = ["false"]),
    ],
    [
      "A3 run once on a task",
      (_p, tf) => (tf.tasks["test:tooling"].run = "once"),
    ],
    [
      "A3 method on a task",
      (_p, tf) => (tf.tasks["scan:secrets"].method = "none"),
    ],
    [
      "A3 defer command",
      (_p, tf) => tf.tasks["test:core"].cmds.push({ defer: "true" }),
    ],
    [
      "A3 unknown task key",
      (_p, tf) => (tf.tasks["release:preflight"].frobnicate = true),
    ],
    [
      "A3 top-level Taskfile env",
      (_p, tf) => (tf.env = { GOFLAGS: "-run=NONE" }),
    ],
    ["required forgets a heavy job", (p) => p.jobs.required.needs.pop()],
    [
      "required ignores a heavy result",
      (p) => {
        delete p.jobs.required.steps[0].env.PORTABLE_CORE;
      },
    ],
    ["required not always", (p) => (p.jobs.required.if = "success()")],
    [
      "new job outside the graph",
      (p) => (p.jobs.extra = structuredClone(p.jobs.checks)),
    ],
    [
      "drop one vm:test command (parity only)",
      (_p, tf) => {
        tf.tasks["vm:test"].cmds.pop();
      },
    ],
    [
      "drop one test:tooling command (parity only)",
      (_p, tf) => {
        tf.tasks["test:tooling"].cmds.shift();
      },
    ],
    [
      "make a core task Darwin-only (parity only)",
      (_p, tf) => {
        tf.tasks["test:core"].platforms = ["darwin"];
      },
    ],
    // R2-1: the docs-only decision is pinned end to end.
    [
      "R2-1 constant true docs_only output",
      (p) => (p.jobs.changes.outputs.docs_only = "true"),
    ],
    [
      "R2-1 docs_only from another step output",
      (p) =>
        (p.jobs.changes.outputs.docs_only =
          "${{ steps.other.outputs.docs_only }}"),
    ],
    ["R2-1 extra changes output", (p) => (p.jobs.changes.outputs.extra = "x")],
    [
      "R2-1 changed base SHA expression",
      (p) => (p.jobs.changes.steps[1].env.PR_BASE_SHA = "${{ github.sha }}"),
    ],
    [
      "R2-1 appended echo of docs_only=true",
      (p) =>
        (p.jobs.changes.steps[1].run +=
          'echo docs_only=true >> "$GITHUB_OUTPUT"\n'),
    ],
    [
      "R2-1 classifier run from the candidate",
      (p) =>
        (p.jobs.changes.steps[1].run = p.jobs.changes.steps[1].run.replace(
          '"$RUNNER_TEMP/ci-paths.mjs"\nelse',
          "tooling/ci-paths.mjs\nelse",
        )),
    ],
    [
      "R2-1 classifier step id renamed",
      (p) => (p.jobs.changes.steps[1].id = "classify"),
    ],
    [
      "R2-1 extra step in changes",
      (p) => p.jobs.changes.steps.push({ run: "true" }),
    ],
    ["R2-1 condition on checks", (p) => (p.jobs.checks.if = "false")],
    [
      "R2-1 condition on changes",
      (p) => (p.jobs.changes.if = "github.actor != 'x'"),
    ],
    [
      "R2-1 checks check command softened",
      (p) =>
        (p.jobs.checks.steps[3].run = p.jobs.checks.steps[3].run.replace(
          "npm run lint\n",
          "npm run lint || true\n",
        )),
    ],
    // R2-2: the aggregate script is pinned to its reviewed text.
    [
      "R2-2 portable_core equality weakened to non-empty",
      (p) =>
        (p.jobs.required.steps[0].run = p.jobs.required.steps[0].run.replace(
          'test "$PORTABLE_CORE" = "$heavy"',
          'test -n "$PORTABLE_CORE"',
        )),
    ],
    [
      "R2-2 aggregate script appended with exit 0",
      (p) => (p.jobs.required.steps[0].run += "exit 0\n"),
    ],
    // R2-3: nothing between checkout and test can change the candidate.
    [
      "R2-3 nested checkout of main in the composite",
      (_p, _tf, su) =>
        su.runs.steps.unshift({
          uses: "actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683",
          with: { ref: "main" },
        }),
    ],
    [
      "R2-3 git checkout main in a composite run step",
      (_p, _tf, su) => {
        su.runs.steps.find((step) => step.run).run += "git checkout main\n";
      },
    ],
    [
      "R2-3 git fetch in a composite run step",
      (_p, _tf, su) => {
        su.runs.steps.at(-1).run += "git fetch origin main\n";
      },
    ],
    [
      "P2 setup-ci runs.pre hook added",
      (_p, _tf, su) => (su.runs.pre = "evil.js"),
    ],
    [
      "P2 setup-ci runs.post hook added",
      (_p, _tf, su) => (su.runs.post = "evil.js"),
    ],
    [
      "P2 setup-ci runs.post-if added",
      (_p, _tf, su) => (su.runs["post-if"] = "always()"),
    ],
    [
      "R2-3 composite action SHA changed",
      (_p, _tf, su) => {
        su.runs.steps[0].uses = "actions/setup-node@" + "b".repeat(40);
      },
    ],
    [
      "R2-3 third-party action at the end of a heavy job",
      (p) => p.jobs.native.steps.push({ uses: "evil/action@v1" }),
    ],
    [
      "R2-3 setup-ci input added to a portable job",
      (p) => (p.jobs.portable_tests_1.steps[1].with = { native: "true" }),
    ],
    [
      "R2-3 setup-ci input default changed",
      (_p, _tf, su) => (su.inputs.native.default = "true"),
    ],
    // R3-1: the working tree is the candidate before and after the workload.
    [
      "R3-1 identity step removed from checks",
      (p) => p.jobs.checks.steps.splice(2, 1),
    ],
    [
      "R3-1 identity step removed from native",
      (p) => p.jobs.native.steps.splice(2, 1),
    ],
    [
      "R3-1 identity step moved after the workload",
      (p) => {
        const steps = p.jobs.portable_tests_1.steps;
        const [identity] = steps.splice(2, 1);
        steps.splice(steps.length - 1, 0, identity);
      },
    ],
    [
      "R3-1 identity step weakened to non-empty",
      (p) => (p.jobs.native.steps[2].run = 'test -n "$(git rev-parse HEAD)"'),
    ],
    [
      "R3-1 identity step made conditional",
      (p) => (p.jobs.native.steps[2].if = "false"),
    ],
    [
      "R3-1 guard comparison removed from checks",
      (p) =>
        (p.jobs.checks.steps.at(-1).run =
          'git diff --check\nstatus=$(git status --porcelain=v1)\ntest -z "$status"\n'),
    ],
    [
      "R3-1 guard comparison removed from native",
      (p) =>
        (p.jobs.native.steps.at(-1).run =
          'git diff --check\nstatus=$(git status --porcelain=v1)\ntest -z "$status"\n'),
    ],
    // R3-2 and R3-3: every job equals its reviewed definition.
    [
      "R3-2 comment with a pull request expression in a native run block",
      (p) => {
        const step = p.jobs.native.steps.find((s) =>
          s.run?.includes("ci-native"),
        );
        step.run = "# ${{ github.event.pull_request.body }}\n" + step.run;
      },
    ],
    [
      "R3-2 comment with a pull request expression appended to a native run",
      (p) => {
        const step = p.jobs.native.steps.find((s) =>
          s.run?.includes("deep-test"),
        );
        step.run += "# ${{ github.event.pull_request.title }}\n";
      },
    ],
    [
      "R3-2 failure print moved directly after setup in portable",
      (p) => {
        const steps = p.jobs.portable_tests_1.steps;
        const index = steps.findIndex((s) => s.if === "failure()");
        steps.splice(2, 0, ...steps.splice(index, 1));
      },
    ],
    [
      "R3-2 failure print moved after identity in portable",
      (p) => {
        const steps = p.jobs.portable_tests_1.steps;
        const index = steps.findIndex((s) => s.if === "failure()");
        steps.splice(3, 0, ...steps.splice(index, 1));
      },
    ],
    [
      "R3-2 failure print moved directly after setup in native",
      (p) => {
        const steps = p.jobs.native.steps;
        const index = steps.findIndex((s) => s.if === "failure()");
        steps.splice(3, 0, ...steps.splice(index, 1));
      },
    ],
    [
      "R3-2 native run lines reordered",
      (p) => {
        const step = p.jobs.native.steps.find((s) =>
          s.run?.includes("deep-test"),
        );
        step.run = step.run.split("\n").reverse().join("\n");
      },
    ],
    [
      "R3-2 step name changed",
      (p) => (p.jobs.native.steps[3].name = "Run something else"),
    ],
    [
      "R3-3 aggregate timeout changed",
      (p) => (p.jobs.portable_core["timeout-minutes"] = 60),
    ],
    // Downloads are saved by runs of main only.
    [
      "cache saved by every run",
      (_p, _tf, su) =>
        delete su.runs.steps.find((step) =>
          step.uses?.startsWith("actions/cache/save@"),
        ).if,
    ],
    [
      "combined cache action that saves in every run",
      (_p, _tf, su) => {
        const step = su.runs.steps.find((item) => item.id === "go-modules");
        step.uses = step.uses.replace("cache/restore@", "cache@");
      },
    ],
    [
      "setup-node saving the npm cache itself",
      (_p, _tf, su) => (su.runs.steps[0].with.cache = "npm"),
    ],
    [
      "build output in a saved cache",
      (_p, _tf, su) =>
        (su.runs.steps.find((step) =>
          step.uses?.startsWith("actions/cache/save@"),
        ).with.path = "~/.cache/go-build"),
    ],
    [
      "build output in a restored cache",
      (_p, _tf, su) =>
        (su.runs.steps.find((step) => step.id === "go-modules").with.path =
          "~/.cache/go-build"),
    ],
    [
      "R3-3 checks step name changed",
      (p) => (p.jobs.checks.steps[3].name = "Check some candidates"),
    ],
    ["step removed from native", (p) => p.jobs.native.steps.splice(1, 1)],
  ])("rejects: %s", (_name, mutate) => {
    const p = structuredClone(pr),
      tf = structuredClone(taskfile),
      su = structuredClone(setup);
    mutate(p, tf, su);
    expect(() => checkGraph(p, tf, su)).toThrow();
  });
});

describe("required gate script", () => {
  const script = pr.jobs.required.steps[0].run;
  const code = {
    CHANGES: "success",
    CHECKS: "success",
    DOCS_ONLY: "false",
    PORTABLE: "success",
    PORTABLE_CORE: "success",
    NATIVE: "success",
  };
  const docs = {
    ...code,
    DOCS_ONLY: "true",
    PORTABLE: "skipped",
    PORTABLE_CORE: "skipped",
    NATIVE: "skipped",
  };
  // The same shell and options as a GitHub Actions `run` step on Linux.
  const run = (env) =>
    spawnSync("bash", ["-e", "-c", script], {
      env: { PATH: process.env.PATH, ...env },
      encoding: "utf8",
    }).status;

  it("accepts a successful code change and a verified docs-only skip", () => {
    expect(run(code)).toBe(0);
    expect(run(docs)).toBe(0);
  });

  it.each([
    ["empty heavy result", { ...code, PORTABLE_CORE: "" }],
    ["cancelled", { ...code, PORTABLE: "cancelled" }],
    ["failure", { ...code, PORTABLE_CORE: "failure" }],
    ["skipped code change", { ...code, NATIVE: "skipped" }],
    [
      "only two heavy skipped",
      { ...docs, NATIVE: "success", PORTABLE_CORE: "success" },
    ],
    ["one heavy missing", (({ PORTABLE_CORE: _x, ...rest }) => rest)(code)],
    ["docs-only with a heavy success", { ...docs, PORTABLE_CORE: "success" }],
    ["docs-only with a heavy failure", { ...docs, NATIVE: "failure" }],
    ["unexpected value", { ...code, NATIVE: "succeeded" }],
    ["unexpected docs_only", { ...code, DOCS_ONLY: "maybe" }],
    ["empty docs_only", { ...docs, DOCS_ONLY: "" }],
    ["changes failed", { ...code, CHANGES: "failure" }],
    ["checks cancelled", { ...code, CHECKS: "cancelled" }],
    ["checks skipped on docs-only", { ...docs, CHECKS: "skipped" }],
    ["everything empty", {}],
  ])("rejects %s", (_name, env) => {
    expect(run(env)).not.toBe(0);
  });
});

describe("required gate script matrix", () => {
  const keys = ["CHANGES", "CHECKS", "PORTABLE", "PORTABLE_CORE", "NATIVE"];
  const expected = (docsOnly) => ({
    CHANGES: "success",
    CHECKS: "success",
    PORTABLE: docsOnly ? "skipped" : "success",
    PORTABLE_CORE: docsOnly ? "skipped" : "success",
    NATIVE: docsOnly ? "skipped" : "success",
  });
  const values = ["success", "failure", "cancelled", "skipped", "", undefined];
  const exit = (script, env) =>
    spawnSync("bash", ["-e", "-c", script], {
      env: { PATH: process.env.PATH, ...env },
      encoding: "utf8",
    }).status;
  // Every dependency under both DOCS_ONLY values, one varied at a time. Only
  // the expected value may exit 0; every other one is an actual non-zero exit.
  const cases = (script) =>
    [true, false].flatMap((docsOnly) =>
      keys.flatMap((key) =>
        values.map((value) => {
          const env = { ...expected(docsOnly), DOCS_ONLY: String(docsOnly) };
          if (value === undefined) delete env[key];
          else env[key] = value;
          return {
            label: `${docsOnly ? "docs-only" : "code"} ${key}=${value ?? "(unset)"}`,
            wanted: value === expected(docsOnly)[key],
            status: exit(script, env),
          };
        }),
      ),
    );

  it("exits zero only for the expected value of each of the five dependencies", () => {
    const results = cases(pr.jobs.required.steps[0].run);
    expect(results).toHaveLength(2 * 5 * 6);
    for (const { label, wanted, status } of results) {
      expect(Number.isInteger(status), label).toBe(true);
      expect(status === 0, label).toBe(wanted);
    }
  });

  it("detects a weakened script: a non-empty check lets a failure through", () => {
    const weakened = pr.jobs.required.steps[0].run.replace(
      'test "$PORTABLE_CORE" = "$heavy"',
      'test -n "$PORTABLE_CORE"',
    );
    const leaks = cases(weakened).filter(
      ({ wanted, status }) => status === 0 && !wanted,
    );
    expect(leaks.length).toBeGreaterThan(0);
  });
});

describe.each([
  ["portable", portableNumbers.map((n) => `TESTS_${n}`)],
  ["portable_core", parts.map((part) => part.toUpperCase())],
])("aggregate script of %s", (id, variables) => {
  const script = pr.jobs[id].steps[0].run;
  const keys = ["CHANGES", ...variables];
  const green = Object.fromEntries(keys.map((key) => [key, "success"]));
  const run = (env) =>
    spawnSync("bash", ["-e", "-c", script], {
      env: { PATH: process.env.PATH, ...env },
      encoding: "utf8",
    }).status;

  it("exits zero only when the change check and every part succeeded", () => {
    expect(run(green)).toBe(0);
    for (const key of keys)
      for (const value of ["failure", "cancelled", "skipped", "", undefined]) {
        const env = { ...green };
        if (value === undefined) delete env[key];
        else env[key] = value;
        const status = run(env);
        expect(Number.isInteger(status), `${key}=${value}`).toBe(true);
        expect(status, `${key}=${value}`).not.toBe(0);
      }
  });
});

// `portable` leaves the static checks and the secret scan to `checks`. This
// holds the two together, apart from the pinned copies of the jobs: the pins
// could be changed along with the workflow.
describe("what portable leaves to checks", () => {
  const holds = (p) => assertPortableGate(policy, p, setup, taskfile, scripts);
  const work = (p) =>
    p.jobs.checks.steps.find((step) => step.run?.includes("scan:secrets"));

  it("is run by checks or by a part of portable, the whole of it", () => {
    expect(() => holds(pr)).not.toThrow();
  });

  it.each([
    "npm run typecheck",
    "npm run lint",
    "npm run format:check",
    "npm run architecture",
    "npm run runtime:check",
    "npm run docs:check",
    "task scan:secrets",
  ])("turns red when checks no longer runs %s", (command) => {
    const p = structuredClone(pr);
    const step = work(p);
    expect(step.run).toContain(`${command}\n`);
    step.run = step.run.replace(`${command}\n`, "");
    expect(() => holds(p)).toThrow(/no required job runs/u);
  });

  it.each([
    ["is conditional", (p) => (p.jobs.checks.if = "false")],
    [
      "is not waited for",
      (p) =>
        (p.jobs.required.needs = p.jobs.required.needs.filter(
          (id) => id !== "checks",
        )),
    ],
    [
      "is not tested",
      (p) =>
        (p.jobs.required.steps[0].run = p.jobs.required.steps[0].run.replace(
          'test "$CHECKS" = success\n',
          "",
        )),
    ],
  ])("turns red when checks %s", (_name, mutate) => {
    const p = structuredClone(pr);
    mutate(p);
    expect(() => holds(p)).toThrow();
  });

  it("turns red when checks leaves the required names", () => {
    const names = policy.requiredChecks.filter((id) => id !== "checks");
    expect(() =>
      assertPortableGate(
        { ...policy, requiredChecks: names },
        pr,
        setup,
        taskfile,
        scripts,
      ),
    ).toThrow(/checks is required/u);
  });

  it("turns red when ci:cloud gains a step that no job runs", () => {
    expect(() =>
      assertPortableGate(policy, pr, setup, taskfile, {
        ...scripts,
        "ci:cloud": `${scripts["ci:cloud"]} && npm run another:check`,
      }),
    ).toThrow(/no required job runs/u);
  });
});

describe("candidate identity checks in real bash and git", () => {
  const identity = pr.jobs.portable_tests_1.steps[2];
  const guard = pr.jobs.portable_tests_1.steps.at(-1);
  const sh = (cwd, script, env) =>
    spawnSync("bash", ["-e", "-c", script], {
      cwd,
      env: { PATH: process.env.PATH, ...env },
      encoding: "utf8",
    }).status;
  // Every root is registered for teardown the moment it exists, so a failure
  // while building the repository still removes it.
  const roots = [];
  const cleanup = () => {
    for (const root of roots.splice(0))
      fs.rmSync(root, { recursive: true, force: true });
  };
  afterEach(cleanup);
  const repository = (init = ["init", "-q", "-b", "main"]) => {
    const root = fs.mkdtempSync(path.join(os.tmpdir(), "farol-identity-"));
    roots.push(root);
    const git = (...args) =>
      execFileSync("git", args, {
        cwd: root,
        encoding: "utf8",
        env: {
          PATH: process.env.PATH,
          GIT_CONFIG_NOSYSTEM: "1",
          GIT_CONFIG_GLOBAL: "/dev/null",
          GIT_AUTHOR_NAME: "Fixture",
          GIT_AUTHOR_EMAIL: "fixture@example.invalid",
          GIT_COMMITTER_NAME: "Fixture",
          GIT_COMMITTER_EMAIL: "fixture@example.invalid",
        },
      }).trim();
    git(...init);
    fs.writeFileSync(path.join(root, "a"), "one\n");
    git("add", "a");
    git("commit", "-q", "-m", "first");
    const first = git("rev-parse", "HEAD");
    fs.writeFileSync(path.join(root, "a"), "two\n");
    git("commit", "-q", "-am", "second");
    return { root, first, second: git("rev-parse", "HEAD") };
  };

  it("fails when HEAD is not github.sha and passes when they match", () => {
    const { root, first, second } = repository();
    try {
      expect(identity.run).toBe('test "$(git rev-parse HEAD)" = "$GITHUB_SHA"');
      expect(sh(root, identity.run, { GITHUB_SHA: first })).not.toBe(0);
      expect(sh(root, identity.run, { GITHUB_SHA: second })).toBe(0);
      expect(sh(root, identity.run, {})).not.toBe(0);
      expect(sh(root, identity.run, { GITHUB_SHA: "" })).not.toBe(0);
    } finally {
      fs.rmSync(root, { recursive: true });
    }
  });

  it("makes the final guard fail on a moved HEAD or a dirty tree", () => {
    const { root, first, second } = repository();
    try {
      expect(sh(root, guard.run, { GITHUB_SHA: second })).toBe(0);
      expect(sh(root, guard.run, { GITHUB_SHA: first })).not.toBe(0);
      fs.writeFileSync(path.join(root, "a"), "dirty\n");
      expect(sh(root, guard.run, { GITHUB_SHA: second })).not.toBe(0);
    } finally {
      fs.rmSync(root, { recursive: true });
    }
  });
  it("fails the guard when only git status fails with empty output", () => {
    const { root, second } = repository();
    const real = spawnSync("bash", ["-c", "command -v git"], {
      encoding: "utf8",
    }).stdout.trim();
    const shims = fs.mkdtempSync(path.join(os.tmpdir(), "farol-git-shim-"));
    roots.push(shims);
    // `git status` exits non-zero with empty stdout; everything else is real.
    fs.writeFileSync(
      path.join(shims, "git"),
      `#!/bin/sh\n[ "$1" = status ] && exit 3\nexec "${real}" "$@"\n`,
      { mode: 0o755 },
    );
    const env = { GITHUB_SHA: second, PATH: `${shims}:${process.env.PATH}` };
    expect(guard.run).toContain("status=$(git status --porcelain=v1)\n");
    expect(sh(root, guard.run, env)).not.toBe(0);
    // The command substitution inside `test -z` would have hidden the failure.
    expect(
      sh(
        root,
        'git diff --check\ntest -z "$(git status --porcelain=v1)"\n',
        env,
      ),
    ).toBe(0);
  });

  it("removes the temporary repository when its initialization fails", () => {
    expect(() => repository(["init", "--no-such-option"])).toThrow();
    expect(roots).toHaveLength(1);
    const [root] = roots;
    expect(fs.existsSync(root)).toBe(true);
    cleanup();
    expect(fs.existsSync(root)).toBe(false);
    expect(roots).toHaveLength(0);
  });
});
