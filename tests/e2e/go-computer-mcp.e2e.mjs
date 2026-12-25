/**
 * Explicit native adapter witness. No Electron, tunnel, live client or provider.
 *
 * The candidate is named by --candidate-root, --source-sha and --build-id. On
 * Linux --tested-app names the test application of this checkout instead
 * (tests/support/linux-app); it is no candidate and qualifies none.
 */
import assert from "node:assert/strict";
import { createHash, randomUUID } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
import { assertBuildIdentity } from "../../tooling/build-identity-contract.mjs";
import {
  BUILD_ENTRIES,
  verifyBuildEntries,
  verifyInputManifest,
} from "../../tooling/build-contract.mjs";
import {
  GO_CORE_ENTRIES,
  verifyGoCoreArtifact,
} from "../../tooling/go-core-artifact.mjs";
import {
  compilerProblems,
  dependencyDrift,
  readDependencyDigests,
  toolchainPackageRoots,
  packageRootOf,
} from "../../tooling/dependency-digests.mjs";
import { DECLARED_NODE_VERSIONS } from "../../tooling/dev.mjs";
import { notRunLine } from "../support/electron.mjs";
import {
  linuxConnectorParent,
  linuxLock,
} from "../support/linux-app/layout.mjs";

const root = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "../..",
);
const { EXACT_PACKAGE_WITNESSES } =
  await import("../../tooling/exact-package-witness-inputs.mjs");
const { entry, testInputs } = EXACT_PACKAGE_WITNESSES[0];
const hash = (value) => createHash("sha256").update(value).digest("hex");
const args = process.argv.slice(2),
  mode = args.shift();
