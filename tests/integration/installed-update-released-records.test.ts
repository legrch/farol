// What installed Farol v0.5.29 to v0.5.34 left on disk, given to the present
// code: each record is read as those versions read it, or refused with a closed
// code, and a damaged one never reads as "nothing happened".
//
// The records are in tests/fixtures/update-released-records.json. Real here: the
// record files, their readers and the recovery. Doubled: the process table, the
// measured builds, the engine that judges archives and leftovers, and the helper. This says nothing about a real helper or a real `ps`.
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
import table from "../fixtures/update-settle-table.json";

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
import { decidedPorts } from "../support/decided-ports";
import {
  scriptedDelivery,
  type DeliveryScript,
} from "../support/scripted-delivery";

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
  other: identity("0.5.36", "91", "b"),
};
type Side = keyof typeof builds;
const digits = { source: "f", target: "d", other: "c" };
const installedBuild = (side: Side): Build => ({
  digest: digits[side].repeat(64),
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
let side: Side;
/** What the slot holds where that is not the build that runs. */
let held: Side | "nothing" | undefined;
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
    const part =
      (corpus.parts as Record<string, unknown>)[value] ??
      (table.parts as Record<string, unknown>)[value];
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
/** Without an engine this is what the supervised route recovers. */
async function launch(engine = true, script: Partial<DeliveryScript> = {}) {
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
  const updater = await composeInstalledUpdates(
    options,
    (given) => {
      ports = given;
      return new InstalledUpdater(decidedPorts(given));
    },
    undefined,
    engine
      ? scriptedDelivery(updates, {
          find: mocks.discover,
          download: mocks.download,
          verify: mocks.verify,
          discard: mocks.discardPackage,
          reclaim: mocks.reclaimArchive,
          cancel: () => undefined,
          ...script,
        }).core
      : undefined,
  );
  if (!updater || !ports) throw new Error("no updater was composed");
  return { updater, ports };
}
/** One launch of Farol, up to the end of its recovery. */
async function recovered(engine = true) {
  const { updater } = await launch(engine);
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
  held = undefined;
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
    if (program !== "/bin/ps") {
      if (held === "nothing") throw new Error("nothing is installed");
      return {
        stdout: JSON.stringify(installedBuild(held ?? side)),
        stderr: "",
      };
    }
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
    expect(await recovered(false)).toMatchObject(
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
    expect(await recovered(false)).toMatchObject(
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
    expect(await ports.discover()).toMatchObject({
      ok: true,
      release: { version: "0.5.35", buildId: builds.target.buildId },
      choices: { skippedVersion: "0.5.35", deferredVersion: null },
    });
    await updater.initialize();
    await updater.check(true);
    expect(updater.snapshot()).toMatchObject({ phase: "idle" });
    await updater.close();
  });

  it("writes no choice and downloads nothing for a build that was exchanged", async () => {
    const { updater, ports } = await launch();
    await ports.discover();
    const shown = builds.target.buildId;
    mocks.discover.mockResolvedValue({
      ok: true,
      value: {
        manifest: {
          ...(filled("<manifest>") as object),
          buildId: "8".repeat(64),
        },
      },
    });
    await ports.discover();
    const changed = { ok: false, code: "UPDATE_CANDIDATE_CHANGED" };
    expect(await ports.skip(shown)).toEqual(changed);
    expect(await ports.defer(shown)).toEqual(changed);
    expect(await ports.download(shown)).toEqual(changed);
    expect(await exists(file("preferences.json"))).toBe(false);
    expect(mocks.download).not.toHaveBeenCalled();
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
      // No record is told apart from an empty one, and Go refuses it.
      expect(await ports.discover()).toMatchObject({ ok: true, choices: null });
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

// The window in which a killed update stays blocked for ever. These pin what
// happens today, so that a decision to change it is seen here. The other one, an
// extraction whose child nobody named, is judged by Go.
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

// The table is played by Go as well, in apps/engine/modules/release/app/services/delivery.
describe("a start of the table", () => {
  type Row = Readonly<{
    name: string;
    files: Record<string, string | Readonly<{ raw: string }>>;
    after: Record<string, string | null>;
    answer: string;
    runs?: Side;
    slot?: Side | "nothing";
    helper?: string;
    producer?: string;
    accepted?: boolean;
    cleanup?: string;
    reconcile?: string;
    verify?: string;
    discard?: string;
    reclaim?: string;
    each?: string[];
  }>;
  const rows = (table.rows as Row[]).flatMap((row) =>
    (row.each ?? [""]).map((phase) => ({
      ...row,
      phase,
      name: row.name.replace("<phase>", phase),
    })),
  );
  const earlierId = "5".repeat(32);
  const located = (name: string) =>
    file(
      name
        .replace(/^operation/u, operationId)
        .replace(/^earlier/u, earlierId)
        .replace(/^download\//u, `download-${downloadId}/`),
    );
  const recorded = (name: string, phase: string) => {
    const known = { ...corpus.records, ...table.records } as Record<
      string,
      unknown
    >;
    const record = known[name] ?? known[name.replace(phase, "<phase>")];
    if (!record) throw new Error(`no record ${name}`);
    words["<phase>"] = phase;
    return `${JSON.stringify(filled(record))}\n`;
  };
  /** Every file with its text and every folder, by its path. */
  const seen = async () => {
    const found = new Map<string, string>();
    for (const entry of await fs.readdir(updates, {
      recursive: true,
      withFileTypes: true,
    })) {
      const at = path.join(entry.parentPath, entry.name);
      if (entry.isDirectory()) found.set(`${at}/`, "");
      else found.set(at, await read(at));
    }
    return found;
  };

  it.each(rows)("$name", async (row) => {
    side = row.runs ?? "source";
    held = row.slot;
    Object.assign(words, {
      "<earlierId>": earlierId,
      "<earlierBuildId>": "4".repeat(64),
      "<earlierDigest>": "3".repeat(64),
      "<now>": "<now>",
    });
    const accepted = `${slot}.receipt.json`;
    if (row.accepted === false) await fs.unlink(accepted);
    else if (side !== "source") {
      const { digest } = installedBuild(side);
      const { version, sourceCommit, sourceTreeDigest } = builds[side];
      const receipt = JSON.parse(await read(accepted));
      Object.assign(receipt, { version, sourceCommit, sourceTreeDigest });
      receipt.artifactSha256 = receipt.verifiedDestinationSha256 = digest;
      await put(accepted, JSON.stringify(receipt));
    }
    if (row.helper === "alive") processes.set(HELPER.pid, HELPER.processStart);
    if (row.helper === "unknown") processes.set(HELPER.pid, REUSED);
    if (row.producer) processes.set(PRODUCER.pid, PRODUCER.processStart);
    if (row.discard)
      mocks.discardPackage.mockRejectedValue(new Error("it stays"));
    if (row.reclaim)
      mocks.reclaimArchive.mockResolvedValue({
        ok: false,
        kind: "private_state",
        certainty: "known",
      });
    if (row.verify)
      mocks.verify.mockResolvedValue({
        ok: false,
        kind: "private_state",
        certainty: row.verify === "unknown" ? "unknown" : "known",
        ...(row.verify.includes("_") ? { reason: row.verify } : {}),
      });
    await downloaded();
    for (const [name, record] of Object.entries(row.files)) {
      const at = located(name);
      await fs.mkdir(path.dirname(at), { recursive: true, mode: 0o700 });
      if (name.endsWith("/")) await fs.mkdir(at, { mode: 0o700 });
      else
        await put(
          at,
          typeof record === "string" ? recorded(record, row.phase) : record.raw,
        );
    }
    const before = await seen();

    const { ports } = await launch(true, {
      ...(row.cleanup
        ? {
            cleanup: async () => ({
              complete: false,
              incomplete: row.cleanup === "cut short",
              kept: row.cleanup === "kept" ? 1 : 0,
            }),
          }
        : {}),
      reconcile: async () => row.reconcile,
    });
    const answer = await ports.recover().catch(() => ({
      ok: false as const,
      code: "UPDATE_RECOVERY_UNAVAILABLE",
      recoveryRequired: true,
    }));
    expect(
      !answer.ok ? answer.code : answer.update === null ? "idle" : "ready",
    ).toBe(row.answer);
    if (!answer.ok)
      expect(answer.recoveryRequired !== false).toBe(
        !["UPDATE_ROLLED_BACK", "UPDATE_DOWNLOAD_INTERRUPTED"].includes(
          answer.code,
        ),
      );

    const now = await seen();
    for (const name of Object.keys(row.after).filter((at) => at.endsWith("/")))
      for (const at of before.keys())
        if (at.startsWith(located(name))) before.delete(at);
    for (const [name, record] of Object.entries(row.after)) {
      const at = located(name);
      if (record === null) {
        before.delete(at);
        continue;
      }
      const observed = /"observedAt":"([^"]+)"/u.exec(now.get(at) ?? "")?.[1];
      before.set(
        at,
        recorded(record, row.phase).replace("<now>", observed ?? "no time"),
      );
    }
    expect(Object.fromEntries(now)).toEqual(Object.fromEntries(before));
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(mocks.download).not.toHaveBeenCalled();
    expect(mocks.discover).not.toHaveBeenCalled();
  });
});
