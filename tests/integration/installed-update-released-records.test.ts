// What installed Farol v0.5.29 to v0.5.34 left on disk, given to the present
// code: each record is read as those versions read it, or refused with a closed
// code, and a damaged one never reads as "nothing happened".
//
// The records are in tests/fixtures/update-released-records.json. Real here: the
// record files, their readers, the recovery and the reclaim of extractions.
// Doubled: the process table, the measured builds, the archive's verification,
// the helper and GitHub. This says nothing about a real helper or a real `ps`.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import fs from "node:fs/promises";
import { createHash } from "node:crypto";
import os from "node:os";
import path from "node:path";
import {
  BuildIdentitySchema,
  canonicalBuildIdentityPayload,
} from "../../src/pkg/build-info/identity";
import { InstalledUpdater } from "../../src/modules/release/app/installed";
import corpus from "../fixtures/update-released-records.json";

const mocks = vi.hoisted(() => ({
  discover: vi.fn(),
  download: vi.fn(),
  verify: vi.fn(),
  reclaimArchive: vi.fn(),
  discardPackage: vi.fn(),
  helper: vi.fn(),
  exec: vi.fn(),
  captureExecution: vi.fn(),
}));
vi.mock("../../apps/desktop/update/execution", () => ({
  captureInstalledExecutionSnapshot: mocks.captureExecution,
}));
vi.mock("node:child_process", async (original) => ({
  ...(await original<typeof import("node:child_process")>()),
  execFile: Object.assign((...args: unknown[]) => mocks.exec(...args), {
    [Symbol.for("nodejs.util.promisify.custom")]: (...args: unknown[]) =>
      mocks.exec(...args),
  }),
}));
vi.mock("../../src/modules/release/app/github-release", async (original) => ({
  ...(await original<
    typeof import("../../src/modules/release/app/github-release")
  >()),
  discoverGithubUpdate: mocks.discover,
  downloadAndVerifyGithubUpdate: mocks.download,
}));
vi.mock("../../src/modules/release/infra/native/transport", () => ({
  createGithubUpdateTransport: () => ({
    verifyPackage: mocks.verify,
    cancelPending: vi.fn(),
    reclaimRetained: mocks.reclaimArchive,
  }),
}));
vi.mock("../../src/modules/release/infra/native/verifier", async () => {
  const { reclaimExtractions } =
    await import("../../src/modules/release/infra/native/reclaim");
  return {
    createUpdatePackageVerifier: () => ({
      discard: mocks.discardPackage,
      reclaimAbandoned: reclaimExtractions,
    }),
  };
});
vi.mock("../../src/modules/release/infra/native/helper", async (original) => ({
  ...(await original<
    typeof import("../../src/modules/release/infra/native/helper")
  >()),
  startInstalledUpdateHelper: mocks.helper,
}));
import {
  composeInstalledUpdates,
  type InstalledUpdateRuntimeOptions,
} from "../../apps/desktop/update/runtime";
import { installedSlotBindingBytes } from "../../src/modules/release/infra/native/helper";

type Name = keyof typeof corpus.records;
type Build = Readonly<{ digest: string; version: string; buildId: string }>;

function identity(version: string, buildVersion: string, digit: string) {
  const build = BuildIdentitySchema.parse({
    schema: 1,
    product: "Farol",
    bundleId: "io.github.legrch.farol",
    buildId: "9".repeat(64),
    version,
    updateChannel: "github-stable",
    buildVersion,
    builtAt: "2026-11-30T00:00:00.000Z",
    sourceCommit: digit.repeat(40),
    sourceTreeDigest: digit.repeat(64),
    sourceDirty: false,
  });
  build.buildId = createHash("sha256")
    .update(canonicalBuildIdentityPayload(build))
    .digest("hex");
  return build;
}
const builds = {
  source: identity("0.5.34", "89", "1"),
  target: identity("0.5.35", "90", "a"),
};
const installedBuild = (side: "source" | "target"): Build => ({
  digest: (side === "source" ? "f" : "d").repeat(64),
  version: builds[side].version,
  buildId: builds[side].buildId,
});
const operationId = "7".repeat(32);
const downloadId = "6".repeat(32);
const operation = {
  operationId,
  source: installedBuild("source"),
  target: installedBuild("target"),
};
const HELPER = corpus.parts["<helper>"];
const PRODUCER = corpus.parts["<producer>"];
const REUSED = "Tue Dec  1 08:00:00 2026";

