// How `task ci:cloud` is divided over several cloud machines. Pure: the runner
// (tooling/cloud-shard.mjs) lists the packages and test files and runs one part.
// tests/tooling/cloud-shards.test.mjs compares this plan with the real gate, so
// a step added to the gate and not here fails there.
import { createHash } from "node:crypto";
import { goRaceTimeout } from "./core-test-plan.mjs";

export const defaultShards = 4;
export const maximumShards = 8;

const step = (id, seconds, command) =>
  Object.freeze({ id, seconds, command: Object.freeze(command.split(" ")) });
const nestedStep = (id, seconds, command) =>
  Object.freeze({
    ...step(id, seconds, command),
    cwd: "resources/native/go",
  });

// Every command of the gate that is not split, each run by one shard. The
// seconds are estimates of wall time and only steer the balance.
export const gateSteps = Object.freeze([
  step("release-preflight", 2, "node tooling/release-preflight.mjs"),
  step("toolchain", 2, "npm run check:toolchain"),
  step("typecheck", 30, "npm run typecheck"),
  step("lint", 15, "npm run lint"),
  step("format", 30, "npm run format:check"),
  step("architecture", 20, "npm run architecture"),
  step("runtime", 10, "npm run runtime:check"),
  step("docs", 15, "npm run docs:check"),
  step(
    "testops-python",
    60,
    "/usr/bin/python3 -B -m unittest discover -s tooling/testops -p test_*.py",
  ),
  step(
    "testops-node",
    30,
    "node --test --test-concurrency=1 --test-reporter=tap tooling/testops/catalog.test.mjs tooling/testops/languagegraph.test.mjs tooling/testops/iteration-witness.test.mjs",
  ),
  step(
    "vm-smoke-python",
    30,
    "/usr/bin/python3 -B -m unittest discover -s tooling/vm-smoke -p test_*.py",
  ),
  step(
    "vm-machine-python",
    10,
    "/usr/bin/python3 -B -m unittest discover -s tooling -p test_vm_machine.py",
  ),
  step(
    "vm-node",
    30,
    "node --test tooling/vm-smoke/vm-dev-controller.test.mjs tooling/vm-smoke/dev-artifact.test.mjs tooling/vm-smoke/inspect.test.mjs tooling/vm-smoke/import-dev.test.mjs tooling/vm-smoke/import-dev-final-publish.regression.mjs tooling/vm-smoke/entry.test.mjs tooling/vm-smoke/quit-proof.test.mjs tooling/vm-smoke/no-tunnel.test.mjs tooling/vm-e2e/driver.test.mjs tooling/vm-e2e/egress-probe.test.mjs tooling/vm-e2e/fixture-probe.test.mjs",
  ),
  step(
    "vm-entries",
    10,
    "node --experimental-vm-modules --test tooling/vm-e2e/driver-entries.synthetic.test.mjs tooling/vm-e2e/result-contract.test.mjs",
  ),
  step("secrets", 40, "./scripts/scan-secrets.sh"),
  step("generated-wire", 5, "node tooling/generate-desktop-wire.mjs --check"),
  step("go-imports", 30, "node tooling/check-go-architecture.mjs"),
  step("ts-architecture", 15, "node tooling/check-architecture.mjs"),
  step("root-go-vet", 90, "go vet ./..."),
  nestedStep("nested-go-vet", 15, "go vet ./..."),
  step("ingress-native", 150, "node tooling/check-ingress-native.mjs"),
  step(
    "protocol",
    60,
    "node node_modules/vitest/vitest.mjs run tests/contract/desktop-wire.test.ts tests/architecture/go-architecture.test.ts tests/architecture/ts-architecture.test.ts",
  ),
  step(
    "desktop-types",
    15,
    "node node_modules/typescript/bin/tsc --noEmit --project tooling/tsconfig.desktop-core.json",
  ),
  step("all-types", 30, "node node_modules/typescript/bin/tsc --noEmit"),
]);

// The two split commands of the gate. A Go lane gets the shard's packages of
// its module in place of `./...`; the TypeScript lane gets the shard's files.
export const goLanes = Object.freeze(
  [
    {
      ...step("go-root", 0, `go test -p=2 -race ${goRaceTimeout}`),
      module: "github.com/legrch/farol",
      prefix: "",
    },
    {
      ...nestedStep("go-native", 0, "go test -p=2 -race"),
      module: "farol.local/native",
      prefix: "resources/native/go/",
    },
  ].map((lane) => Object.freeze(lane)),
);
export const typescriptLane = step(
  "typescript",
  0,
  "node tooling/test-scopes.mjs --scope=cloud",
);

