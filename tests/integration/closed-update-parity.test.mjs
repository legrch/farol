import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

// The old side of tests/fixtures/closed-update-parity.json: what
// tooling/supervised-update-controller.mjs does in each scenario. The Go side
// is apps/engine/modules/release/app/services/delivery/delivery_test.go.
//
// What the doubles do not prove: the predecessor, lease, package verification,
// backup, slot observer, update runtime and helper are all doubles. Only the
// archive and the update records are real files, in a disposable directory.
// Nothing here is native macOS evidence, and no app, installed slot or profile
// is touched. A fact the doubled runtime would have decided is null: the
// records it writes, and whether a second run is admitted after it.
const ports = vi.hoisted(() => ({
  capture: vi.fn(),
  create: vi.fn(),
  acquire: vi.fn(),
  release: vi.fn(),
  lease: vi.fn(),
  obligations: vi.fn(),
  resources: vi.fn(),
  backup: vi.fn(),
  slot: vi.fn(),
  observe: vi.fn(),
  ready: vi.fn(),
  goCore: vi.fn(),
}));
vi.mock("../../tooling/supervised-update-go-core.mjs", () => ({
  selectSupervisedGoCore: ports.goCore,
}));
vi.mock("../../apps/desktop/update/predecessor.ts", () => ({
  captureInstalledPredecessor: ports.capture,
}));
vi.mock("../../apps/desktop/update/runtime.ts", () => ({
  createSupervisedInstalledUpdateRuntime: ports.create,
  observeSupervisedReadyUpdate: ports.ready,
}));
vi.mock("../../apps/desktop/update/lease.ts", () => ({
  acquirePromotionLease: ports.acquire,
  releasePromotionLease: ports.release,
  verifyPromotionLease: ports.lease,
}));
vi.mock(
  "../../src/modules/release/infra/native/helper.ts",
  async (original) => ({
    ...(await original()),
    installedFarolSlot: ports.slot,
  }),
);
vi.mock("../../tooling/promotion-obligations.mjs", async (original) => ({
  ...(await original()),
  activationObligations: ports.obligations,
}));
vi.mock("../../tooling/supervised-update-resources.mjs", () => ({
  captureSupervisedUpdateResources: ports.resources,
}));
vi.mock("../../tooling/supervised-update-backup.mjs", () => ({
  preserveClosedInstalledPair: ports.backup,
}));
vi.mock("../../tooling/update-slot-observer.mjs", () => ({
  observeUpdateSlot: ports.observe,
}));
import { runSupervisedUpdate } from "../../tooling/supervised-update-controller.mjs";

const table = JSON.parse(
  await fs.readFile(
    new URL("../fixtures/closed-update-parity.json", import.meta.url),
    "utf8",
  ),
);
const builds = {
  source: {
    version: "0.1.11-owner.beta.1",
    buildId: "1".repeat(64),
    digest: "2".repeat(64),
  },
  target: {
    version: "0.2.0-owner.beta.2",
    buildId: "3".repeat(64),
    digest: "4".repeat(64),
  },
  other: {
    version: "0.2.0-owner.beta.3",
    buildId: "5".repeat(64),
    digest: "6".repeat(64),
  },
};
const archive = Buffer.from("synthetic archive fixture only");
const replaced = Buffer.alloc(archive.length, 0x7f);
const completion = {
  code: 0,
  signal: null,
  protocolError: null,
  terminal: { phase: "verified", error: null },
};