let root: string;
let slot: string;
let userData: string;
let updates: string;
/** Which build is in the slot, and so which build runs. */
let side: "source" | "target";
/** What `ps` prints for a pid. A pid that is not here is cleanly absent. */
let processes: Map<number, string>;
let words: Record<string, string>;

const file = (name: string) => path.join(updates, name);
const stage = () => file(`download-${downloadId}`);
const operationRoot = () => file(operationId);
const exists = (name: string) =>
  fs.lstat(name).then(
    () => true,
    () => false,
  );

function filled(value: unknown): unknown {
  if (typeof value === "string") {
    const part = (corpus.parts as Record<string, unknown>)[value];
    if (part !== undefined) return filled(part);
    if (!/^<.+>$/u.test(value)) return value;
    const word = words[value];
    if (word === undefined) throw new Error(`no value for ${value}`);
    return word;
  }
  if (value === null || typeof value !== "object") return value;
  return Object.fromEntries(
    Object.entries(value).map(([key, item]) => [key, filled(item)]),
  );
}
/** The record as the released writer put it on the disk. */
const text = (name: Name) =>
  `${JSON.stringify(filled(corpus.records[name]))}\n`;
const put = (name: string, content: string) =>
  fs.writeFile(name, content, { mode: 0o600 });
const write = (name: string, record: Name) => put(file(name), text(record));
const read = (name: string) => fs.readFile(name, "utf8");

/** The folder of a download, which its record names by inode. */
async function downloaded() {
  await fs.mkdir(stage(), { mode: 0o700 });
  await fs.writeFile(path.join(stage(), "part"), "bytes");
  const seen = await fs.lstat(stage(), { bigint: true });
  words["<dev>"] = String(seen.dev);
  words["<ino>"] = String(seen.ino);
  words["<birthtimeNs>"] = String(seen.birthtimeNs);
}
/** The folder of an operation with its slot binding, and a copy if asked. */
async function operated(copy = false) {
  await fs.mkdir(operationRoot(), { mode: 0o700 });
  await fs.writeFile(
    path.join(operationRoot(), "slot-binding.json"),
    installedSlotBindingBytes(operation, "legacy"),
    { mode: 0o600 },
  );
  if (copy) await fs.mkdir(path.join(operationRoot(), "staged.app"));
}
const journal = () => path.join(operationRoot(), "journal.json");

type Ports = Parameters<Parameters<typeof composeInstalledUpdates>[1]>[0];
async function launch() {
  let ports: Ports | undefined;
  const options: InstalledUpdateRuntimeOptions = {
    helperLifetime: { available: () => true, retain: async () => undefined },
    directory: path.join(slot, "Contents/Resources/app"),
    userData,
    build: builds[side],
    goCoreArtifact: {
      schema: "farol-core-artifact/1",
      build: {
        buildId: builds[side].buildId,
        sourceSHA: builds[side].sourceCommit,
        sourceTreeDigest: builds[side].sourceTreeDigest,
        platform: { goos: "darwin", goarch: "arm64" },
      },
      binary: { path: "farol-backend", size: 128, sha256: "a".repeat(64) },
    },
    copyApp: async () => undefined,
    physicalFiles: fs,
    removeDirectory: (directory: string, force: boolean) =>
      fs.rm(directory, { recursive: true, force }),
    acquireAdmission: async () => ({
      ok: true as const,
      release: async () => undefined,
    }),
    quit: vi.fn(),
    publish: vi.fn(),
  };
  const updater = await composeInstalledUpdates(options, (given) => {
    ports = given;
    return new InstalledUpdater(given);
  });
  if (!updater || !ports) throw new Error("no updater was composed");
  return { updater, ports };
}
/** One launch of Farol, up to the end of its recovery. */
async function recovered() {
  const { updater } = await launch();
  await updater.initialize();
  const view = updater.snapshot();
  await updater.close();
  return view;
}
/** No update effect was started, asked for or repeated. */
function nothingStarted() {
  expect(mocks.verify).not.toHaveBeenCalled();
  expect(mocks.helper).not.toHaveBeenCalled();
  expect(mocks.download).not.toHaveBeenCalled();
  expect(mocks.discover).not.toHaveBeenCalled();
  expect(mocks.reclaimArchive).not.toHaveBeenCalled();
}
const blocked = (code: string) => ({
  phase: "failed",
  code,
  recoveryRequired: true,
});