// Go packages run two at a time, and so do test files, so an item costs about
// half its own seconds of the shard's wall time.
const lanes = 2;
// Anything not listed below, a new package or file included.
export const defaultGoSeconds = 4;
export const defaultFileSeconds = 0.5;

// Seconds as recorded on the development Mac (Go and Vitest caches, 2026-12).
// `node tooling/cloud-verdict.mjs join` prints Linux figures to replace them.
export const goSeconds = Object.freeze({
  "apps/engine/boot/container": 30,
  "apps/engine/modules/chat/contracts/conversation": 6,
  "apps/engine/modules/chat/desktop/browser": 6,
  "apps/engine/modules/chat/desktop/turn": 21,
  "apps/engine/modules/chat/infra/native/fresh": 3,
  "apps/engine/modules/chat/infra/repos/admission": 6,
  "apps/engine/modules/chat/infra/repos/handoff": 71,
  "apps/engine/modules/chat/infra/repos/lifecycle": 3,
  "apps/engine/modules/chat/infra/result": 58,
  "apps/engine/modules/computer/desktop/settings": 3,
  "apps/engine/modules/computer/infra/lease": 4,
  "apps/engine/modules/computer/infra/peer/intent": 3,
  "apps/engine/modules/computer/infra/process": 13,
  "apps/engine/modules/computer/infra/repos/access": 14,
  "apps/engine/modules/computer/infra/repos/mutation": 41,
  "apps/engine/modules/release/domain": 15,
  "apps/engine/modules/release/infra/native/channel": 7,
  "apps/engine/modules/release/infra/native/desktop": 12,
  "apps/engine/modules/release/infra/native/execution": 5,
  "apps/engine/modules/release/infra/native/lock": 16,
  "apps/engine/modules/release/infra/native/move": 12,
  "apps/engine/modules/release/infra/native/probe": 6,
  "apps/engine/modules/release/infra/native/route": 12,
  "apps/engine/modules/release/infra/native/slot": 9,
  "apps/engine/modules/release/infra/native/tree": 37,
  "apps/engine/modules/release/infra/repos/journal": 3,
  "apps/engine/modules/task/app/services/selection": 5,
  "apps/engine/modules/task/app/services/workflow": 24,
  "apps/engine/modules/task/domain/registry": 5,
  "apps/engine/modules/task/infra/clients/codex": 5,
  "apps/engine/modules/task/infra/repos/registry": 7,
  "apps/engine/modules/task/infra/workflow": 4,
  "apps/engine/kernel/domain/fence": 3,
  // As measured on a hosted Linux machine.
  "tests/engine": 680,
  "tests/integration/command": 8,
  "tests/integration/computerroot": 8,
  "tests/integration/task": 20,
  "tests/native/computer": 4,
  "pkg/server": 12,
  "pkg/socket": 14,
});
export const fileSeconds = Object.freeze({
  "apps/desktop/configuration/connector.test.ts": 6,
  "src/modules/release/infra/native/reclaim.test.ts": 22,
  "tests/architecture/go-architecture.test.ts": 64,
  "tests/architecture/source-slicing.test.ts": 10,
  "tests/architecture/ts-architecture.test.ts": 6,
  "tests/contract/computer-core.test.ts": 18,
  "tests/contract/desktop-wire.test.ts": 38,
  "tests/integration/build-provenance.test.mjs": 12,
  "tests/integration/chatgpt-route.test.ts": 17,
  "tests/integration/codex-task-title.test.ts": 6,
  "tests/integration/dev-core-resources.test.mjs": 7,
  "tests/integration/dev-terminal-drain.test.mjs": 5,
  "tests/integration/evidence-observe.test.mjs": 5,
  "tests/integration/farol-model-lifecycle.test.ts": 9,
  "tests/integration/farol-model-sealed-body.test.ts": 10,
  "tests/integration/github-update-local-archive.test.ts": 3,
  "tests/integration/product-configuration.test.ts": 15,
  "tests/integration/promotion-obligations.test.mjs": 5,
  "tests/integration/route-b-provider-assembly.test.ts": 5,
  "tests/integration/secure-mcp-connector-process-group.test.ts": 3,
  "tests/integration/source-identity.test.mjs": 4,
  "tests/integration/source-privacy.test.mjs": 10,
  "tests/integration/task-model-discovery.test.ts": 6,
  "tests/tooling/install-release.test.mjs": 114,
  "tests/tooling/owner-preview-artifact.test.mjs": 4,
  "tests/unit/launch-snapshot-registration.test.mjs": 4,
  "tests/unit/operations-outcomes.test.ts": 5,
  "tests/unit/owner-beta-update-pair.test.mjs": 13,
  // As measured on a hosted Linux machine. The first two are a part's longest
  // work by far, so they must not meet in one.
  "tests/integration/update-kills.test.ts": 340,
  "tests/renderer/window-refusals.test.tsx": 390,
  "apps/desktop/core/host.test.ts": 30,
  "apps/desktop/provider/probe.test.ts": 14,
  "apps/desktop/runtime/route.test.ts": 17,
  "src/modules/chat/infra/native/proxy.test.ts": 22,
  "tests/hunt/report-evidence.test.mjs": 8,
  "tests/integration/closed-preview-repair.test.mjs": 33,
  "tests/integration/native-preview-admission.test.mjs": 2,
  "tests/integration/owner-protection.test.mjs": 4,
  "tests/integration/preview-retirement.test.mjs": 18,
  "tests/unit/farol-model-report-identity.test.mjs": 4,
  "tests/unit/go-backend-build.test.mjs": 25,
  "tests/unit/operations-log.test.ts": 13,
  "tests/contract/operations-delta.test.ts": 39,
  "tests/integration/engine-kills.test.ts": 149,
});

