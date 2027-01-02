import { createHash } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { execFileSync, spawnSync } from "node:child_process";
import { afterEach, describe, it, expect } from "vitest";
import { readWorkflow } from "../../tooling/delivery-policy.mjs";
import { docsOnly } from "../../tooling/ci-paths.mjs";
import {
  verifyVersion,
  verifyReleaseTag,
} from "../../tooling/verify-release-tag.mjs";
import { verifyReleaseAssets } from "../../tooling/verify-release-assets.mjs";
import {
  cloudDeferredFiles,
  cloudMixedFiles,
  nativeHelperFiles,
  nativeLockFiles,
} from "../../tooling/cloud-test-prerequisites.mjs";
import { discoverTests } from "../../tooling/test-scopes.mjs";
import { planTests } from "../../tooling/test-scope-plan.mjs";
import {
  decideUnstableBuild,
  parseDurations,
  renderBuildSummary,
  renderDecision,
} from "../../tooling/unstable-build.mjs";
import { LAST_UNSIGNED_RELEASE } from "../../tooling/signing-policy.mjs";

const owned = [];
afterEach(() => {
  for (const root of owned.splice(0)) fs.rmSync(root, { recursive: true });
});
const version = JSON.parse(fs.readFileSync("package.json", "utf8")).version;
const head = "a".repeat(40);

function assets() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "farol-ci-assets-"));
  owned.push(root);
  // Synthetic bytes only: this tests the public handoff, not a real app/package.
  const bytes = Buffer.from("offline fake archive\n");
  const archiveName = `Farol-${version}-darwin-arm64.zip`;
  const archiveSha256 = createHash("sha256").update(bytes).digest("hex");
  const manifest = {
    schema: "farol.github-release/1",
    repository: "legrch/farol",
    version,
    sourceCommit: head,
    sourceDirty: false,
    platform: "darwin",
    arch: "arm64",
    signing: "unsigned",
    notarized: false,
    archiveName,
    archiveSize: bytes.length,
    archiveSha256,
  };
  fs.writeFileSync(path.join(root, archiveName), bytes);
  fs.writeFileSync(
    path.join(root, "farol-release.json"),
    JSON.stringify(manifest),
  );
  fs.writeFileSync(
    path.join(root, "SHA256SUMS"),
    `${archiveSha256}  ${archiveName}\n`,
  );
  return { root, manifest, archiveName };
}