beforeEach(async () => {
  vi.resetAllMocks();
  side = "source";
  processes = new Map();
  root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-released-records-")),
  );
  vi.spyOn(os, "userInfo").mockReturnValue({ ...os.userInfo(), homedir: root });
  vi.spyOn(console, "warn").mockImplementation(() => undefined);
  slot = path.join(root, "Applications/Farol.app");
  userData = path.join(
    root,
    "Library/Application Support/io.github.legrch.farol",
  );
  updates = path.join(userData, "installed-updates");
  await fs.mkdir(slot, { recursive: true });
  await fs.mkdir(userData, { recursive: true, mode: 0o700 });
  await fs.mkdir(updates, { mode: 0o700 });
  words = {
    "<product>": builds.target.product,
    "<bundleId>": builds.target.bundleId,
    "<archiveName>": `Farol-${builds.target.version}-darwin-arm64.zip`,
    "<targetCommit>": builds.target.sourceCommit,
    "<targetTree>": builds.target.sourceTreeDigest,
    "<targetBuildId>": builds.target.buildId,
    "<targetDigest>": operation.target.digest,
    "<sourceBuildId>": builds.source.buildId,
    "<sourceDigest>": operation.source.digest,
    "<archiveDigest>": "e".repeat(64),
    "<operationId>": operationId,
    "<operationRoot>": operationRoot(),
    "<downloadId>": downloadId,
    "<handle>": path.join(
      stage(),
      "github-updates/3f0c4a52-8d1e-4b6f-9a37-5c2e71d80b94.zip",
    ),
  };
  await put(
    `${slot}.receipt.json`,
    JSON.stringify({
      schema: "farol.promotion-plan/1",
      operation: "applied",
      product: "Farol",
      version: builds.source.version,
      sourceCommit: builds.source.sourceCommit,
      sourceTreeDigest: builds.source.sourceTreeDigest,
      sourceDirty: false,
      artifactSha256: operation.source.digest,
      source: path.join(root, "accepted-package/Farol.app"),
      destination: slot,
      receipt: `${slot}.receipt.json`,
      overwrite: false,
      legacyMutation: false,
      activation: { userData, drained: true, obligations: [] },
      verifiedDestinationSha256: operation.source.digest,
    }),
  );
  mocks.captureExecution.mockImplementation(async (input) => ({
    app: path.join(userData, "private-execution/Farol.app"),
    directory: path.join(userData, "private-execution"),
    executable: path.join(userData, "private-execution/farol"),
    digest: input.expectedDigest,
    recheck: async () => undefined,
  }));
  mocks.exec.mockImplementation(async (program: string, args: string[]) => {
    if (program !== "/bin/ps")
      return { stdout: JSON.stringify(installedBuild(side)), stderr: "" };
    const start = processes.get(Number(args[1]));
    if (start === undefined)
      throw Object.assign(new Error("exit 1"), {
        code: 1,
        stdout: "",
        stderr: "",
      });
    return { stdout: `${start}\n`, stderr: "" };
  });
  mocks.verify.mockImplementation(async (_handle, manifest) => ({
    ok: true,
    value: {
      identity: { ...manifest, updateChannel: "github-stable" },
      stagedAppPath: path.join(root, "verified/Farol.app"),
      stagingRoot: path.join(root, "verified"),
    },
  }));
  mocks.discardPackage.mockResolvedValue(undefined);
  mocks.reclaimArchive.mockResolvedValue({ ok: true, value: undefined });
  mocks.discover.mockImplementation(async () => ({
    ok: true,
    value: { manifest: filled("<manifest>") },
  }));
});
afterEach(async () => {
  vi.restoreAllMocks();
  await fs.rm(root, { recursive: true, force: true });
});