function laneOf(name) {
  const lane = goLanes.find(
    ({ module }) => name === module || name.startsWith(module + "/"),
  );
  if (!lane) throw Error("CLOUD_PACKAGE_UNKNOWN:" + name);
  return lane;
}

/** The directory of a Go package, the name weights and reports use. */
export function packageDirectory(name) {
  const lane = laneOf(name);
  return lane.prefix + (name.slice(lane.module.length + 1) || ".");
}

function distinct(values, code) {
  if (!Array.isArray(values) || values.length === 0) throw Error(code);
  if (new Set(values).size !== values.length) throw Error(code);
  return [...values].sort();
}

// Longest first onto the lightest shard; names break ties, so every machine
// computes the same split from the same commit.
export function planShards({ packages, files, shards = defaultShards }) {
  if (!Number.isInteger(shards) || shards < 1 || shards > maximumShards)
    throw Error("CLOUD_SHARD_COUNT_INVALID");
  const items = [
    ...gateSteps.map((item) => ({
      kind: "step",
      name: item.id,
      seconds: item.seconds,
    })),
    ...distinct(packages, "CLOUD_PACKAGES_INVALID").map((name) => ({
      kind: "package",
      name,
      seconds: (goSeconds[packageDirectory(name)] ?? defaultGoSeconds) / lanes,
    })),
    ...distinct(files, "CLOUD_FILES_INVALID").map((name) => ({
      kind: "file",
      name,
      seconds: (fileSeconds[name] ?? defaultFileSeconds) / lanes,
    })),
  ].sort(
    (a, b) =>
      b.seconds - a.seconds || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0),
  );
  const loads = Array.from({ length: shards }, () => ({
    seconds: 0,
    items: [],
    kinds: new Set(),
  }));
  const left = {};
  for (const item of items) left[item.kind] = (left[item.kind] ?? 0) + 1;
  for (const item of items) {
    // main's judge refuses a shard without all three kinds of work, so the last
    // items of a kind go to the shards that still lack it.
    const lacking = loads.filter((load) => !load.kinds.has(item.kind));
    const open = left[item.kind]-- <= lacking.length ? lacking : loads;
    const lightest = open.reduce((best, load) =>
      load.seconds < best.seconds ? load : best,
    );
    lightest.seconds += item.seconds;
    lightest.items.push(item);
    lightest.kinds.add(item.kind);
  }
  const names = (load, kind) =>
    load.items
      .filter((item) => item.kind === kind)
      .map((item) => item.name)
      .sort();
  const split = loads.map((load) => {
    if (load.kinds.size !== 3) throw Error("CLOUD_SHARD_EMPTY");
    const steps = new Set(names(load, "step"));
    const own = names(load, "package");
    return {
      steps: gateSteps.filter((item) => steps.has(item.id)).map((i) => i.id),
      go: Object.fromEntries(
        goLanes.map((lane) => [
          lane.id,
          own.filter((name) => laneOf(name) === lane),
        ]),
      ),
      files: names(load, "file"),
      seconds: Math.round(load.seconds),
    };
  });
  const digest = createHash("sha256")
    .update(
      JSON.stringify(
        split.map(({ steps, go, files: own }) => [steps, go, own]),
      ),
    )
    .digest("hex")
    .slice(0, 16);
  return { shards: split, digest };
}

/** The result ids one shard of a plan must finish. */
export function assignedIds(shard) {
  return [
    ...shard.steps,
    ...goLanes.filter((lane) => shard.go[lane.id].length).map((l) => l.id),
    ...(shard.files.length ? [typescriptLane.id] : []),
  ];
}
