// The choices that installed Farol v0.5.29 to v0.5.34 left on disk, given to the
// present code: each is read as those versions read it, or refused with a closed
// code, and a damaged one never reads as consent.
//
// The records are in tests/fixtures/update-released-records.json. The records of
// a download, a restart and a restore are Go's to read: settled_test.go in
// apps/engine/modules/release/infra/repos/delivery plays them. Real here: the
// record files and their readers. Doubled: the measured builds and the engine.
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
vi.mock("../../src/modules/release/infra/native/helper", async (original) => ({
  ...(await original<
    typeof import("../../src/modules/release/infra/native/helper")
  >()),
  startInstalledUpdateHelper: mocks.helper,
}));
vi.mock("../../src/modules/release/infra/native/transport", () => ({
  createGithubUpdateTransport: () => ({
    verifyPackage: mocks.verify,
    cancelPending: () => undefined,
    discard: async () => undefined,
    reclaimRetained: mocks.reclaimArchive,
  }),
}));
vi.mock("../../src/modules/release/infra/native/verifier", () => ({
  createUpdatePackageVerifier: () => ({ discard: mocks.discardPackage }),
}));
import {
  composeInstalledUpdates,
  type InstalledUpdateRuntimeOptions,
} from "../../apps/desktop/update/runtime";
import { decidedPorts } from "../support/decided-ports";
import { scriptedDelivery } from "../support/scripted-delivery";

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

type Ports = Parameters<Parameters<typeof composeInstalledUpdates>[1]>[0];
async function launch() {
  let ports: Ports | undefined;
  const options: InstalledUpdateRuntimeOptions = {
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
    scriptedDelivery(updates, {
      find: mocks.discover,
      download: mocks.download,
      verify: mocks.verify,
      discard: mocks.discardPackage,
      reclaim: mocks.reclaimArchive,
      cancel: () => undefined,
    }).core,
  );
  if (!updater || !ports) throw new Error("no updater was composed");
  return { updater, ports };
}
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
    "<climbing>": `${updates}/../elsewhere/archive.zip`,
  };
  words["<ending with a NUL>"] = `${words["<handle>"]}\0`;
  words["<ending with a line>"] = `${operationRoot()}\n`;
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