describe("CI safety and selection", () => {
  it("skips heavy jobs only for the explicit documentation allowlist", () => {
    expect(docsOnly(["README.md", "docs/development/ci.md"])).toBe(true);
    for (const paths of [
      [],
      ["src/a.ts"],
      ["docs/tools/check.py"],
      ["docs/file.json"],
      ["docs/development/ci.md", ".github/workflows/release.yml"],
      ["AGENTS.md"],
      ["docs/AGENTS.md"],
    ])
      expect(docsOnly(paths)).toBe(false);
  });
  it("covers all Cloud-deferred, whole mixed, lock and helper files on one native scope", () => {
    const plan = planTests("native", discoverTests());
    const selected = plan.suites.flatMap((suite) => suite.files);
    expect(selected.sort()).toEqual(
      [
        ...new Set([
          ...[...cloudDeferredFiles, ...cloudMixedFiles].map(
            (entry) => entry.file,
          ),
          ...nativeLockFiles,
          ...nativeHelperFiles,
        ]),
      ].sort(),
    );
    expect(new Set(selected).size).toBe(selected.length);
    for (const suite of plan.suites) {
      expect(suite.runner).toBe("vitest");
      expect(suite.testNamePattern).toBeUndefined();
      expect(suite.workers).toBe(2);
    }
  });
  it.each(["v1.2.3", "v0.2.7-rc.1"])(
    "matches an exact version source: %s",
    (tag) => {
      expect(() => verifyVersion(tag, tag.slice(1))).not.toThrow();
    },
  );
  it.each(["v9.0.0", "v0.2.7/evil", "--help", "0.2.7"])(
    "refuses an invalid or mismatched tag: %s",
    (tag) => {
      expect(() => verifyVersion(tag, version)).toThrow(
        "RELEASE_TAG_VERSION_MISMATCH",
      );
    },
  );
  const tagObject = "b".repeat(40);
  // A fake git for an annotated local tag; `remote` is the ls-remote output.
  const annotatedGit =
    (remote, calls = [], overrides = {}) =>
    (...args) => {
      calls.push(args);
      if (overrides[args[0]]) return overrides[args[0]](...args);
      if (args[0] === "rev-parse")
        return args[1] === `refs/tags/v${version}` ? tagObject : head;
      if (args[0] === "cat-file") return "tag";
      if (args[0] === "merge-base") return "";
      return remote;
    };
  const publishedAnnotated = `${tagObject}\trefs/tags/v${version}\n${head}\trefs/tags/v${version}^{}`;
  it("verifies the published annotated tag when checkout created a peeled local tag", () => {
    const root = fs.mkdtempSync(path.join(os.tmpdir(), "farol-ci-tag-"));
    owned.push(root);
    const remote = path.join(root, "remote.git");
    const source = path.join(root, "source");
    const checkout = path.join(root, "checkout");
    const template = path.join(root, "empty-template");
    fs.mkdirSync(template);
    const env = {
      PATH: process.env.PATH ?? "/usr/bin:/bin",
      LC_ALL: "C",
      GIT_CONFIG_NOSYSTEM: "1",
      GIT_CONFIG_GLOBAL: "/dev/null",
      GIT_TEMPLATE_DIR: template,
      GIT_TERMINAL_PROMPT: "0",
    };
    const git = (cwd, ...args) =>
      execFileSync("git", args, {
        cwd,
        env,
        timeout: 10000,
        encoding: "utf8",
        stdio: ["ignore", "pipe", "pipe"],
      }).trim();
    git(root, "init", "--bare", remote);
    git(root, "init", "-b", "main", source);
    git(source, "config", "user.name", "Fixture");
    git(source, "config", "user.email", "fixture@example.invalid");
    fs.writeFileSync(path.join(source, "fixture"), "fixture\n");
    git(source, "add", "fixture");
    git(source, "commit", "-m", "fixture");
    git(source, "tag", "-a", `v${version}`, "-m", "fixture");
    git(source, "remote", "add", "origin", remote);
    git(source, "push", "origin", "main", `refs/tags/v${version}`);
    git(root, "clone", "--branch", "main", remote, checkout);
    const sourceHead = git(checkout, "rev-parse", "HEAD");
    git(checkout, "update-ref", `refs/tags/v${version}`, sourceHead);
    expect(
      spawnSync(
        "git",
        [
          "fetch",
          "--no-tags",
          "origin",
          `refs/tags/v${version}:refs/tags/v${version}`,
        ],
        { cwd: checkout, env, timeout: 10000 },
      ).status,
    ).not.toBe(0);
    git(
      checkout,
      "fetch",
      "--no-tags",
      "origin",
      `refs/tags/v${version}:refs/farol/published-release-tag`,
    );
    expect(
      verifyReleaseTag(
        `v${version}`,
        (...args) => git(checkout, ...args),
        "refs/farol/published-release-tag",
      ),
    ).toBe(sourceHead);
    expect(git(checkout, "cat-file", "-t", `refs/tags/v${version}`)).toBe(
      "commit",
    );
  });
  it("accepts an annotated tag on accepted main whose remote matches", () => {
    const calls = [];
    expect(
      verifyReleaseTag(`v${version}`, annotatedGit(publishedAnnotated, calls)),
    ).toBe(head);
    expect(calls).toContainEqual([
      "merge-base",
      "--is-ancestor",
      head,
      "refs/remotes/origin/main",
    ]);
  });
  it("refuses a lightweight tag locally or on the remote", () => {
    expect(() =>
      verifyReleaseTag(
        `v${version}`,
        annotatedGit(`${head}\trefs/tags/v${version}`, [], {
          "rev-parse": () => head,
          "cat-file": () => "commit",
        }),
      ),
    ).toThrow("RELEASE_TAG_NOT_ANNOTATED");
    expect(() =>
      verifyReleaseTag(
        `v${version}`,
        annotatedGit(publishedAnnotated, [], { "cat-file": () => "commit" }),
      ),
    ).toThrow("RELEASE_TAG_NOT_ANNOTATED");
    expect(() =>
      verifyReleaseTag(
        `v${version}`,
        annotatedGit(`${tagObject}\trefs/tags/v${version}`),
      ),
    ).toThrow("RELEASE_REMOTE_TAG_CHANGED");
  });
  it("refuses moved remote tags and non-main source", () => {
    expect(() =>
      verifyReleaseTag(
        `v${version}`,
        annotatedGit(
          `${"c".repeat(40)}\trefs/tags/v${version}\n${head}\trefs/tags/v${version}^{}`,
        ),
      ),
    ).toThrow("RELEASE_REMOTE_TAG_CHANGED");
    expect(() =>
      verifyReleaseTag(
        `v${version}`,
        annotatedGit(
          `${tagObject}\trefs/tags/v${version}\n${"c".repeat(40)}\trefs/tags/v${version}^{}`,
        ),
      ),
    ).toThrow("RELEASE_REMOTE_TAG_CHANGED");
    expect(() =>
      verifyReleaseTag(
        `v${version}`,
        annotatedGit(publishedAnnotated, [], {
          "merge-base": () => {
            throw Error("not on main");
          },
        }),
      ),
    ).toThrow("not on main");
  });
  it("admits only a consistent schema, signature, team and notarization", async () => {
    const team = "TESTTEAM01";
    const { root, manifest } = assets();
    const file = path.join(root, "farol-release.json");
    const check = (fields, expected = team) => {
      fs.writeFileSync(file, JSON.stringify(fields));
      return verifyReleaseAssets(root, { version, head, team: expected });
    };
    // The same assets under the number of the last unsigned release.
    const verifyLastUnsigned = (fields) => {
      const { version } = LAST_UNSIGNED_RELEASE;
      const archive = `Farol-${version}-darwin-arm64.zip`;
      fs.writeFileSync(
        file,
        JSON.stringify({ ...fields, archiveName: archive }),
      );
      return verifyReleaseAssets(root, { version, head, team });
    };
    const signed = {
      ...manifest,
      schema: "farol.github-release/2",
      signing: "developer-id",
      notarized: true,
      teamId: team,
      buildVersion: String(Number(LAST_UNSIGNED_RELEASE.buildVersion) + 1),
    };
    // The three files of an unsigned release are not enough for a signed one.
    await expect(check(signed)).rejects.toThrow("RELEASE_FEED_REQUIRED");
    for (const buildVersion of [
      undefined,
      LAST_UNSIGNED_RELEASE.buildVersion,
      "1",
    ])
      await expect(check({ ...signed, buildVersion })).rejects.toThrow(
        "SIGNED_VERSION_NOT_ABOVE_UNSIGNED",
      );
    await expect(
      verifyLastUnsigned({ ...signed, version: LAST_UNSIGNED_RELEASE.version }),
    ).rejects.toThrow("SIGNED_VERSION_NOT_ABOVE_UNSIGNED");
    await expect(verifyReleaseAssets(root, { version, head })).rejects.toThrow(
      "RELEASE_ASSET_IDENTITY_INVALID",
    );
    for (const schema of [manifest.schema, signed.schema])
      for (const signing of ["unsigned", "developer-id"])
        for (const notarized of [false, true])
          for (const teamId of [undefined, team, "OTHERTEAM1"]) {
            const fields = { ...manifest, schema, signing, notarized, teamId };
            if (
              schema === manifest.schema &&
              signing === "unsigned" &&
              !notarized &&
              teamId === undefined
            )
              continue;
            if (
              schema === signed.schema &&
              signing === "developer-id" &&
              notarized &&
              teamId === team
            )
              continue;
            await expect(check(fields)).rejects.toThrow(
              "RELEASE_ASSET_IDENTITY_INVALID",
            );
          }
  });
  it("dry-runs the asset handoff without packaging or exposing private evidence", async () => {
    const { root, archiveName } = assets();
    fs.mkdirSync(path.join(root, "private"));
    fs.writeFileSync(path.join(root, "private", "evidence.json"), "{}");
    expect(await verifyReleaseAssets(root, { version, head })).toEqual([
      archiveName,
      "farol-release.json",
      "SHA256SUMS",
    ]);
  });
  it.each([
    "wrong head",
    "wrong size",
    "changed bytes",
    "extra file",
    "a feed of an unsigned release",
    "symlink",
  ])("rejects broken asset handoffs: %s", async (fault) => {
    const { root, manifest, archiveName } = assets();
    if (fault === "wrong head") manifest.sourceCommit = "b".repeat(40);
    if (fault === "wrong size") manifest.archiveSize++;
    if (fault === "changed bytes")
      fs.writeFileSync(path.join(root, archiveName), "different fake bytes\n");
    if (fault === "extra file")
      fs.writeFileSync(path.join(root, "private-prompt.txt"), "synthetic");
    if (fault === "a feed of an unsigned release")
      fs.writeFileSync(path.join(root, "appcast.xml"), "<rss/>");
    if (fault === "symlink") {
      fs.renameSync(path.join(root, archiveName), path.join(root, "other"));
      fs.symlinkSync("other", path.join(root, archiveName));
    }
    fs.writeFileSync(
      path.join(root, "farol-release.json"),
      JSON.stringify(manifest),
    );
    await expect(verifyReleaseAssets(root, { version, head })).rejects.toThrow(
      fault === "a feed of an unsigned release"
        ? "RELEASE_ASSET_SET_INVALID"
        : undefined,
    );
  });
});