describe("a downloaded update that a released version left ready", () => {
  it.each([
    ["ready", undefined],
    ["ready with notes", "A clearer Setup."],
    ["ready, helper refused", undefined],
  ] as const)(
    "offers it again after one verification: %s",
    async (name, notes) => {
      await downloaded();
      await write("ready.json", name);
      const view = await recovered();
      expect(view).toMatchObject({ phase: "ready", version: "0.5.35" });
      expect("notes" in view ? view.notes : undefined).toBe(notes);
      expect(mocks.verify).toHaveBeenCalledTimes(1);
      expect(mocks.verify.mock.calls[0]![0]).toBe(words["<handle>"]);
      expect(await read(file("ready.json"))).toBe(text(name));
      expect(mocks.helper).not.toHaveBeenCalled();
    },
  );

  it.each([
    "ready, copy being prepared",
    "ready, helper refused, copy still there",
  ] as const)(
    "takes the unfinished copy away and offers it again: %s",
    async (name) => {
      await downloaded();
      await operated(true);
      await write("ready.json", name);
      expect(await recovered()).toMatchObject({ phase: "ready" });
      expect(await exists(path.join(operationRoot(), "staged.app"))).toBe(
        false,
      );
      const left = JSON.parse(await read(file("ready.json")));
      expect(left).toMatchObject({ operation: null, downloadId });
      expect(left).not.toHaveProperty("preparation");
      expect(mocks.helper).not.toHaveBeenCalled();
    },
  );
});

describe("an operation that a released version handed to its helper", () => {
  it.each(["ready, helper without its start", "ready, helper named"] as const)(
    "is settled by what is installed once the helper is gone: %s",
    async (name) => {
      await downloaded();
      await operated();
      await write("ready.json", name);
      await put(journal(), text("journal, prepared"));
      expect(await recovered()).toMatchObject({
        phase: "failed",
        code: "UPDATE_ROLLED_BACK",
        recoveryRequired: false,
      });
      expect(await exists(file("ready.json"))).toBe(false);
      const receipt = JSON.parse(await read(file("last-update.json")));
      expect(receipt).toMatchObject({
        operation,
        phase: "rolled_back",
        runningBuildId: builds.source.buildId,
      });
      // What the released version kept with the update is kept with its receipt.
      expect(receipt.notes).toBe(
        (corpus.records[name] as { notes?: string }).notes,
      );
      expect(mocks.verify).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
    },
  );

  it("is completed when the new release is installed and runs", async () => {
    side = "target";
    await downloaded();
    await operated();
    await write("ready.json", "ready, helper named");
    await put(journal(), text("journal, completed"));
    expect(await recovered()).toMatchObject({ phase: "idle" });
    expect(await exists(file("ready.json"))).toBe(false);
    expect(JSON.parse(await read(file("last-update.json")))).toMatchObject({
      phase: "completed",
      notes: "A clearer Setup.",
      runningBuildId: builds.target.buildId,
    });
    expect(mocks.helper).not.toHaveBeenCalled();
  });

  it.each([
    ["receipt, completed", "journal, completed", "target"],
    ["receipt, rolled back", null, "source"],
  ] as const)(
    "is left as settled, byte for byte: %s",
    async (name, phase, installed) => {
      side = installed;
      await downloaded();
      await operated();
      await write("last-update.json", name);
      if (phase) await put(journal(), text(phase));
      for (let start = 0; start < 2; start++) {
        expect(await recovered()).toMatchObject({ phase: "idle" });
        expect(await read(file("last-update.json"))).toBe(text(name));
      }
      nothingStarted();
    },
  );
});