// What each scenario does to the doubles. A returned function removes the
// disturbance again, never an update record and never the slot.
const scenarios = {
  "replacement-succeeds": () => {},
  "target-not-newer": ({ input }) => {
    const { version } = builds.source;
    input.expected.version = version;
    input.manifest.version = version;
    input.manifest.archiveName = `Farol-${version}-darwin-arm64.zip`;
  },
  "slot-already-target": ({ world }) => {
    world.slot = "target";
  },
  "archive-digest-mismatch": async ({ input }) => {
    await fs.writeFile(input.archivePath, replaced);
    return () => fs.writeFile(input.archivePath, archive);
  },
  "archive-replaced-before-use": ({ input, resource }) => {
    resource.verify
      .mockResolvedValueOnce(true)
      .mockImplementationOnce(async () => {
        await fs.writeFile(input.archivePath, replaced);
        return true;
      });
    return () => fs.writeFile(input.archivePath, archive);
  },
  "ready-present": () => {},
  "ready-named-for-replacement": ({ input, runtime }) => {
    input.replaceReady = {
      recordSha256: "a".repeat(64),
      buildId: "b".repeat(64),
    };
    ports.ready.mockResolvedValue(true);
    runtime.snapshot.mockReturnValueOnce({
      phase: "ready",
      version: "old",
      blockedBy: null,
    });
  },
  "download-pending-left": () => {},
  "ready-exchange-left": () => {},
  "retiring-record-left": () => {},
  "slot-changed-after-preparation": ({ world }) => {
    world.afterStage = () => {
      world.slot = "other";
    };
    world.restart = () => {};
  },
  "helper-refuses-before-effect": ({ world }) => {
    world.restart = () => {};
    world.view = { phase: "ready", blockedBy: "UPDATE_HELPER_REFUSED" };
    world.completion = {
      ...completion,
      code: 70,
      terminal: { phase: "refused", error: "PRECONDITION" },
    };
  },
  "helper-ack-incomplete": ({ world }) => {
    world.restart = () => {};
    world.view = { phase: "failed", recoveryRequired: true };
    world.completion = {
      ...completion,
      code: 79,
      protocolError: "incomplete_ack",
      terminal: null,
    };
  },
  "helper-channel-not-closed": ({ world }) => {
    world.restart = () => {};
    world.completion = new Promise(() => {});
    // Shorten only the controller's own five-minute bound.
    const wait = globalThis.setTimeout;
    vi.spyOn(globalThis, "setTimeout").mockImplementation(
      (callback, ms, ...rest) =>
        wait(callback, ms === 300_000 ? 5 : ms, ...rest),
    );
  },
  "lost-reply-after-effect": ({ world }) => {
    world.completion = {
      ...completion,
      protocolError: "lost_terminal",
      terminal: null,
    };
  },
  "live-predecessor": () => {},
  "progress-reports": () => {},
  // The absent run marker is an ENOENT of the original owner.
  "application-already-closed": ({ world }) => {
    world.running = false;
  },
};

let root;
afterEach(async () => {
  vi.restoreAllMocks();
  if (root) await fs.rm(root, { recursive: true, force: true });
  root = undefined;
});