describe("two-phase release workflow", () => {
  const release = readWorkflow(".github/workflows/release.yml");
  it("keeps tag and prepare runs build-only with unchanged full package gates", () => {
    expect(release.on.push).toEqual({ tags: ["v*"] });
    expect(release.on.workflow_dispatch.inputs.action.options).toEqual([
      "prepare",
      "publish",
    ]);
    expect(release.jobs.build.if).toBe(
      "github.event_name == 'push' || inputs.action == 'prepare'",
    );
    const commands = release.jobs.build.steps
      .map((step) => step.run ?? "")
      .join("\n");
    for (const gate of [
      "task ci\n",
      "task package -- --go-inputs=",
      "tooling/ci-go-inputs.mjs",
      "tooling/prepare-release-archive.py",
      "tooling/verify-release-assets.mjs",
    ])
      expect(commands).toContain(gate);
    expect(commands).not.toMatch(/gh release|git push/u);
    expect(JSON.stringify(release)).not.toMatch(
      /actions\/(?:upload|download)-artifact|actions\/cache/u,
    );
  });
  it("permits publishing only by a separate explicit dispatch, without rebuilding", () => {
    const job = release.jobs.publish;
    expect(job.if).toBe(
      "github.event_name == 'workflow_dispatch' && inputs.action == 'publish'",
    );
    expect(job.needs).toBeUndefined();
    expect(job.permissions).toEqual({ contents: "write", actions: "read" });
    expect(release.permissions).toEqual({ contents: "read" });
    expect(release.jobs.build.permissions).toBeUndefined();
    const commands = job.steps.map((step) => step.run ?? "").filter(Boolean);
    expect(commands).toEqual(["node tooling/release-candidate.mjs publish"]);
    expect(release.on.workflow_dispatch.inputs.draft_release_id.type).toBe(
      "string",
    );
    expect(JSON.stringify(job)).not.toMatch(
      /download-artifact|task package|release create/u,
    );
  });
});