describe("the restore of an earlier release that a released version began", () => {
  beforeEach(async () => {
    side = "target";
    await downloaded();
    await operated();
    await write("last-update.json", "receipt, completed");
    await put(journal(), text("journal, completed"));
  });

  it.each([
    "restore, helper without its start",
    "restore, helper named",
  ] as const)(
    "is closed as not done once its helper is gone: %s",
    async (name) => {
      await write("restore-pending.json", name);
      expect(await recovered()).toMatchObject({ phase: "idle" });
      expect(await exists(file("restore-pending.json"))).toBe(false);
      expect(
        JSON.parse(await read(path.join(operationRoot(), "restore-exit.json"))),
      ).toMatchObject({
        schema: "farol.update-refusal/1",
        code: "helper_exited_without_journal_change",
      });
      nothingStarted();
    },
  );

  it("is closed when its helper was never started", async () => {
    await write("restore-pending.json", "restore, never started");
    expect(await recovered()).toMatchObject({ phase: "idle" });
    expect(await exists(file("restore-pending.json"))).toBe(false);
    expect(await read(file("last-update.json"))).toBe(
      text("receipt, completed"),
    );
    nothingStarted();
  });

  // Today's behaviour, not a wish: see the window of the helper below.
  it("stays blocked when no record names its helper", async () => {
    await write("restore-pending.json", "restore, helper wanted");
    for (let start = 0; start < 2; start++)
      expect(await recovered()).toMatchObject(
        blocked("UPDATE_HELPER_EXIT_UNCONFIRMED"),
      );
    expect(await read(file("restore-pending.json"))).toBe(
      text("restore, helper wanted"),
    );
    nothingStarted();
  });
});

describe("a download that a released version did not finish", () => {
  it.each(["download, transferring", "download, verifying"] as const)(
    "is reported as interrupted once its producer is gone: %s",
    async (name) => {
      await downloaded();
      await write("download-pending.json", name);
      const intent = JSON.parse(text(name));
      expect(await recovered()).toMatchObject({
        phase: "failed",
        code: "UPDATE_DOWNLOAD_INTERRUPTED",
        recoveryRequired: false,
      });
      expect(await exists(stage())).toBe(false);
      expect(await exists(file("download-pending.json"))).toBe(false);
      expect(
        JSON.parse(await read(file("last-interrupted-download.json"))),
      ).toMatchObject({ intent, outcome: "producer-ended-stage-removed" });
      nothingStarted();
    },
  );

  it("is reported as interrupted when its folder was never named", async () => {
    await fs.mkdir(stage(), { mode: 0o700 });
    await write("download-pending.json", "download, folder not yet named");
    expect(await recovered()).toMatchObject({
      code: "UPDATE_DOWNLOAD_INTERRUPTED",
      recoveryRequired: false,
    });
    expect(await exists(stage())).toBe(false);
    nothingStarted();
  });

  it("stays when its record names no producer", async () => {
    const name = "download of an older version, no producer";
    await write("download-pending.json", name);
    expect(await recovered()).toMatchObject(
      blocked("UPDATE_STAGING_OUTCOME_UNKNOWN"),
    );
    expect(await read(file("download-pending.json"))).toBe(text(name));
    nothingStarted();
  });

  it.each([
    ["the producer itself", PRODUCER.processStart],
    ["another program with its number", REUSED],
  ])("stays while the pid belongs to %s", async (_name, start) => {
    processes.set(PRODUCER.pid, start);
    await downloaded();
    await write("download-pending.json", "download, transferring");
    expect(await recovered()).toMatchObject(
      blocked("UPDATE_STAGING_OUTCOME_UNKNOWN"),
    );
    expect(await exists(path.join(stage(), "part"))).toBe(true);
    expect(await read(file("download-pending.json"))).toBe(
      text("download, transferring"),
    );
    nothingStarted();
  });
});

describe("a cleanup that a released version left to the next start", () => {
  it.each([
    "cleanup of an archive",
    "cleanup of an archive and an operation",
  ] as const)("is closed when no extraction is left: %s", async (name) => {
    await write("package-cleanup-pending.json", name);
    expect(await recovered()).toMatchObject({ phase: "idle" });
    expect(await exists(file("package-cleanup-pending.json"))).toBe(false);
    nothingStarted();
  });
});

