// Small source selection map for unit/component, integration and fast scopes.
// Full assembled E2E and live qualification keep their existing separate gates.
import path from "node:path";
import {
  cloudSelection,
  cloudPattern,
  cloudDeferredFiles,
  cloudMixedFiles,
  nativeHelperFiles,
  nativeLockFiles,
} from "./cloud-test-prerequisites.mjs";
import { isColocatedRendererTest, isColocatedTest } from "./test-placement.mjs";

export const scopes = Object.freeze([
  "unit",
  "integration",
  "fast",
  "cloud",
  "native",
]);
// Whole mixed files stay integration: actual OS/compiler semantics or real
// production collaborators, despite their legacy unit-directory placement.
export const integrationUnitFiles = Object.freeze([
  "tests/unit/go-backend-build.test.mjs",
  "tests/unit/renderer-foundation.test.mjs",
  "tests/unit/farol-model-report-identity.test.mjs",
  "apps/desktop/bridge/attested.test.ts",
  "src/apps/desktop/chatgpt/lease.test.ts",
  "tests/unit/go-core-artifact.test.mjs",
  "tests/unit/github-release-transport.test.ts",
  "tests/unit/desktop-environment.test.ts",
  "tests/unit/checkpoint-policy.test.mjs",
  "tests/unit/await-phases.test.mjs",
  "tests/unit/desktop-build-defines.test.mjs",
  "tests/unit/codex-caller-relay-receipt.test.ts",
  "apps/desktop/bridge/browser.test.ts",
  "tests/unit/core-host-context.test.ts",
  "apps/desktop/core/host.test.ts",
  "apps/desktop/core/authority.test.ts",
  "src/ui/root.test.ts",
  "apps/desktop/bridge/continuity.test.ts",
  "apps/desktop/bridge/selected.test.ts",
  "apps/desktop/bridge/task.test.ts",
  "apps/desktop/connector/attempt.test.ts",
  "apps/desktop/connector/contract.test.ts",
  "apps/desktop/connector/executable.test.ts",
  "apps/desktop/connector/key.test.ts",
  "apps/desktop/connector/runtime.test.ts",
  "src/apps/desktop/chatgpt/conversations.test.ts",
  "src/apps/desktop/chatgpt/journal.test.ts",
  "src/apps/desktop/chatgpt/route.test.ts",
  "src/apps/desktop/chatgpt/staging.test.ts",
  "src/apps/desktop/chatgpt/summary.test.ts",
  "apps/desktop/configuration/document.test.ts",
  "apps/desktop/configuration/owner.test.ts",
  "apps/desktop/configuration/product.test.ts",
  "apps/desktop/configuration/writer.test.ts",
  "apps/desktop/host/build.test.ts",
  "apps/desktop/host/discovery.test.ts",
  "apps/desktop/host/peer.test.ts",
  "apps/desktop/operations/interrupted.test.ts",
  "apps/desktop/task/probe.test.ts",
  "apps/desktop/provider/process.test.ts",
  "apps/desktop/provider/chatgpt.test.ts",
  "apps/desktop/provider/continuity.test.ts",
  "apps/desktop/provider/context.test.ts",
  "apps/desktop/provider/contract.test.ts",
  "apps/desktop/provider/probe.test.ts",
  "apps/desktop/model/block.test.ts",
  "apps/desktop/task/store.test.ts",
  "apps/desktop/task/inputs.test.ts",
  "apps/desktop/provider/journal.test.ts",
  "apps/desktop/provider/owner.test.ts",
  "apps/desktop/runtime/check.test.ts",
  "apps/desktop/runtime/route.test.ts",
  "apps/desktop/runtime/lifecycle.test.ts",
  "apps/desktop/task/cleanup.test.ts",
  "apps/desktop/recovery/admission.test.ts",
  "apps/desktop/recovery/computer.test.ts",
  "apps/desktop/recovery/deep.test.ts",
  "apps/desktop/update/execution.test.ts",
  "apps/desktop/update/predecessor.test.ts",
  "apps/desktop/update/lease.test.ts",
  "apps/desktop/quit/store.test.ts",
  "apps/desktop/quit/receipt.test.ts",
  "apps/desktop/recovery/fence.test.ts",
  "src/modules/chat/app/service/codex.test.ts",
  "src/modules/chat/infra/native/authority.test.ts",
  "src/modules/chat/infra/native/proxy.test.ts",
  "src/modules/chat/infra/repo/journal.test.ts",
  "src/modules/chat/infra/repo/context.test.ts",
  "src/modules/computer/app/service/readonly.test.ts",
  "src/modules/computer/infra/mcp/receipt.test.ts",
  "src/modules/computer/infra/mcp/fence.test.ts",
  "src/modules/computer/infra/mcp/lifecycle.test.ts",
  "src/modules/computer/infra/native/readonly.test.ts",
  "src/modules/computer/infra/native/verification.test.ts",
  "src/modules/computer/infra/native/snapshot.test.ts",
  "src/modules/computer/infra/repo/consent.test.ts",
  "src/pkg/lock/linux.test.ts",
  "src/pkg/lock/open.test.ts",
  "src/modules/release/infra/native/helper.test.ts",
]);
export const propertyUnitFiles = Object.freeze([
  "tests/hunt/model.test.ts",
  "tests/hunt/proof.test.ts",
  "tests/hunt/selftest.test.ts",
]);
// Reviewed pure policies, source contracts and single adapters with fake ports.
// Their legacy integration-directory names do not establish a real boundary.
export const unitIntegrationFiles = Object.freeze([
  "tests/e2e/current-react-setup-action.test.mjs",
  "tests/e2e/setup-config-error-child.test.mjs",
  "tests/integration/build-identity-contract.test.mjs",
  "tests/integration/candidate-contract.test.mjs",
  "tests/integration/completion-ledger-apply-verdicts.test.mjs",
  "tests/integration/owner-launch-result.test.mjs",
  "tests/integration/soak-retention.test.mjs",
  "tests/integration/saved-chat-preview-admission.test.ts",
  "tests/integration/codex-project-selection.test.ts",
  "tests/integration/e2e-harness-waits.test.mjs",
  "tests/integration/e2e-runner-recovery.test.mjs",
  "tests/integration/e2e-selection.test.mjs",
  "tests/integration/evidence-cases-contract.test.mjs",
  "tests/integration/ipc-registration-contract.test.ts",
  "tests/integration/resource-manifest.test.mjs",
  "tests/integration/route-b-check-admission-contract.test.mjs",
  "tests/integration/claude-task-process-peer.test.ts",
  "tests/integration/codex-host-smoke.test.ts",
  "tests/integration/saved-chat-browser.test.ts",
  "tests/integration/fixture-socket-failures.test.mjs",
  "tests/integration/owned-mcp-fixture-lifecycle.test.mjs",
  "tests/integration/owner-fixture-supervisor.test.mjs",
]);
export const fastIntegrationFiles = Object.freeze([
  "tests/integration/chat-turn.test.ts",
  "tests/integration/agent-delivery.test.ts",
  "tests/integration/context-continuity.test.ts",
  "tests/unit/codex-caller-relay-receipt.test.ts",
]);
export const nodeSelftests = Object.freeze([
  "tests/fixtures/ordinary-git-environment.selftest.mjs",
]);