assert.ok(["--check", "--run-native"].includes(mode));
const devShell = args[0] === "--dev-shell";
const shellGit = devShell || args[0] === "--shell-git";
if (shellGit) args.shift();
const testedApplication = args[0] === "--tested-app";
if (testedApplication) args.shift();
const pins = {};
while (args.length) {
  const key = args.shift(),
    value = args.shift();
  assert.ok(
    ["--candidate-root", "--source-sha", "--build-id"].includes(key) &&
      value &&
      !Object.hasOwn(pins, key),
  );
  pins[key] = value;
}
// The Shell is macOS only, and a test application is not a candidate that a
// macOS run could accept.
const linux = process.platform === "linux";
assert.ok(!testedApplication || (linux && !shellGit), "TESTED_APP_IS_LINUX");
if (testedApplication) {
  assert.deepEqual(Object.keys(pins), [], "TESTED_APP_NAMES_ITS_OWN_PINS");
  const { sourceIdentity } = await import("../../tooling/source-identity.mjs");
  const { testedApp } = await import("../support/linux-app/layout.mjs");
  const tested = await testedApp(root, sourceIdentity(root));
  pins["--candidate-root"] = tested.buildRoot;
  pins["--source-sha"] = tested.identity.sourceCommit;
  pins["--build-id"] = tested.identity.buildId;
  process.stdout.write(
    notRunLine(
      ["--shell-git", "--dev-shell"].map((name) => ({
        name,
        reason: "MACOS_SHELL_REQUIRED",
      })),
    ),
  );
}
const artifactRoot = pins["--candidate-root"];
assert.ok(path.isAbsolute(artifactRoot ?? ""));
assert.match(pins["--source-sha"] ?? "", /^[a-f0-9]{40}$/u);
assert.match(pins["--build-id"] ?? "", /^[a-f0-9]{64}$/u);
assert.ok(DECLARED_NODE_VERSIONS.includes(process.versions.node));
assert.equal(process.execArgv.length, 0);
assert.ok(
  !process.env.NODE_OPTIONS &&
    !process.env.NODE_PATH &&
    !process.env.ESBUILD_BINARY_PATH,
);
const output = path.join(
  root,
  "_output/evidence",
  `go-computer-mcp-${randomUUID()}`,
);
await fs.mkdir(output, { recursive: true, mode: 0o700 });
const report = {
  schema: "farol-go-computer-mcp-witness/1",
  status: "checking",
  pins,
  limits: [
    "Production host constructors and built MCP/Go, not normal Electron startup or tunnel",
    "Synthetic disposable authority and legacy MCP stdio client, not ChatGPT qualification",
    "No provider calls or credentials; complete OS egress containment is not measured",
    "Not installed, shell/Git, restart recovery or full-range acceptance",
  ],
};
try {
  assert.equal(await fs.realpath(artifactRoot), artifactRoot);
  const json = async (name) =>
    JSON.parse(await fs.readFile(path.join(artifactRoot, name), "utf8"));
  const identity = assertBuildIdentity(await json("build-identity.json"));
  if (devShell) {
    const { sourceIdentity } =
      await import("../../tooling/source-identity.mjs");
    const current = sourceIdentity(root);
    assert.equal(current.dirty, false);
    assert.equal(current.commit, identity.sourceCommit);
    assert.equal(current.treeDigest, identity.sourceTreeDigest);
    assert.equal(
      artifactRoot,
      path.join(root, "_output/dev-core/Contents/Resources/app"),
      "DEV_SHELL_RESOURCE_ROOT_INVALID",
    );
  }
  const manifest = await json("build-manifest.json");
  assert.equal(identity.sourceCommit, pins["--source-sha"]);
  assert.equal(identity.buildId, pins["--build-id"]);
  assert.equal(identity.sourceDirty, false);
  assert.equal(manifest.schema, 4);
  assert.equal(manifest.dirty, false);
  assert.equal(manifest.inputExact, true);
  assert.equal(manifest.sourceMode, "head-exact");
  assert.equal(manifest.sourceCommit, identity.sourceCommit);
  assert.equal(manifest.sourceTreeDigest, identity.sourceTreeDigest);
  assert.equal(manifest.buildId, identity.buildId);
  // The production entry set and Mach-O core; testedApp has admitted a test
  // application against its own.
  if (!testedApplication) {
    assert.deepEqual(
      manifest.entries,
      [...BUILD_ENTRIES, ...GO_CORE_ENTRIES].sort(),
    );
    await verifyBuildEntries(
      artifactRoot,
      manifest.entrySha256,
      manifest.entries,
    );
    await verifyInputManifest(artifactRoot, manifest);
    await verifyGoCoreArtifact(artifactRoot, manifest.core, identity);
  }
  // A later test harness can consume a preserved candidate only when every
  // production input it joins is byte-exact to that candidate's sealed ledger.
  const ledger = new Map(
    (await json("input-manifest.json"))
      .filter(
        (v) => v.kind === "dependency" || (v.kind === "source" && v.exact),
      )
      .map((v) => [v.path, v.sha256]),
  );
  // The reviewed compiler bytes are macOS's; Linux has no approved digest.
  if (!linux) assert.deepEqual(compilerProblems(root), []);
  else report.limits.push("The Linux compiler binary is not attested");
  const packages = new Set(toolchainPackageRoots()),
    inputs = [];
  const { build } = await import("esbuild");
  const compiled = await build({
    absWorkingDir: root,
    entryPoints: [entry],
    bundle: true,
    platform: "node",
    format: "cjs",
    target: "node24",
    write: false,
    logLevel: "silent",
    plugins: [
      ...(testedApplication
        ? [linuxLock(root), linuxConnectorParent(root)]
        : []),
      {
        name: "candidate-production-inputs",
        setup(context) {
          context.onLoad(
            { filter: /\.(?:[cm]?[jt]sx?|json)$/ },
            async ({ path: file }) => {
              const relative = path
                .relative(root, file)
                .split(path.sep)
                .join("/");
              assert.ok(
                !path.isAbsolute(relative) && !relative.startsWith("../"),
              );
              const stat = await fs.lstat(file);
              assert.ok(
                stat.isFile() && !stat.isSymbolicLink() && stat.nlink === 1,
              );
              const bytes = await fs.readFile(file),
                sha256 = hash(bytes);
              if (relative.startsWith("node_modules/"))
                packages.add(packageRootOf(relative));
              // Only these test-owned harness inputs sit outside the sealed
              // production ledger; all joined production/dependency bytes still match.
              if (!testInputs.includes(relative))
                assert.equal(
                  sha256,
                  ledger.get(relative),
                  `CANDIDATE_SOURCE_MISMATCH:${relative}`,
                );
              inputs.push({ path: relative, sha256 });
              const extension = path.extname(file).slice(1);
              return {
                contents: bytes,
                resolveDir: path.dirname(file),
                loader: ["mjs", "cjs"].includes(extension)
                  ? "js"
                  : ["mts", "cts"].includes(extension)
                    ? "ts"
                    : extension,
              };
            },
          );
        },
      },
    ],
  });
  // On Linux `esbuild/install.js` rewrites the compiler's own packages.
  const drifting = linux
    ? [...packages].filter((name) => !toolchainPackageRoots().includes(name))
    : [...packages];
  assert.deepEqual(
    dependencyDrift(root, drifting, readDependencyDigests(root)),
    [],
  );
  assert.equal(compiled.outputFiles.length, 1);
  const bundle = path.join(output, "witness.cjs");
  await fs.writeFile(bundle, compiled.outputFiles[0].contents, {
    flag: "wx",
    mode: 0o600,
  });
  report.identity = identity;
  report.core = manifest.core;
  report.harness = {
    sha256: hash(await fs.readFile(fileURLToPath(import.meta.url))),
    bundleSha256: hash(compiled.outputFiles[0].contents),
    inputs,
  };
  report.status = "checked-native-not-run";
  if (mode === "--run-native") {
    const { run } = createRequire(import.meta.url)(bundle);
    report.status = "native-running";
    await fs.writeFile(
      path.join(output, "report.json"),
      JSON.stringify(report, null, 2) + "\n",
    );
    let shell;
    if (shellGit) {
      assert.equal(
        path.join(
          path.resolve(artifactRoot, "../../.."),
          "Contents/Resources/app",
        ),
        artifactRoot,
        "SHELL_REQUIRES_PACKAGE",
      );
      // Trusted source tooling, checked against this candidate's committed bytes;
      // normal host constructors repeat runtime and native support qualification.
      const { execFileSync } = await import("node:child_process");
      for (const name of [
        "tooling/shell-support.mjs",
        "tooling/shell-platform.json",
        "tooling/core-resources.mjs",
      ])
        assert.equal(
          hash(await fs.readFile(path.join(root, name))),
          hash(
            execFileSync("git", ["show", `${identity.sourceCommit}:${name}`], {
              cwd: root,
              maxBuffer: 1024 * 1024,
            }),
          ),
          "SHELL_PRODUCER_SOURCE_MISMATCH",
        );
      const { declareShellSupport } =
        await import("../../tooling/shell-support.mjs");
      const { declareCoreResources } =
        await import("../../tooling/core-resources.mjs");
      const declaration = await declareShellSupport(
        root,
        manifest.core,
        identity,
      );
      const resources = await declareCoreResources(
        artifactRoot,
        manifest.core,
        identity,
      );
      for (const file of resources.files)
        assert.equal(file.sha256, manifest.entrySha256[file.path]);
      shell = {
        support: declaration.support,
        watchdogSource: Buffer.from(declaration.watchdogSourceBase64, "base64"),
        resources,
      };
      report.limits = report.limits.filter(
        (v) => !v.startsWith("Not installed, shell/Git"),
      );
      report.limits.push(
        devShell
          ? "Source Dev Go Shell with disposable HOME/repository using launcher-prepared resources; not Electron startup/tunnel/ChatGPT/installed or universal descendant proof"
          : "Package Go Shell with disposable HOME/repository; not Electron/tunnel/ChatGPT/installed or universal descendant proof",
      );
    }
    await run({
      ...(shell ? { shell } : {}),
      artifactRoot,
      build: identity,
      artifact: manifest.core,
      output,
      report,
    });
    if (shell) {
      const disabledOutput = path.join(output, "commands-disabled");
      await fs.mkdir(disabledOutput, { mode: 0o700 });
      const disabledReport = {
        schema: report.schema,
        status: "native-running",
        pins,
        limits: report.limits,
      };
      report.commandsDisabled = {
        report: path.join(disabledOutput, "report.json"),
        status: "running",
      };
      try {
        await run({
          shell,
          commandsDisabled: true,
          artifactRoot,
          build: identity,
          artifact: manifest.core,
          output: disabledOutput,
          report: disabledReport,
        });
        disabledReport.status = "passed-native-commands-disabled";
      } catch (error) {
        disabledReport.status = "failed";
        throw error;
      } finally {
        report.commandsDisabled.status = disabledReport.status;
        await fs.writeFile(
          path.join(disabledOutput, "report.json"),
          JSON.stringify(disabledReport, null, 2) + "\n",
          { mode: 0o600 },
        );
      }
    }
    report.status = devShell
      ? "passed-native-dev-go-shell-git"
      : shellGit
        ? "passed-native-package-go-shell-git"
        : "passed-native-mcp-go-adapter";
  }
} catch (error) {
  report.status = "failed";
  // Assertion messages can contain complete boundary values. Persist only the
  // classified entry failure; raw exception content never enters diagnostics.
  report.error = report.journeyError ?? "WITNESS_HARNESS_FAILED";
  process.exitCode = 1;
  report.failedStep ??= "HARNESS";
  // A hosted log keeps only the output: the stages that were reached, by their
  // fixed names. A refused input is named by its repository path alone.
  if (testedApplication)
    process.stderr.write(
      `${JSON.stringify({
        reached: (report.journey?.observations ?? []).map(({ stage }) => stage),
        // The first one is the journey's; cleanup may add its own.
        failedPhase: report.checkpoints?.find(({ phase }) =>
          phase.endsWith("-failed"),
        ),
        cleanupErrors: report.cleanupErrors,
        // Names of wire members and of tools, and how each adapter ended.
        differs: report.differs,
        lastTool: report.requests
          ?.flatMap(({ requests }) => requests)
          .findLast(({ tool }) => tool)?.tool,
        adapters: report.requests?.map(({ terminal }) => terminal),
        core: report.backendLifecycle?.map(
          ({ phase, event, code, state, exitCode, signal }) => ({
            phase,
            event,
            code,
            state,
            exitCode,
            signal,
          }),
        ),
        refusedInputs:
          String(error?.message).match(
            /CANDIDATE_SOURCE_MISMATCH:[\w./@-]+/gu,
          ) ?? [],
      })}\n`,
    );
} finally {
  await fs.writeFile(
    path.join(output, "report.json"),
    JSON.stringify(report, null, 2) + "\n",
    { mode: 0o600 },
  );
  process.stdout.write(
    JSON.stringify({
      status: report.status,
      report: path.join(output, "report.json"),
      error: report.error,
      failedStep: report.failedStep,
    }) + "\n",
  );
}
