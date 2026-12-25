import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { z } from "zod";
import type { RetainedReleaseManifest } from "../../src/modules/release/domain/github";
import {
  createLeaseWriter,
  LEASE_FILE,
  type ProcessRead,
} from "../../src/modules/release/infra/native/lease";
import { reclaimExtractions } from "../../src/modules/release/infra/native/reclaim";
import {
  createUpdatePackageVerifier,
  UPDATE_ARCHIVE_HELPER_SHA256,
} from "../../src/modules/release/infra/native/verifier";

// Replays the language-neutral table of extractions on real folders. ps and the
// two tools a package is judged with are scripted: no extractor and no content
// verifier runs here.
const tools = vi.hoisted(() => ({
  bytes: "scripted extractor",
  digest: "",
  unpack: async (_root: string) => undefined as void,
  measured: "",
}));
vi.mock("node:crypto", async (original) => {
  const actual = await original<typeof import("node:crypto")>();
  const createHash = (algorithm: string) => ({
    update: (bytes: Buffer) => ({
      digest: (encoding: "hex") =>
        bytes.toString() === tools.bytes
          ? tools.digest
          : actual.createHash(algorithm).update(bytes).digest(encoding),
    }),
  });
  return { ...actual, createHash };
});
vi.mock("node:child_process", async (original) => {
  const actual = await original<typeof import("node:child_process")>();
  const { promisify } = await import("node:util");
  const run = async (file: string, args: readonly string[]) => {
    if (!file.endsWith(".update_archive.py"))
      return { stdout: tools.measured, stderr: "" };
    const root = args[1]!;
    await tools.unpack(root);
    const stdout = JSON.stringify({
      appPath: `${root}/Farol.app`,
      artifactPath: `${root}/artifact.json`,
    });
    return { stdout, stderr: "" };
  };
  const execFile = Object.assign(() => undefined, {
    [promisify.custom]: (file: string, args: readonly string[]) =>
      Object.assign(run(file, args), { child: { pid: 6000 } }),
  });
  return { ...actual, execFile };
});

const Step = z.strictObject({
  at: z.number(),
  do: z.enum(["announce", "list", "identify"]),
  pid: z.number().optional(),
  start: z.string().optional(),
  startedAt: z.number().optional(),
});
const Cleanup = z.strictObject({
  name: z.string(),
  processes: z.record(z.string(), z.string()),
  entries: z.array(
    z.strictObject({
      at: z.string(),
      lease: z.string().nullable(),
      hours: z.number().optional(),
      mode: z.string().optional(),
      link: z.boolean().optional(),
    }),
  ),
  folders: z.record(z.string(), z.string()).default({}),
  absent: z.boolean().default(false),
  reclaimed: z.array(z.string()),
  kept: z.array(z.tuple([z.string(), z.string()])),
  unscanned: z.array(z.string()),
  complete: z.boolean(),
  incomplete: z.boolean(),
});
const Json = z.record(z.string(), z.unknown());
const Cases = z.strictObject({
  about: z.array(z.string()),
  extractor: z.string(),
  owner: z.strictObject({
    pid: z.number(),
    start: z.string(),
    startedAt: z.number(),
  }),
  handle: z.string(),
  created: z.number(),
  now: z.number(),
  leases: z.array(
    z.strictObject({
      name: z.string(),
      steps: z.array(Step),
      text: z.string(),
    }),
  ),
  cleanups: z.array(Cleanup),
  package: z.strictObject({
    manifest: Json,
    artifact: Json,
    build: Json,
    core: Json,
    measured: Json,
  }),
  packages: z.array(
    z.strictObject({
      name: z.string(),
      taken: z.boolean(),
      edits: z.array(
        z.tuple([
          z.enum(["artifact", "build", "core", "measured"]),
          z.array(z.string()),
          z.unknown(),
        ]),
      ),
    }),
  ),
});
const cases = Cases.parse(
  JSON.parse(
    await fs.readFile(
      path.join(__dirname, "../fixtures/release-extraction-cases.json"),
      "utf8",
    ),
  ),
);

let home: string;
let root: string;
beforeEach(async () => {
  vi.stubEnv("TZ", "UTC");
  home = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-extraction-cases-")),
  );
  root = path.join(home, "installed-updates");
  await fs.mkdir(root, { mode: 0o700 });
});
afterEach(async () => {
  vi.unstubAllEnvs();
  await fs.rm(home, { recursive: true, force: true });
});
const here = (text: string) => text.replaceAll("<root>", root);

it("starts the extractor that the engine starts", () => {
  expect(UPDATE_ARCHIVE_HELPER_SHA256).toBe(cases.extractor);
});

describe("the lease of an extraction", () => {
  it.each(cases.leases)("$name", async ({ steps, text }) => {
    let now = cases.created;
    const lease = createLeaseWriter({
      directory: root,
      ownerPid: cases.owner.pid,
      owner: {
        processStart: cases.owner.start,
        startedAtMs: cases.owner.startedAt,
      },
      handle: here(cases.handle),
      zone: null,
      now: () => now,
    });
    await lease.create();
    for (const step of steps) {
      now = step.at;
      if (step.do === "announce") await lease.beginSpawn();
      else if (step.do === "list") await lease.childSpawned(step.pid!);
      else
        await lease.childIdentified(step.pid!, {
          processStart: step.start!,
          startedAtMs: step.startedAt!,
        });
    }
    expect(await fs.readFile(path.join(root, LEASE_FILE), "utf8")).toBe(
      here(text),
    );
  });
});

