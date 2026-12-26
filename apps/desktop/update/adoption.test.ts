import { constants } from "node:fs";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { describe, expect, it, vi } from "vitest";
import { openLock } from "../../../src/pkg/lock/open.ts";
import { signedCases } from "../../../tests/support/signed-cases";
import {
  completeInstallerPlacement,
  confirmPublisher,
  holdInstallerCustody,
  readAdoptedRecord,
  recordAbsent,
  resolveAdoptionManifest,
} from "./adoption";
import { readRecord, writeRecord } from "./records";
import { createStartup } from "./startup";
import { treeDigest } from "../../../src/pkg/artifact-tree-digest/digest";
import {
  GITHUB_RELEASES_API,
  type ReleaseManifest,
} from "../../../src/modules/release/domain/github";
import type { BuildIdentity } from "../../../src/pkg/build-info/identity";

// The production startup measures the one shared slot. No test reads it: the
// name is redirected to a directory of this file's own.
const slot = vi.hoisted(() => ({ path: "/farol-test-has-no-slot" }));
vi.mock("../../../src/pkg/artifact-tree-digest/digest", async (original) => {
  const actual =
    await original<
      typeof import("../../../src/pkg/artifact-tree-digest/digest")
    >();
  return {
    ...actual,
    treeDigest: (directory: string, files?: typeof fs) =>
      actual.treeDigest(
        directory === "/Applications/Farol.app" ? slot.path : directory,
        files,
      ),
  };
});

const digest = (character: string) => character.repeat(64);
const version = "0.2.7";
const tag = `v${version}`;
const archiveName = `Farol-${version}-darwin-arm64.zip`;
const assetUrl = (name: string) =>
  `https://github.com/legrch/farol/releases/download/${tag}/${name}`;

const build: BuildIdentity = {
  schema: 1,
  product: "Farol",
  version,
  bundleId: "io.github.legrch.farol",
  updateChannel: "github-stable",
  buildVersion: "36",
  builtAt: "2026-10-14T12:00:00.000Z",
  sourceCommit: "a".repeat(40),
  sourceTreeDigest: digest("b"),
  sourceDirty: false,
  buildId: digest("c"),
};

const manifest: ReleaseManifest = {
  schema: "farol.github-release/1",
  repository: "legrch/farol",
  channel: "stable",
  product: "Farol",
  bundleId: "io.github.legrch.farol",
  version,
  buildVersion: "36",
  sourceCommit: build.sourceCommit,
  sourceTreeDigest: build.sourceTreeDigest,
  buildId: build.buildId,
  artifactSha256: digest("d"),
  archiveSha256: digest("e"),
  archiveName,
  archiveSize: 10,
  platform: "darwin",
  arch: "arm64",
  signing: "unsigned",
  notarized: false,
  sourceDirty: false,
};

const catalogue = [
  {
    tag_name: tag,
    html_url: `https://github.com/legrch/farol/releases/tag/${tag}`,
    draft: false,
    prerelease: false,
    assets: [
      {
        name: "farol-release.json",
        browser_download_url: assetUrl("farol-release.json"),
        size: 900,
        state: "uploaded",
      },
      {
        name: archiveName,
        browser_download_url: assetUrl(archiveName),
        size: 10,
        state: "uploaded",
      },
    ],
  },
];

function fetchJsonFor(document: unknown) {
  return vi.fn(async (url: string) => ({
    ok: true as const,
    value: {
      value: url === GITHUB_RELEASES_API ? catalogue : document,
      finalUrl: url,
      redirects: [],
    },
  }));
}