function uniquePaths(files) {
  if (!Array.isArray(files) || files.length === 0)
    throw Error("TEST_DISCOVERY_EMPTY");
  const seen = new Set();
  for (const file of files) {
    if (
      typeof file !== "string" ||
      !file ||
      file.startsWith("/") ||
      file.includes("\\") ||
      file.split("/").includes("..") ||
      seen.has(file)
    ) {
      throw Error("TEST_DISCOVERY_INVALID");
    }
    seen.add(file);
  }
  return [...seen].sort();
}

export function classifyTests(files) {
  const all = uniquePaths(files);
  const nodeUnit = [],
    renderer = [],
    integration = [];
  const goUnit = new Set(),
    goIntegration = new Set(),
    goRelease = new Set();
  for (const file of all) {
    if (nodeSelftests.includes(file)) {
      continue;
    } else if (/^tests\/renderer\/.+\.test\.tsx?$/u.test(file)) {
      renderer.push(file);
    } else if (isColocatedTest(file)) {
      // A co-located test runs where its tests/unit equivalent ran: renderer
      // folders under jsdom, everything else as a Node unit test unless it is
      // reviewed into integrationUnitFiles like any legacy unit file.
      if (isColocatedRendererTest(file)) renderer.push(file);
      else if (integrationUnitFiles.includes(file)) integration.push(file);
      else nodeUnit.push(file);
    } else if (/^tests\/.+\.test\.(ts|tsx|mjs)$/u.test(file)) {
      if (integrationUnitFiles.includes(file)) integration.push(file);
      else if (
        file.startsWith("tests/unit/") ||
        propertyUnitFiles.includes(file) ||
        unitIntegrationFiles.includes(file)
      )
        nodeUnit.push(file);
      else if (
        /^tests\/(integration|architecture|contract|hunt|tooling|e2e\/fixtures)\//u.test(
          file,
        )
      )
        integration.push(file);
      else throw Error("TEST_SCOPE_UNCLASSIFIED:" + file);
    } else if (file.endsWith("_test.go")) {
      const directory = path.posix.dirname(file);
      if (
        /^modules\/[^/]+\/(app|domain)(\/|$)/u.test(directory) ||
        directory === "pkg/ipc"
      ) {
        goUnit.add("./" + directory);
      } else if (directory.startsWith("resources/native/go/")) {
        goRelease.add("./" + directory.slice("resources/native/go/".length));
      } else if (
        /^(boot|gen|modules|pkg|tests\/(native|fixtures|integration)|transport)(\/|$)/u.test(
          directory,
        )
      ) {
        goIntegration.add("./" + directory);
      } else throw Error("GO_TEST_SCOPE_UNCLASSIFIED:" + file);
    } else throw Error("TEST_SCOPE_UNCLASSIFIED:" + file);
  }
  for (const file of [
    ...integrationUnitFiles,
    ...unitIntegrationFiles,
    ...propertyUnitFiles,
    ...fastIntegrationFiles,
    ...nodeSelftests,
  ]) {
    if (!all.includes(file))
      throw Error("TEST_SCOPE_DECLARATION_MISSING:" + file);
  }
  for (const file of fastIntegrationFiles) {
    if (!integration.includes(file))
      throw Error("TEST_FAST_SCOPE_INVALID:" + file);
  }
  return {
    all,
    nodeUnit,
    renderer,
    integration,
    goUnit: [...goUnit].sort(),
    goIntegration: [...goIntegration].sort(),
    goRelease: [...goRelease].sort(),
  };
}