describe("the choices that a released version saved", () => {
  it("keeps a skipped release skipped", async () => {
    await write("preferences.json", "skipped release");
    const { updater, ports } = await launch();
    expect(await ports.discover()).toEqual({ ok: true, available: false });
    await updater.close();
  });

  it("keeps a postponed release postponed, and its notice seen", async () => {
    await write("preferences.json", "postponed release");
    await write("notice-preferences.json", "seen notice");
    const { updater } = await launch();
    await updater.initialize();
    await updater.check(true);
    expect(updater.snapshot()).toMatchObject({
      phase: "available",
      version: "0.5.35",
      deferred: true,
      notice: { seen: true, blockedBy: null },
    });
    await updater.close();
  });

  it.each([
    ["automatic, first schema", { status: "confirmed", enabled: false }],
    ["automatic", { status: "confirmed", enabled: true }],
  ] as const)(
    "reads the automatic choice as before: %s",
    async (name, answer) => {
      await write("automatic-update-preference.json", name);
      const { updater, ports } = await launch();
      expect(await ports.readAutomaticUpdatePreference!()).toMatchObject(
        answer,
      );
      await updater.close();
    },
  );

  it("reads the choice to install on Quit as before", async () => {
    await write("install-on-quit-preference.json", "install on Quit");
    const { updater, ports } = await launch();
    expect(await ports.readInstallOnQuitPreference!()).toMatchObject({
      status: "confirmed",
      enabled: true,
    });
    await updater.close();
  });

  it("does not take an unconfirmed write for consent", async () => {
    await write("automatic-update-preference.json", "automatic");
    await write("automatic-update-unconfirmed.json", "automatic, unconfirmed");
    await write("install-on-quit-preference.json", "install on Quit");
    await write(
      "install-on-quit-unconfirmed.json",
      "install on Quit, unconfirmed",
    );
    const { updater, ports } = await launch();
    expect(await ports.readAutomaticUpdatePreference!()).toMatchObject({
      status: "unknown",
      enabled: false,
      code: "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
    });
    expect(await ports.readInstallOnQuitPreference!()).toMatchObject({
      status: "unknown",
      enabled: false,
      code: "UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN",
    });
    await updater.close();
  });
});