describe("first-launch adoption of a newer release format", () => {
  it("adopts the matching /1 manifest", async () => {
    expect(
      await resolveAdoptionManifest({
        build,
        fetchJson: fetchJsonFor(manifest),
      }),
    ).toEqual({ ok: true, value: manifest });
  });

  it("refuses a /2 manifest of the installed release as a mismatch, never a success", async () => {
    const result = await resolveAdoptionManifest({
      build,
      fetchJson: fetchJsonFor({
        ...manifest,
        schema: "farol.github-release/2",
      }),
    });
    expect(result).toEqual({
      ok: false,
      code: "UPDATE_ADOPTION_RELEASE_MISMATCH",
    });
  });

  it("passes on when GitHub's limit ends", async () => {
    expect(
      await resolveAdoptionManifest({
        build,
        fetchJson: async () => ({
          ok: false,
          kind: "rate_limited",
          retryAt: 90_000,
        }),
      }),
    ).toEqual({
      ok: false,
      code: "UPDATE_ADOPTION_RATE_LIMITED",
      retryAt: 90_000,
    });
  });

  it("keeps the other published-manifest failures on their own codes", async () => {
    expect(
      await resolveAdoptionManifest({
        build,
        fetchJson: fetchJsonFor({ ...manifest, signing: "developer-id" }),
      }),
    ).toEqual({ ok: false, code: "UPDATE_ADOPTION_INVALID_MANIFEST" });
  });
});

// Holding the installer's own lock is the proof that no installer runs.
describe("the records of a signed copy", () => {
  const app = "/Applications/Farol.app";
  // Real files of a private folder, through the real reader.
  async function placed(row: { baseline?: string; publisher?: string }) {
    const root = await fs.realpath(
      await fs.mkdtemp(path.join(os.tmpdir(), "farol-signed-records-")),
    );
    const files = Object.entries({
      "adopted-baseline.json": row.baseline,
      "publisher.json": row.publisher,
    }).flatMap(([name, text]) =>
      text === undefined
        ? []
        : [
            [
              path.join(root, name),
              text.replace("<slot>", app).replace("<profile>", root),
            ] as const,
          ],
    );
    for (const [file, text] of files)
      await fs.writeFile(file, text, { mode: 0o600 });
    const at = {
      root,
      slot: app,
      userData: root,
      read: readRecord,
      absent: recordAbsent,
    };
    return {
      at,
      async unchanged() {
        expect((await fs.readdir(root)).sort()).toEqual(
          files.map(([file]) => path.basename(file)).sort(),
        );
        for (const [file, text] of files)
          expect(await fs.readFile(file, "utf8")).toBe(text);
        await fs.rm(root, { recursive: true });
      },
    };
  }
  const outcome = (work: Promise<unknown>) =>
    work.then(
      () => "confirmed",
      (error: Error) => error.message,
    );
  const refused = "UPDATE_ACCEPTED_SOURCE_UNCONFIRMED";

  it.each(signedCases.records)(
    "$name: a start goes on only from what its publisher left",
    async (row) => {
      const { at, unchanged } = await placed(row);
      expect(
        await outcome(confirmPublisher({ ...at, team: signedCases.team })),
      ).toBe(row.confirmed ? "confirmed" : refused);
      expect(await outcome(confirmPublisher(at))).toBe(
        row.signed ? refused : "confirmed",
      );
      expect(
        await outcome(confirmPublisher({ ...at, team: "OTHERTEAM0" })),
      ).toBe(row.signed || !row.confirmed ? refused : "confirmed");
      await unchanged();
    },
  );

  it.each<[string, (file: string) => Promise<void>]>([
    ["open to others", (file) => fs.chmod(file, 0o644)],
    ["with a second name", (file) => fs.link(file, `${file}.link`)],
    [
      "a link",
      async (file) => {
        await fs.rename(file, `${file}.link`);
        await fs.symlink(`${file}.link`, file);
      },
    ],
    ["too long", (file) => fs.appendFile(file, " ".repeat(65536))],
  ])(
    "a record that is %s: the publisher's counts, a baseline does not",
    async (_name, damage) => {
      const both = signedCases.records.find(
        ({ name }) => name === "both records",
      )!;
      for (const [name, row, unsigned] of [
        ["publisher.json", { publisher: both.publisher! }, refused],
        ["adopted-baseline.json", { baseline: both.baseline! }, "confirmed"],
      ] as const) {
        const { at } = await placed(row);
        await damage(path.join(at.root, name));
        expect(await outcome(confirmPublisher(at))).toBe(unsigned);
        expect(
          await outcome(confirmPublisher({ ...at, team: signedCases.team })),
        ).toBe(refused);
        await fs.rm(at.root, { recursive: true });
      }
    },
  );

  it("takes a signed baseline only for the very build that wrote it", async () => {
    const row = signedCases.records.find(
      ({ name }) => name === "both records",
    )!;
    const { at, unchanged } = await placed(row);
    const signed = {
      ...build,
      version: "1.0.0",
      buildVersion: "100",
      buildId: digest("a"),
      sourceCommit: "b".repeat(40),
      sourceTreeDigest: digest("c"),
    };
    const read = (over: Partial<BuildIdentity>, team?: string) =>
      readAdoptedRecord({
        ...at,
        file: path.join(at.root, "adopted-baseline.json"),
        build: { ...signed, ...over },
        ...(team === undefined ? {} : { team }),
      });
    expect(await read({}, signedCases.team)).toEqual({
      kind: "expected",
      expected: { digest: digest("d"), version: "1.0.0", buildId: digest("a") },
    });
    for (const [over, team] of [
      [{}, undefined],
      [{}, "OTHERTEAM0"],
      [{ version: "1.0.1" }, signedCases.team],
      [{ buildVersion: "101" }, signedCases.team],
      [{ buildId: digest("e") }, signedCases.team],
      [{ sourceCommit: "e".repeat(40) }, signedCases.team],
      [{ sourceTreeDigest: digest("e") }, signedCases.team],
    ] as const)
      expect(await outcome(read(over, team))).toBe(refused);
    await unchanged();
  });
});