async function drive(row) {
  for (const mock of Object.values(ports)) mock.mockReset();
  root = await fs.mkdtemp(
    path.join(await fs.realpath(os.tmpdir()), "farol-update-parity-"),
  );
  const owner = os.userInfo();
  vi.spyOn(os, "userInfo").mockReturnValue({ ...owner, homedir: root });
  const manifest = {
    schema: "farol.github-release/1",
    repository: "legrch/farol",
    channel: "owner-beta",
    product: "Farol",
    bundleId: "io.github.legrch.farol",
    version: builds.target.version,
    buildVersion: "16",
    sourceCommit: "a".repeat(40),
    sourceTreeDigest: "b".repeat(64),
    buildId: builds.target.buildId,
    artifactSha256: builds.target.digest,
    archiveSha256: createHash("sha256").update(archive).digest("hex"),
    archiveName: `Farol-${builds.target.version}-darwin-arm64.zip`,
    archiveSize: archive.length,
    platform: "darwin",
    arch: "arm64",
    signing: "unsigned",
    notarized: false,
    sourceDirty: false,
  };
  const input = {
    appPath: path.join(root, "candidate/Farol.app"),
    artifactFile: path.join(root, "candidate/artifact.json"),
    expected: Object.fromEntries(
      [
        "version",
        "buildVersion",
        "buildId",
        "sourceCommit",
        "sourceTreeDigest",
        "artifactSha256",
      ].map((key) => [key, manifest[key]]),
    ),
    expectedSource: { ...builds.source },
    archivePath: path.join(root, "candidate.zip"),
    manifest,
    recoveryParent: path.join(root, "recovery"),
  };
  await fs.writeFile(input.archivePath, archive, { mode: 0o600 });
  await fs.mkdir(input.recoveryParent, { mode: 0o700 });
  const records = path.join(
    root,
    "Library/Application Support/io.github.legrch.farol/installed-updates",
  );
  await fs.mkdir(records, { recursive: true, mode: 0o700 });
  for (const name of row.seed ?? [])
    await fs.writeFile(path.join(records, name), "original", { mode: 0o600 });

  const world = {
    slot: "source",
    running: true,
    quits: 0,
    view: null,
    completion,
    afterStage: () => {},
    restart: () => {
      world.slot = "target";
    },
  };
  ports.slot.mockReturnValue(path.join(root, "Applications/Farol.app"));
  ports.observe.mockImplementation(async () => builds[world.slot]);
  ports.capture.mockImplementation(async () => {
    if (!world.running)
      throw Object.assign(new Error("no run marker"), { code: "ENOENT" });
    return {
      original: {
        pid: 4321,
        processStart: "exact original",
        startedAt: "2026-10-06T00:00:00.000Z",
      },
      requestQuit: async () => {
        world.quits++;
        world.running = false;
      },
      observeClosed: async () => {
        if (world.running) throw new Error("UPDATE_PREDECESSOR_STILL_PRESENT");
        return { quitDigest: "c".repeat(64) };
      },
    };
  });
  ports.acquire.mockResolvedValue({ file: "owned-lease-fixture" });
  ports.lease.mockResolvedValue(true);
  ports.release.mockResolvedValue(undefined);
  ports.ready.mockResolvedValue(false);
  ports.obligations.mockResolvedValue({
    obligations: [],
    unreadable: [],
    changed: [],
    drained: true,
  });
  const resource = { app: input.appPath, verify: vi.fn(async () => true) };
  ports.resources.mockResolvedValue(resource);
  ports.goCore.mockReturnValue({ goCoreArtifact: {}, goCoreBuild: {} });
  ports.backup.mockResolvedValue({
    root: "private-copy",
    profileDigest: "d".repeat(64),
    verify: async () => true,
  });
  let view = { phase: "idle" };
  let options;
  const runtime = {
    initialize: async () => {},
    prepareLocal: vi.fn(async () => {
      view = {
        phase: "ready",
        version: builds.target.version,
        blockedBy: null,
      };
      world.afterStage();
    }),
    restart: vi.fn(async () => {
      options.observeHelper({
        operationId: "e".repeat(32),
        pid: 6789,
        completion: Promise.resolve(world.completion),
      });
      world.restart();
      view = world.view ?? {
        phase: "applying",
        version: builds.target.version,
      };
    }),
    snapshot: vi.fn(() => view),
    close: async () => {},
  };
  ports.create.mockImplementation(async (value) => {
    options = value;
    return runtime;
  });
  const restore = await scenarios[row.id]({ input, world, resource, runtime });

  const run = async (publish) => {
    try {
      return await runSupervisedUpdate(input, publish);
    } catch (error) {
      // Only input validation throws; it precedes every port.
      expect(ports.capture).not.toHaveBeenCalled();
      return { status: "blocked", code: error.message, backup: null };
    }
  };
  const statuses = [];
  const result = await run((report) => statuses.push(report.status));
  const reached = ports.create.mock.calls.length > 0;
  const facts = {
    outcome: {
      verified_closed: "done",
      blocked: "refused",
      unknown: "unknown",
    }[result.status],
    code: result.code,
    slot: world.slot,
    closed: !world.running,
    records: reached ? null : (await fs.readdir(records)).sort(),
    backup: result.backup !== null,
    launches: runtime.restart.mock.calls.length,
    quits: world.quits,
    repeat: null,
  };
  if ("progress" in row.old) facts.progress = statuses.includes("prepared");
  // A second supervisor run, with the application open again. The slot alone
  // refuses it once it holds the target; otherwise the runtime would decide.
  if (!reached || world.slot === "target") {
    await restore?.();
    world.running = true;
    await run();
    facts.repeat = runtime.restart.mock.calls.length > facts.launches;
  }
  // What only the doubled runtime decided is not evidence of the old stack.
  for (const key of row.doubled ?? []) facts[key] = null;
  return facts;
}

describe("closed update parity: old controller (doubled lifecycle)", () => {
  it("has a scenario for every table row and a row for every scenario", () => {
    expect(table.rows.map((row) => row.id)).toEqual(Object.keys(scenarios));
  });

  it.each(table.rows)("$id: the verdict matches the two columns", (row) => {
    // Only a fact that one side cannot observe is left out.
    const differing = Object.keys(row.old).filter(
      (key) =>
        row.old[key] !== null &&
        row.go[key] !== null &&
        JSON.stringify(row.old[key]) !== JSON.stringify(row.go[key]),
    );
    if (row.old.outcome !== "unknown" && row.old.code !== row.go.code)
      differing.push("code");
    expect(["same", "differs"]).toContain(row.verdict);
    expect(differing.length > 0).toBe(row.verdict === "differs");
    if (row.verdict === "differs") expect(row.note).toBeTruthy();
  });

  it.each(table.rows)("$id: $title", async (row) => {
    expect(await drive(row)).toEqual(row.old);
  });
});