describe("the cleanup of extractions", () => {
  it.each(cases.cleanups)("$name", async (row) => {
    for (const entry of row.entries) {
      const directory = path.join(root, entry.at);
      const real = entry.link ? path.join(home, "elsewhere") : directory;
      await fs.mkdir(real, { recursive: true, mode: 0o700 });
      await fs.mkdir(path.join(real, "Farol.app/Contents"), {
        recursive: true,
      });
      await fs.writeFile(path.join(real, "Farol.app/Contents/part"), "part");
      if (entry.lease !== null)
        await fs.writeFile(path.join(real, LEASE_FILE), here(entry.lease), {
          mode: 0o600,
        });
      const at = new Date(cases.now - (entry.hours ?? 0) * 3_600_000);
      await fs.utimes(real, at, at);
      await fs.chmod(real, Number.parseInt(entry.mode ?? "700", 8));
      if (entry.link) await fs.symlink(real, directory);
    }
    for (const [name, mode] of Object.entries(row.folders))
      await fs.chmod(path.join(root, name), Number.parseInt(mode, 8));
    if (row.absent) await fs.rmdir(root);
    const read: ProcessRead = async (pid) => {
      const start = row.processes[String(pid)];
      if (start === "failed") throw new Error("ps unavailable");
      if (start === undefined)
        throw Object.assign(new Error("exit 1"), {
          code: 1,
          stdout: "",
          stderr: "",
        });
      return { stdout: `${start}\n`, stderr: "" };
    };
    const report = await reclaimExtractions({
      root,
      uid: process.getuid?.(),
      read,
      removeDirectory: (directory, force) =>
        fs.rm(directory, { recursive: true, force }),
      now: () => cases.now,
      log: () => undefined,
      zone: null,
    });
    const named = (file: string) => path.relative(root, file) || ".";
    expect({
      reclaimed: report.reclaimed.map(named).sort(),
      kept: report.kept.map((kept) => [named(kept.entry), kept.reason]).sort(),
      unscanned: report.unscanned.map(named),
      complete: report.complete,
      incomplete: report.incomplete,
    }).toEqual({
      reclaimed: row.reclaimed,
      kept: row.kept,
      unscanned: row.unscanned,
      complete: row.complete,
      incomplete: row.incomplete,
    });
    for (const entry of row.entries) {
      const part = path.join(root, entry.at, "Farol.app/Contents/part");
      const left = await fs.readFile(part, "utf8").catch(() => null);
      expect(left).toBe(row.reclaimed.includes(entry.at) ? null : "part");
    }
  });
});

type Tree = Record<string, unknown>;
function edit(document: Tree, keys: readonly string[], value: unknown) {
  let at = document;
  for (const key of keys.slice(0, -1)) at = at[key] as Tree;
  at[keys.at(-1)!] = value;
}

describe("the package in an extraction", () => {
  it.each(cases.packages)("$name", async (row) => {
    const documents = structuredClone(cases.package);
    const edits = (wanted: (name: string) => boolean) => {
      for (const [name, keys, value] of row.edits)
        if (wanted(name)) edit(documents[name], keys, structuredClone(value));
    };
    edits((name) => name !== "build");
    const core = JSON.stringify(documents.core);
    documents.build["core"] = documents.core;
    (documents.build["entrySha256"] as Tree)["core-artifact.json"] = createHash(
      "sha256",
    )
      .update(Buffer.from(core))
      .digest("hex");
    edits((name) => name === "build");
    tools.digest = UPDATE_ARCHIVE_HELPER_SHA256;
    tools.measured = JSON.stringify(documents.measured);
    tools.unpack = async (directory) => {
      const resources = path.join(
        directory,
        "Farol.app/Contents/Resources/app",
      );
      await fs.mkdir(resources, { recursive: true });
      await fs.writeFile(
        path.join(directory, "artifact.json"),
        JSON.stringify(documents.artifact),
      );
      await fs.writeFile(
        path.join(resources, "build-manifest.json"),
        JSON.stringify(documents.build),
      );
      await fs.writeFile(path.join(resources, "core-artifact.json"), core);
    };
    const extractorPath = path.join(home, "extractor");
    await fs.writeFile(extractorPath, tools.bytes, { mode: 0o700 });
    const verifier = createUpdatePackageVerifier({
      stagingParent: root,
      extractorPath,
      verifierPath: "/scripted",
      nodeExecutable: "/scripted",
      archivePathForHandle: async (handle) => handle,
      processTable: async () => ({ stdout: cases.owner.start, stderr: "" }),
    });
    const verified = verifier.verifyPackage("/archive.zip", {
      ...cases.package.manifest,
      archiveSize: 7,
      archiveSha256: "e".repeat(64),
    } as unknown as RetainedReleaseManifest);
    if (row.taken) {
      const { stagingRoot, stagedAppPath } = await verified;
      expect(stagedAppPath).toBe(path.join(stagingRoot, "Farol.app"));
      expect(await fs.readdir(root)).toEqual([path.basename(stagingRoot)]);
    } else {
      await expect(verified).rejects.toMatchObject({
        code: "package_mismatch",
      });
      expect(await fs.readdir(root)).toEqual([]);
    }
  });
});