describe("dry unstable build change check", () => {
  const built = "c".repeat(40);
  const next = "d".repeat(40);
  const run = (overrides = {}) => ({
    id: 10,
    repository: { full_name: "legrch/farol" },
    path: ".github/workflows/unstable.yml",
    head_branch: "main",
    event: "schedule",
    status: "completed",
    conclusion: "success",
    head_sha: built,
    ...overrides,
  });
  const decide = (runs, head = next, force = false) =>
    decideUnstableBuild({ head, currentRunId: 99, runs, force });

  it("skips only when main equals the newest successful run's head", () => {
    expect(decide([run()], built)).toEqual({
      build: false,
      reason: "unchanged",
      previousSha: built,
      previousRunId: 10,
    });
    expect(decide([run()]).reason).toBe("changed");
    expect(decide([run({ id: 11, head_sha: next }), run()], built).build).toBe(
      true,
    );
  });
  it("builds when no prior success exists or when forced", () => {
    expect(decide([]).reason).toBe("no-previous-success");
    expect(decide([run()], built, true)).toMatchObject({
      build: true,
      reason: "forced",
    });
  });
  it.each([
    ["the current run", { id: 99 }],
    ["another branch", { head_branch: "feature" }],
    ["another workflow", { path: ".github/workflows/release.yml" }],
    ["another repository", { repository: { full_name: "fork/farol" } }],
    ["a failed run", { conclusion: "failure" }],
    ["a running run", { status: "in_progress", conclusion: null }],
    ["a pull request event", { event: "pull_request" }],
    ["a malformed head", { head_sha: "main" }],
  ])("never treats %s as the last build", (_name, overrides) => {
    expect(decide([run(overrides)], built).reason).toBe("no-previous-success");
  });
  it.each([
    [{ head: "main", currentRunId: 1, runs: [] }, "UNSTABLE_HEAD_INVALID"],
    [{ head: built, currentRunId: 0, runs: [] }, "UNSTABLE_RUN_INVALID"],
    [{ head: built, currentRunId: 1, runs: null }, "UNSTABLE_RUNS_INVALID"],
  ])("refuses malformed input %#", (input, code) => {
    expect(() => decideUnstableBuild(input)).toThrow(code);
  });
  it("renders the skip reason and public build metadata only", () => {
    expect(renderDecision(decide([run()], built), built)).toContain(
      "nothing to do",
    );
    const { manifest } = assets();
    const markdown = renderBuildSummary({
      manifest,
      checksums: `${manifest.archiveSha256}  ${manifest.archiveName}\n`,
      durations: parseDurations(
        "task package\t66\nsource gate (task ci)\t1104\n",
      ),
    });
    expect(markdown).toContain(manifest.archiveSha256);
    expect(markdown).toContain("| task package | 66 |");
    expect(markdown).toContain("never publish");
    expect(renderBuildSummary({ manifest: null, durations: [] })).toContain(
      "No release assets were produced.",
    );
    expect(() => parseDurations("task package\tsoon\n")).toThrow(
      "UNSTABLE_DURATIONS_INVALID",
    );
  });
});