describe("installer custody lock", () => {
  it("is held only while no installer holds it", async () => {
    const custody = await fs.mkdtemp(path.join(os.tmpdir(), "custody-"));
    const lock = path.join(custody, "lock");
    try {
      // No installer ever made one: nothing to prove with.
      expect(await holdInstallerCustody(custody)).toBeNull();
      await fs.writeFile(lock, "", { mode: 0o600 });
      const installer = await openLock(lock, constants.O_RDWR, "exclusive");
      expect(await holdInstallerCustody(custody)).toBeNull();
      await installer.close();
      const release = await holdInstallerCustody(custody);
      await expect(
        openLock(lock, constants.O_RDWR, "exclusive"),
      ).rejects.toMatchObject({ code: "EAGAIN" });
      await release!();
      await (await openLock(lock, constants.O_RDWR, "exclusive")).close();
    } finally {
      await fs.rm(custody, { recursive: true, force: true });
    }
  });
});

// The installer reads with Go what this startup writes with TypeScript. One
// file of bytes stands between them: custody_test.go reads the same one.
describe("a settled installer record", () => {
  const fixture = new URL(
    "../../engine/modules/release/infra/native/install/testdata/installer-custody-record.json",
    import.meta.url,
  );
  const profile =
    "/Users/farol-fixture/Library/Application Support/io.github.legrch.farol";
  const release = { ...manifest, version: "0.5.20", buildVersion: "76" };
  release.archiveName = "Farol-0.5.20-darwin-arm64.zip";
  release.archiveSize = 1024;
  release.sourceCommit = "a".repeat(40);
  const running = { ...build, version: "0.5.20", buildVersion: "76" };
  const pending = (over: Record<string, unknown> = {}) => ({
    schema: "farol.bootstrap-install/2",
    id: "0123456789abcdef".repeat(2),
    phase: "pending",
    version: release.version,
    buildId: release.buildId,
    digest: release.artifactSha256,
    installed: "/Applications/Farol.app",
    profile,
    manifest: release,
    ...over,
  });

  it("is written in the bytes the installer's reader is tested with", async () => {
    const custody = await fs.realpath(
      await fs.mkdtemp(path.join(os.tmpdir(), "custody-")),
    );
    const file = path.join(custody, "current.json");
    try {
      await fs.writeFile(path.join(custody, "lock"), "", { mode: 0o600 });
      await writeRecord(file, pending());
      await completeInstallerPlacement({
        record: await readRecord(file, true, undefined, 4096),
        profile,
        build: running,
        read: () => readRecord(file, true, undefined, 4096),
        hold: () => holdInstallerCustody(custody),
        installedDigest: async () => release.artifactSha256,
        write: (record) => writeRecord(file, record),
      });
      expect(await fs.readFile(file, "utf8")).toBe(
        await fs.readFile(fixture, "utf8"),
      );
    } finally {
      await fs.rm(custody, { recursive: true, force: true });
    }
  });

  // The reader takes 4096 bytes. "completed" is two bytes longer than
  // "pending", so a record that fits as written can stop fitting when settled.
  it.each([
    [4096, 1],
    [4097, 0],
  ])("of %d bytes is written %d times", async (size, writes) => {
    const bytes = (value: unknown) =>
      Buffer.byteLength(`${JSON.stringify(value)}\n`);
    const long = `${profile}${"x".repeat(
      size - bytes(pending({ phase: "completed" })),
    )}`;
    const record = pending({ profile: long });
    const write = vi.fn(async () => undefined);
    await completeInstallerPlacement({
      record,
      profile: long,
      build: running,
      read: async () => record,
      hold: async () => async () => undefined,
      installedDigest: async () => release.artifactSha256,
      write,
    });
    expect(write).toHaveBeenCalledTimes(writes);
  });

  // The production branch of startup itself: the real lock, the real tree
  // digest and the real record writer, in a home and a slot of the test's own.
  async function installation() {
    const home = await fs.realpath(
      await fs.mkdtemp(path.join(os.tmpdir(), "settle-")),
    );
    const custody = path.join(
      home,
      "Library/Application Support/io.github.legrch.farol-installer",
    );
    await fs.mkdir(custody, { recursive: true, mode: 0o700 });
    await fs.writeFile(path.join(custody, "lock"), "", { mode: 0o600 });
    slot.path = path.join(home, "Farol.app");
    await fs.mkdir(path.join(slot.path, "Contents"), { recursive: true });
    await fs.writeFile(path.join(slot.path, "Contents/Info.plist"), "placed");
    await fs.symlink("Info.plist", path.join(slot.path, "Contents/link"));
    const installed = {
      ...release,
      artifactSha256: await treeDigest(slot.path, fs),
    };
    const file = path.join(custody, "current.json");
    await writeRecord(
      file,
      pending({ manifest: installed, digest: installed.artifactSha256 }),
    );
    vi.spyOn(os, "userInfo").mockReturnValue({
      ...os.userInfo(),
      homedir: home,
    });
    const settle = () =>
      createStartup({} as never).readInstallerManifestForStartup(
        {
          directory: "/unused",
          physicalFiles: fs,
        } as never,
        profile,
        running,
      );
    const dispose = async () => {
      vi.restoreAllMocks();
      slot.path = "/farol-test-has-no-slot";
      await fs.rm(home, { recursive: true, force: true });
    };
    return { custody, file, installed, settle, dispose };
  }

  it("is completed by startup when the slot holds the recorded tree", async () => {
    const at = await installation();
    try {
      expect(await at.settle()).toEqual(at.installed);
      expect(JSON.parse(await fs.readFile(at.file, "utf8"))).toMatchObject({
        phase: "completed",
      });
      await (
        await openLock(
          path.join(at.custody, "lock"),
          constants.O_RDWR,
          "exclusive",
        )
      ).close();
    } finally {
      await at.dispose();
    }
  });

  it("says the disk is full when the settling write finds it so", async () => {
    const at = await installation();
    try {
      const before = await fs.readFile(at.file, "utf8");
      const open = fs.open.bind(fs);
      vi.spyOn(fs, "open").mockImplementation((async (...args: unknown[]) => {
        const handle = await open(...(args as Parameters<typeof fs.open>));
        if (String(args[0]).startsWith(`${at.file}.`))
          handle.writeFile = async () => {
            throw Object.assign(new Error("ENOSPC"), { code: "ENOSPC" });
          };
        return handle;
      }) as never);
      await expect(at.settle()).rejects.toThrow(
        "UPDATE_INSTALLER_RECORD_DISK_FULL",
      );
      expect(await fs.readFile(at.file, "utf8")).toBe(before);
      expect((await fs.readdir(at.custody)).sort()).toEqual([
        "current.json",
        "lock",
      ]);
    } finally {
      await at.dispose();
    }
  });
});