// `only` narrows the cloud selection to the named files, for a run split over
// several machines. The suites keep their flags, config and chunk size.
export function planTests(scope, files, only) {
  if (!scopes.includes(scope)) throw Error("TEST_SCOPE_INVALID");
  if (only && scope !== "cloud") throw Error("TEST_ONLY_SCOPE_INVALID");
  const wanted = only ? new Set(uniquePaths(only)) : null;
  const narrow = (selected) =>
    wanted ? selected.filter((file) => wanted.has(file)) : selected;
  const classified = classifyTests(files);
  const plan = [];
  const vitest = (id, selected, config) => {
    if (!selected.length) {
      if (wanted) return;
      throw Error("TEST_SCOPE_EMPTY:" + id);
    }
    plan.push({
      id,
      runner: "vitest",
      cwd: ".",
      files: [...selected].sort(),
      ...(config ? { config } : {}),
      timeoutMs: scope === "integration" ? 300000 : 180000,
    });
  };
  const go = (id, packages, cwd = ".") => {
    if (!packages.length) throw Error("TEST_SCOPE_EMPTY:" + id);
    plan.push({ id, runner: "go", cwd, packages, timeoutMs: 180000 });
  };
  let cloud;
  if (scope === "native") {
    // Reuse the Cloud inventory, including entire mixed files: their portable
    // cases intentionally overlap so no native case depends on a name filter.
    // The lock and helper suites overlap too: Cloud runs them over stand-ins.
    const known = [...classified.nodeUnit, ...classified.integration];
    cloudSelection(known);
    for (const file of nativeLockFiles) {
      if (!known.includes(file))
        throw Error("NATIVE_LOCK_DECLARATION_INVALID:" + file);
    }
    for (const file of nativeHelperFiles) {
      if (!known.includes(file))
        throw Error("NATIVE_HELPER_DECLARATION_INVALID:" + file);
    }
    const files = [
      ...new Set([
        ...[...cloudDeferredFiles, ...cloudMixedFiles].map(
          (entry) => entry.file,
        ),
        ...nativeLockFiles,
        ...nativeHelperFiles,
      ]),
    ];
    for (let start = 0; start < files.length; start += 8) {
      vitest(
        "node-native-" + String(start / 8 + 1),
        files.slice(start, start + 8),
      );
      plan.at(-1).timeoutMs = 300000;
      plan.at(-1).workers = 2;
    }
  } else if (scope === "cloud") {
    cloud = cloudSelection([...classified.nodeUnit, ...classified.integration]);
    const mixed = new Map(cloud.mixedFiles.map((entry) => [entry.file, entry]));
    const ordinary = narrow(cloud.selected.filter((file) => !mixed.has(file)));
    for (let start = 0; start < ordinary.length; start += 64) {
      vitest(
        "node-cloud-" + String(start / 64 + 1).padStart(2, "0"),
        ordinary.slice(start, start + 64),
      );
      plan.at(-1).timeoutMs = 300000;
      plan.at(-1).workers = 2;
    }
    for (const entry of cloud.mixedFiles) {
      if (!narrow([entry.file]).length) continue;
      vitest("node-cloud-mixed-" + String(plan.length + 1), [entry.file]);
      plan.at(-1).testNamePattern = cloudPattern(entry);
    }
    vitest(
      "renderer-unit",
      narrow(classified.renderer),
      "vitest.renderer.config.ts",
    );
    if (narrow(nodeSelftests).length)
      plan.push({
        id: "node-git-cloud",
        runner: "node",
        cwd: ".",
        files: narrow(nodeSelftests),
        timeoutMs: 60000,
      });
  } else if (scope === "unit" || scope === "fast") {
    const selected =
      scope === "fast"
        ? [...new Set([...classified.nodeUnit, ...fastIntegrationFiles])]
        : classified.nodeUnit;
    vitest("node-" + scope, selected);
    vitest("renderer-unit", classified.renderer, "vitest.renderer.config.ts");
    go("go-unit", classified.goUnit);
  } else {
    // Native/compiler files can each take over a minute. Bound serial groups
    // independently instead of terminating the whole collection after 5 minutes.
    for (let start = 0; start < classified.integration.length; start += 16) {
      vitest(
        "node-integration-" + String(start / 16 + 1).padStart(2, "0"),
        classified.integration.slice(start, start + 16),
      );
    }
    go("go-integration", classified.goIntegration);
    go("go-release-integration", classified.goRelease, "resources/native/go");
    plan.push({
      id: "node-git-integration",
      runner: "node",
      cwd: ".",
      files: [...nodeSelftests],
      timeoutMs: 60000,
    });
  }
  if (wanted) {
    const planned = new Set(plan.flatMap((suite) => suite.files));
    const unknown = [...wanted].find((file) => !planned.has(file));
    if (unknown) throw Error("TEST_ONLY_UNKNOWN:" + unknown);
  }
  return {
    version: 1,
    scope,
    prerequisites: {
      node: ["24.20.0", "26.7.0"],
      go: "1.27.3",
      dependencies: "Already installed locally; no automatic acquisition",
      integrationHost: "Current native suites require macOS and system Git",
    },
    ...(cloud
      ? {
          artifactGates:
            "NOT RUN: build-bound Hunt report, full native coverage, package, installed/live",
          deferredFiles: cloud.deferredFiles,
          mixedSelections: cloud.mixedFiles,
          goChecks:
            "Separate task test:core includes all root/nested Go race/vet",
        }
      : {}),
    claim:
      scope === "cloud"
        ? "Portable source selection only; deferred native/resource and mixed coverage is NOT RUN"
        : scope === "fast"
          ? "unit/component plus explicitly fast browser-free integration"
          : scope + " only",
    limits: [
      "No assembled-product E2E, installed or live qualification",
      "Standalone native/browser .e2e.mjs witnesses remain separate explicit entrypoints",
      "Provider-free selection; full process-tree containment is not established by this runner",
    ],
    discovery: {
      files: classified.all.length,
      nodeUnit: classified.nodeUnit.length,
      renderer: classified.renderer.length,
      integration: classified.integration.length,
      goUnitPackages: classified.goUnit.length,
      goIntegrationPackages: classified.goIntegration.length,
      nestedGoPackages: classified.goRelease.length,
      nodeSelftests: nodeSelftests.length,
    },
    suites: plan,
  };
}