/** A file cut short or changed: none of these is the record any more. */
const damages: readonly (readonly [string, (whole: string) => string])[] = [
  ["empty", () => ""],
  ["cut after one byte", (whole) => whole.slice(0, 1)],
  ["cut in half", (whole) => whole.slice(0, whole.length / 2)],
  ["cut before its last brace", (whole) => whole.slice(0, -2)],
  ["JSON null", () => "null\n"],
  ["of a later schema", (whole) => whole.replace(/\/[12]"/u, '/9"')],
  ["with an unknown field", (whole) => whole.replace("{", '{"later":1,')],
];

describe("a damaged record of a released version", () => {
  // The syntax is refused by the one reader of records, the content by the
  // schema of each; both name a code and keep the fence.
  const cases: readonly Readonly<{
    file: string;
    record: Name;
    codes: readonly string[];
    arrange?: () => Promise<void>;
  }>[] = [
    {
      file: "ready.json",
      record: "ready",
      codes: ["UPDATE_RECORD_INVALID", "UPDATE_RECOVERY_UNAVAILABLE"],
    },
    {
      file: "ready.json",
      record: "ready, helper named",
      codes: ["UPDATE_RECORD_INVALID", "UPDATE_RECOVERY_UNAVAILABLE"],
      arrange: () => operated(),
    },
    {
      file: "last-update.json",
      record: "receipt, rolled back",
      codes: ["UPDATE_RECORD_INVALID", "UPDATE_RECOVERY_UNAVAILABLE"],
      arrange: () => operated(),
    },
    {
      file: "download-pending.json",
      record: "download, transferring",
      codes: ["UPDATE_RECORD_INVALID", "UPDATE_RECOVERY_UNAVAILABLE"],
    },
    {
      file: "restore-pending.json",
      record: "restore, helper named",
      codes: ["UPDATE_RECORD_INVALID"],
      arrange: () => operated(),
    },
    {
      file: "package-cleanup-pending.json",
      record: "cleanup of an archive",
      codes: ["UPDATE_RECORD_INVALID", "UPDATE_STAGING_OUTCOME_UNKNOWN"],
    },
    {
      file: `${operationId}/journal.json`,
      record: "journal, prepared",
      codes: ["UPDATE_OPERATION_JOURNAL_INVALID"],
      arrange: async () => {
        await operated();
        await write("ready.json", "ready, helper named");
      },
    },
  ];
  for (const { file: name, record, codes, arrange } of cases)
    it.each(damages)(
      `blocks and is kept: ${name} (${record}), %s`,
      async (_name, damage) => {
        await downloaded();
        await arrange?.();
        const damaged = damage(text(record));
        expect(damaged).not.toBe(text(record));
        await put(file(name), damaged);
        for (let start = 0; start < 2; start++) {
          const { updater } = await launch();
          await updater.initialize();
          await updater.check(true);
          const view = updater.snapshot();
          expect(view).toMatchObject({
            phase: "failed",
            recoveryRequired: true,
          });
          expect(codes).toContain("code" in view ? view.code : null);
          await updater.close();
        }
        expect(await read(file(name))).toBe(damaged);
        expect(await exists(path.join(stage(), "part"))).toBe(true);
        nothingStarted();
      },
    );

  it.each(damages)(
    "blocks an operation whose slot binding is %s",
    async (_name, damage) => {
      await downloaded();
      await operated();
      await write("ready.json", "ready, helper named");
      const binding = path.join(operationRoot(), "slot-binding.json");
      const damaged = damage(await read(binding));
      await put(binding, damaged);
      expect(await recovered()).toMatchObject(
        blocked("UPDATE_SLOT_BINDING_UNCONFIRMED"),
      );
      expect(await read(binding)).toBe(damaged);
      nothingStarted();
    },
  );

  it.each(damages)(
    "gives no consent and offers no release from choices that are %s",
    async (_name, damage) => {
      const saved = [
        ["preferences.json", "skipped release"],
        ["automatic-update-preference.json", "automatic"],
        ["install-on-quit-preference.json", "install on Quit"],
      ] as const;
      for (const [name, record] of saved)
        await put(file(name), damage(text(record)));
      const { updater, ports } = await launch();
      expect(await ports.readAutomaticUpdatePreference!()).toMatchObject({
        status: "blocked",
        enabled: false,
        code: "UPDATE_AUTOMATIC_PREFERENCE_UNREADABLE",
      });
      expect(await ports.readInstallOnQuitPreference!()).toMatchObject({
        status: "blocked",
        enabled: false,
        code: "UPDATE_QUIT_PREFERENCE_UNREADABLE",
      });
      expect(await ports.discover()).toMatchObject({
        ok: false,
        code: "UPDATE_PREFERENCES_UNREADABLE",
      });
      for (const [name, record] of saved)
        expect(await read(file(name))).toBe(damage(text(record)));
      await updater.close();
    },
  );

  it.each(damages)(
    "shows a notice again, and says why, when what was seen is %s",
    async (_name, damage) => {
      const damaged = damage(text("seen notice"));
      await put(file("notice-preferences.json"), damaged);
      const { updater } = await launch();
      await updater.initialize();
      await updater.check(true);
      expect(updater.snapshot()).toMatchObject({
        phase: "available",
        notice: { seen: false, blockedBy: "UPDATE_PREFERENCES_UNREADABLE" },
      });
      expect(await read(file("notice-preferences.json"))).toBe(damaged);
      await updater.close();
    },
  );

  it.each(damages)(
    "gives no consent from an unconfirmed write that is %s",
    async (_name, damage) => {
      await write("automatic-update-preference.json", "automatic");
      await put(
        file("automatic-update-unconfirmed.json"),
        damage(text("automatic, unconfirmed")),
      );
      await write("install-on-quit-preference.json", "install on Quit");
      await put(
        file("install-on-quit-unconfirmed.json"),
        damage(text("install on Quit, unconfirmed")),
      );
      const { updater, ports } = await launch();
      for (const choice of [
        await ports.readAutomaticUpdatePreference!(),
        await ports.readInstallOnQuitPreference!(),
      ]) {
        expect(choice).toMatchObject({
          enabled: false,
          status: expect.stringMatching(/^(?:blocked|unknown)$/u),
        });
      }
      await updater.close();
    },
  );
});

// The two windows in which a killed update stays blocked for ever. These pin
// what happens today, so that a decision to change it is seen here.
describe("the window of the helper: UPDATE_HELPER_EXIT_UNCONFIRMED", () => {
  beforeEach(async () => {
    await downloaded();
    await operated(true);
  });

  // Every process is gone, as after a restart of the Mac, and no journal was
  // written: the request was never sent. The present code does not conclude it.
  it("is not left when no record names the helper", async () => {
    await write("ready.json", "ready, helper wanted");
    for (let start = 0; start < 3; start++)
      expect(await recovered()).toMatchObject(
        blocked("UPDATE_HELPER_EXIT_UNCONFIRMED"),
      );
    expect(await read(file("ready.json"))).toBe(text("ready, helper wanted"));
    expect(await exists(path.join(operationRoot(), "staged.app"))).toBe(true);
    nothingStarted();
  });

  it.each([
    ["ready, helper without its start", HELPER.processStart],
    ["ready, helper without its start", REUSED],
    ["ready, helper named", HELPER.processStart],
    ["ready, helper named", REUSED],
  ] as const)(
    "is left only when the pid is free: %s, ps says %s",
    async (name, start) => {
      processes.set(HELPER.pid, start);
      await write("ready.json", name);
      expect(await recovered()).toMatchObject(
        blocked("UPDATE_HELPER_EXIT_UNCONFIRMED"),
      );
      expect(await read(file("ready.json"))).toBe(text(name));
      processes.clear();
      expect(await recovered()).toMatchObject({
        code: "UPDATE_ROLLED_BACK",
        recoveryRequired: false,
      });
      nothingStartedButTheArchive();
    },
  );
  function nothingStartedButTheArchive() {
    expect(mocks.verify).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(mocks.reclaimArchive).toHaveBeenCalledTimes(1);
  }
});

describe("the window of the extraction: UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED", () => {
  const START = PRODUCER.processStart;
  const extraction = () => path.join(stage(), "farol-update-verify-a");
  /** The lease that v0.5.30 to v0.5.34 wrote; v0.5.29 wrote none. */
  const lease = (phase: string, children: unknown[] = []) =>
    `${JSON.stringify({
      schema: "farol.update-extraction-lease/1",
      ownerPid: PRODUCER.pid,
      ownerProcessStart: START,
      ownerStartedAtMs: Date.parse(START),
      handle: words["<handle>"],
      zone: process.env["TZ"] ?? null,
      phase,
      createdAt: Date.now() - 7_200_000,
      updatedAt: Date.now() - 3_600_000,
      children,
    })}\n`;
  const child = {
    pid: 4444,
    processStart: START,
    startedAtMs: Date.parse(START),
  };
  async function extracted(content: string | null) {
    await downloaded();
    await fs.mkdir(path.join(extraction(), "Farol.app"), {
      recursive: true,
      mode: 0o700,
    });
    if (content !== null)
      await put(path.join(extraction(), "lease.json"), content);
    await write("ready.json", "ready");
  }

  it.each([
    ["created", () => lease("created")],
    ["spawned", () => lease("spawned", [child])],
  ])("is not entered by a lease that says %s", async (_name, content) => {
    await extracted(content());
    expect(await recovered()).toMatchObject({ phase: "ready" });
    expect(await exists(extraction())).toBe(false);
    expect(mocks.verify).toHaveBeenCalledTimes(1);
  });

  // Every process is gone, as after a restart of the Mac.
  it.each([
    ["before its first child is named", () => lease("spawning")],
    ["before its second child is named", () => lease("spawning", [child])],
    ["and its lease is empty", () => ""],
    ["and its lease is cut", () => lease("spawned", [child]).slice(0, 90)],
    ["by a version that wrote no lease", () => null],
  ])("is not left when it ended %s", async (_name, content) => {
    const bytes = content();
    await extracted(bytes);
    for (let start = 0; start < 3; start++)
      expect(await recovered()).toMatchObject(
        blocked("UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED"),
      );
    if (bytes !== null)
      expect(await read(path.join(extraction(), "lease.json"))).toBe(bytes);
    expect(await exists(path.join(extraction(), "Farol.app"))).toBe(true);
    expect(await read(file("ready.json"))).toBe(text("ready"));
    nothingStarted();
  });

  it("is left after a day only by an extraction without a lease", async () => {
    await extracted(null);
    const then = new Date(Date.now() - 25 * 3_600_000);
    await fs.utimes(extraction(), then, then);
    expect(await recovered()).toMatchObject({ phase: "ready" });
    expect(await exists(extraction())).toBe(false);
  });
});
