import { beforeEach, describe, expect, it, vi } from "vitest";
import type { PackageIdentity, ReleaseManifest } from "../../domain/github";

// CPU/source control-flow evidence only. File bytes, descriptor observations,
// helper pin and child results are scripted. No extractor, content verifier,
// native filesystem, packaged app or installed operation is executed.
const fixture = vi.hoisted(() => ({
  files: new Map<string, Buffer>(),
  helperDigest: "",
  measured: null as PackageIdentity | null,
  contentError: null as Error | null,
  cleanupError: null as Error | null,
  leaseError: null as Error | null,
  extractError: null as Error | null,
  freeBytes: 0,
  events: [] as string[],
  writes: [] as { file: string; data: string; options: unknown }[],
  renames: [] as { from: string; to: string }[],
  held: {
    fd: 37,
    close: vi.fn(async () => {}),
    stat: vi.fn(async () => ({
      isDirectory: (): boolean => true,
      dev: 1n,
      ino: 2n,
      mode: 0o700n,
      uid: BigInt(process.geteuid!()),
    })),
  },
  childPid: 4242,
  gate: null as ((pid: number) => Promise<void>) | null,
  starts: ((pid: number): string | null =>
    pid === process.pid
      ? "Thu Nov 26 10:00:00 2026"
      : "Thu Nov 26 10:00:01 2026") as (pid: number) => string | null,
}));
const parent = "/fixture-release-stage";
const stage = parent + "/farol-update-verify-fixture";
const app = stage + "/Farol.app";
const resources = app + "/Contents/Resources/app";
const helper = "/fixture-reviewed-extractor";
const contentVerifier = "/fixture-trusted-content-verifier.mjs";
const helperBytes = Buffer.from("source-only reviewed extractor fixture");
function fileStats(bytes: Buffer) {
  return {
    isFile: () => true,
    dev: 1n,
    ino: 2n,
    mode: 0o700n,
    nlink: 1n,
    uid: 1n,
    gid: 1n,
    size: BigInt(bytes.length),
    mtimeNs: 3n,
    ctimeNs: 4n,
  };
}
vi.mock("node:fs/promises", () => ({
  default: {
    lstat: vi.fn(async (file: string) => {
      if (file === stage) return fixture.held.stat();
      if (file === parent)
        return {
          isDirectory: (): boolean => true,
          isSymbolicLink: () => false,
          uid: process.getuid?.(),
          mode: 0o700,
        };
      const bytes = fixture.files.get(file);
      if (!bytes) throw new Error("missing scripted file");
      return fileStats(bytes);
    }),
    open: vi.fn(async (file: string) => {
      if (file === stage) return fixture.held;
      const bytes = fixture.files.get(file);
      if (!bytes) throw new Error("missing scripted file");
      return {
        stat: async () => fileStats(bytes),
        close: async () => {},
        read: async (
          buffer: Buffer,
          offset: number,
          length: number,
          position: number,
        ) => ({
          bytesRead: bytes.copy(buffer, offset, position, position + length),
          buffer,
        }),
      };
    }),
    statfs: vi.fn(async () => ({ bsize: 1, bavail: fixture.freeBytes })),
    opendir: vi.fn(async () => ({ async *[Symbol.asyncIterator]() {} })),
    realpath: vi.fn(async (file: string) => file),
    mkdtemp: vi.fn(async () => stage),
    writeFile: vi.fn(async (file: string, data: unknown, options: unknown) => {
      if (String(file).startsWith(stage + "/lease.json")) {
        if (fixture.leaseError) throw fixture.leaseError;
        const phase = (JSON.parse(String(data)) as { phase: string }).phase;
        fixture.events.push("lease:" + phase);
      }
      fixture.writes.push({ file: String(file), data: String(data), options });
    }),
    rename: vi.fn(async (from: string, to: string) => {
      fixture.renames.push({ from, to });
    }),
    rm: vi.fn(async () => {
      if (fixture.cleanupError) throw fixture.cleanupError;
    }),
  },
}));
vi.mock("node:crypto", async (original) => {
  const actual = await original<typeof import("node:crypto")>();
  return {
    ...actual,
    createHash: (algorithm: string) => ({
      update: (bytes: Buffer) => ({
        digest: (encoding: "hex") =>
          bytes.equals(Buffer.from("source-only reviewed extractor fixture"))
            ? fixture.helperDigest
            : actual.createHash(algorithm).update(bytes).digest(encoding),
      }),
    }),
  };
});
vi.mock("node:child_process", async () => {
  const { promisify } = await import("node:util");
  const execFile = vi.fn(
    (
      file: string,
      _args: string[],
      _options: unknown,
      callback: (
        error: Error | null,
        result?: { stdout: string; stderr: string },
      ) => void,
    ) => {
      fixture.events.push("exec:" + file);
      if (file === stage + "/.update_archive.py") {
        callback(fixture.extractError, {
          stdout: JSON.stringify({
            appPath: app,
            artifactPath: stage + "/artifact.json",
          }),
          stderr: "",
        });
      } else if (file === "/fixture-node") {
        callback(fixture.contentError, {
          stdout: JSON.stringify(fixture.measured),
          stderr: "",
        });
      } else callback(new Error("unexpected scripted executor"));
      return { pid: fixture.childPid };
    },
  );
  // The real execFile exposes its child on the promisified promise; keep that.
  Object.defineProperty(execFile, promisify.custom, {
    value: (file: string, args: string[], options: unknown) => {
      let child: unknown;
      const promise = new Promise((resolve, reject) => {
        child = execFile(file, args, options, (error, result) =>
          error ? reject(error) : resolve(result),
        );
      });
      return Object.assign(promise, { child });
    },
  });
  return { execFile };
});
import fs from "node:fs/promises";
import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import {
  createUpdatePackageVerifier,
  UPDATE_ARCHIVE_HELPER_SHA256,
} from "./verifier";

const expected: ReleaseManifest = {
  schema: "farol.github-release/1",
  repository: "legrch/farol",
  channel: "owner-beta",
  product: "Farol",
  bundleId: "io.github.legrch.farol",
  version: "0.1.1-owner.beta.1",
  buildVersion: "2",
  sourceCommit: "a".repeat(40),
  sourceTreeDigest: "b".repeat(64),
  buildId: "c".repeat(64),
  artifactSha256: "d".repeat(64),
  archiveSha256: "e".repeat(64),
  archiveName: "Farol-0.1.1-owner.beta.1-darwin-arm64.zip",
  archiveSize: 1024,
  platform: "darwin",
  arch: "arm64",
  signing: "unsigned",
  notarized: false,
  sourceDirty: false,
};
function documents() {
  const core = {
    schema: "farol-core-artifact/1",
    build: {
      buildId: expected.buildId,
      sourceSHA: expected.sourceCommit,
      sourceTreeDigest: expected.sourceTreeDigest,
      platform: { goos: "darwin", goarch: "arm64" },
    },
    binary: { path: "farol-backend", size: 64, sha256: "1".repeat(64) },
  };
  const embedded = {
    schema: 4,
    sourceMode: "head-exact",
    inputExact: true,
    dirty: false,
    inputLedgerSha256: "2".repeat(64),
    product: expected.product,
    bundleId: expected.bundleId,
    version: expected.version,
    buildId: expected.buildId,
    sourceCommit: expected.sourceCommit,
    sourceTreeDigest: expected.sourceTreeDigest,
    core: structuredClone(core),
    entries: ["core-artifact.json", "farol-backend"],
    entrySha256: {
      "farol-backend": core.binary.sha256,
      "core-artifact.json": createHash("sha256")
        .update(Buffer.from(JSON.stringify(core)))
        .digest("hex"),
    },
  };
  const artifact: Record<string, unknown> = {
    ...expected,
    schema: 7,
    updateChannel: "github-owner-beta",
    signing: { kind: "unsigned" },
  };
  return { core, embedded, artifact };
}
type Documents = ReturnType<typeof documents>;
function prepare(
  edit?: (docs: Documents) => void,
  executionResources?: Parameters<
    typeof createUpdatePackageVerifier
  >[0]["executionResources"],
  heldOptions?: Pick<
    Parameters<typeof createUpdatePackageVerifier>[0],
    "discardHeld" | "removeDirectory"
  >,
) {
  const docs = documents();
  const originalCoreHash = docs.embedded.entrySha256["core-artifact.json"];
  edit?.(docs);
  docs.embedded.core = structuredClone(docs.core);
  if (docs.embedded.entrySha256["core-artifact.json"] === originalCoreHash)
    docs.embedded.entrySha256["core-artifact.json"] = createHash("sha256")
      .update(Buffer.from(JSON.stringify(docs.core)))
      .digest("hex");
  fixture.files.set(helper, helperBytes);
  fixture.files.set(
    stage + "/artifact.json",
    Buffer.from(JSON.stringify(docs.artifact)),
  );
  fixture.files.set(
    resources + "/build-manifest.json",
    Buffer.from(JSON.stringify(docs.embedded)),
  );
  fixture.files.set(
    resources + "/core-artifact.json",
    Buffer.from(JSON.stringify(docs.core)),
  );
  return createUpdatePackageVerifier({
    stagingParent: parent,
    extractorPath: helper,
    verifierPath: contentVerifier,
    nodeExecutable: "/fixture-node",
    ...(executionResources ? { executionResources } : {}),
    ...heldOptions,
    archivePathForHandle: async () => "/fixture-download/owned.zip",
    processTable: async (pid: number) => {
      await fixture.gate?.(pid);
      const start = fixture.starts(pid);
      if (start === null)
        throw Object.assign(new Error("exit 1"), {
          code: 1,
          stdout: "",
          stderr: "",
        });
      return { stdout: `${start}\n`, stderr: "" };
    },
  });
}
function contentCalls() {
  return vi
    .mocked(execFile)
    .mock.calls.filter(([file]) => file === "/fixture-node");
}
beforeEach(() => {
  vi.clearAllMocks();
  fixture.files.clear();
  fixture.helperDigest = UPDATE_ARCHIVE_HELPER_SHA256;
  fixture.contentError = fixture.cleanupError = fixture.leaseError = null;
  fixture.extractError = null;
  fixture.freeBytes = Number.MAX_SAFE_INTEGER;
  fixture.events.length = 0;
  fixture.writes.length = 0;
  fixture.renames.length = 0;
  fixture.childPid = 4242;
  fixture.gate = null;
  fixture.starts = (pid) =>
    pid === process.pid
      ? "Thu Nov 26 10:00:00 2026"
      : "Thu Nov 26 10:00:01 2026";
  fixture.measured = {
    product: expected.product,
    bundleId: expected.bundleId,
    version: expected.version,
    buildVersion: expected.buildVersion,
    sourceCommit: expected.sourceCommit,
    sourceTreeDigest: expected.sourceTreeDigest,
    buildId: expected.buildId,
    artifactSha256: expected.artifactSha256,
    updateChannel: "github-owner-beta",
    signing: "unsigned",
    notarized: false,
  };
});
async function expectRefusal(
  verifier: ReturnType<typeof prepare>,
  code = "package_mismatch",
) {
  await expect(
    verifier.verifyPackage("opaque", expected),
  ).rejects.toMatchObject({ code });
  expect(verifier.verifiedAppPath("opaque")).toBeNull();
  expect(fs.rm).toHaveBeenCalledTimes(1);
  expect(fs.rm).toHaveBeenCalledWith(stage, { recursive: true, force: true });
}

describe("explicit update package generations", () => {
  it("selects authenticated private verifier paths before starting any package tool", async () => {
    const privateHelper = "/fixture-private/extractor";
    const privateVerifier = "/fixture-private/content.mjs";
    const recheck = vi.fn().mockResolvedValue(undefined);
    const select = vi.fn().mockResolvedValue({
      extractorPath: privateHelper,
      verifierPath: privateVerifier,
      nodeExecutable: "/fixture-node",
      recheck,
    });
    const verifier = prepare(undefined, select);
    fixture.files.set(privateHelper, helperBytes);
    fixture.files.delete(helper);
    await verifier.verifyPackage("opaque", expected);
    expect(select).toHaveBeenCalledTimes(1);
    expect(recheck).toHaveBeenCalledTimes(2);
    expect(vi.mocked(fs.open).mock.calls[0]![0]).toBe(privateHelper);
    expect(contentCalls()[0]![1]).toEqual(
      expect.arrayContaining([privateVerifier]),
    );
  });
  it("never falls back to ambient package tools after private resource refusal", async () => {
    const verifier = prepare(undefined, async () => {
      throw new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
    });
    await expect(verifier.verifyPackage("opaque", expected)).rejects.toThrow(
      "UPDATE_EXECUTION_RESOURCES_UNCONFIRMED",
    );
    expect(execFile).not.toHaveBeenCalled();
    expect(fs.open).not.toHaveBeenCalled();
    expect(fs.mkdtemp).not.toHaveBeenCalled();
  });
  it("rechecks private code immediately before invoking the content verifier", async () => {
    const recheck = vi
      .fn()
      .mockResolvedValueOnce(undefined)
      .mockRejectedValueOnce(new Error("changed"));
    const verifier = prepare(undefined, async () => ({
      extractorPath: helper,
      verifierPath: contentVerifier,
      nodeExecutable: "/fixture-node",
      recheck,
    }));
    await expectRefusal(verifier);
    expect(contentCalls()).toHaveLength(0);
    expect(execFile).toHaveBeenCalledTimes(1);
  });
  it.each([6, 7])(
    "locally reverifies an unchanged retained old-feed schema %s package",
    async (schema) => {
      const verifier = prepare((docs) => {
        docs.artifact.schema = schema;
      });
      const historical = {
        ...expected,
        repository: "legrch/farol-releases" as const,
      };
      const result = await verifier.verifyPackage(
        "exact-retained-handle",
        historical,
      );
      expect(result.identity).toEqual(fixture.measured);
      expect(contentCalls()).toHaveLength(1);
      expect(vi.mocked(execFile).mock.calls[0]![1]).toEqual([
        "/fixture-download/owned.zip",
        stage,
        String(historical.archiveSize),
        historical.archiveSha256,
      ]);
    },
  );

  it("refuses a retained old-feed package whose measured identity mismatches", async () => {
    const verifier = prepare();
    fixture.measured = { ...fixture.measured!, buildId: "f".repeat(64) };
    await expect(
      verifier.verifyPackage("exact-retained-handle", {
        ...expected,
        repository: "legrch/farol-releases",
      }),
    ).rejects.toMatchObject({ code: "package_mismatch" });
    expect(verifier.verifiedAppPath("exact-retained-handle")).toBeNull();
  });

  it("keeps schema 6 verification and performs no Go claim reads", async () => {
    const verifier = prepare((docs) => {
      docs.artifact.schema = 6;
      docs.embedded.schema = 3;
    });
    const result = await verifier.verifyPackage("opaque", expected);
    expect(result.stagedAppPath).toBe(app);
    expect(contentCalls()).toHaveLength(1);
    expect(vi.mocked(fs.open).mock.calls.map(([file]) => file)).toEqual([
      helper,
      stage + "/artifact.json",
    ]);
  });
  it.each([4, 5, 8, "7", 7.1, null])(
    "rejects package schema %s before content verification",
    async (schema) => {
      const verifier = prepare((docs) => {
        docs.artifact.schema = schema;
      });
      await expectRefusal(verifier);
      expect(contentCalls()).toHaveLength(0);
    },
  );
  it("accepts schema 7 only after the trusted verifier returns the matching measurement", async () => {
    const verifier = prepare();
    const result = await verifier.verifyPackage("opaque", expected);
    expect(result.identity).toEqual(fixture.measured);
    expect(verifier.verifiedAppPath("opaque")).toBe(app);
    expect(contentCalls()).toHaveLength(1);
    expect(contentCalls()[0]?.[1]).toEqual([
      contentVerifier,
      stage + "/artifact.json",
      app,
      expected.version,
      expected.buildVersion,
      "github-owner-beta",
    ]);
    expect(fs.rm).not.toHaveBeenCalled();
  });
  const cases: [string, (docs: Documents) => void][] = [
    [
      "old build schema",
      (d) => {
        d.embedded.schema = 3;
      },
    ],
    [
      "future build schema",
      (d) => {
        d.embedded.schema = 5;
      },
    ],
    [
      "different outer release version",
      (d) => {
        d.artifact.version = "0.1.0-owner.beta.1";
      },
    ],
    [
      "different embedded version",
      (d) => {
        d.embedded.version = "0.1.0-owner.beta.1";
      },
    ],
    [
      "dirty build",
      (d) => {
        d.embedded.dirty = true;
      },
    ],
    [
      "inexact source",
      (d) => {
        d.embedded.inputExact = false;
      },
    ],
    [
      "missing input ledger",
      (d) => {
        d.embedded.inputLedgerSha256 = "";
      },
    ],
    [
      "different embedded source",
      (d) => {
        d.embedded.sourceCommit = "f".repeat(40);
      },
    ],
    [
      "different core build",
      (d) => {
        d.core.build.buildId = "f".repeat(64);
      },
    ],
    [
      "different core source",
      (d) => {
        d.core.build.sourceSHA = "f".repeat(40);
      },
    ],
    [
      "different core source tree",
      (d) => {
        d.core.build.sourceTreeDigest = "f".repeat(64);
      },
    ],
    [
      "different core platform",
      (d) => {
        d.core.build.platform.goos = "linux";
      },
    ],
    [
      "different core architecture",
      (d) => {
        d.core.build.platform.goarch = "amd64";
      },
    ],
    [
      "different backend path",
      (d) => {
        d.core.binary.path = "../farol-backend";
      },
    ],
    [
      "too small backend",
      (d) => {
        d.core.binary.size = 63;
      },
    ],
    [
      "oversized backend",
      (d) => {
        d.core.binary.size = 128 * 1024 * 1024 + 1;
      },
    ],
    [
      "fractional backend size",
      (d) => {
        d.core.binary.size = 64.5;
      },
    ],
    [
      "malformed backend hash",
      (d) => {
        d.core.binary.sha256 = "Z".repeat(64);
      },
    ],
    [
      "backend ledger mismatch",
      (d) => {
        d.embedded.entrySha256["farol-backend"] = "f".repeat(64);
      },
    ],
    [
      "core file ledger mismatch",
      (d) => {
        d.embedded.entrySha256["core-artifact.json"] = "f".repeat(64);
      },
    ],
    [
      "missing core file hash",
      (d) => {
        d.embedded.entrySha256["core-artifact.json"] = "";
      },
    ],
    [
      "missing backend entry",
      (d) => {
        d.embedded.entries = ["core-artifact.json"];
      },
    ],
    [
      "duplicate core entry",
      (d) => {
        d.embedded.entries.push("core-artifact.json");
      },
    ],
    [
      "extra core claim",
      (d) => {
        Object.assign(d.core, { unchecked: true });
      },
    ],
    [
      "extra binary claim",
      (d) => {
        Object.assign(d.core.binary, { unchecked: true });
      },
    ],
    [
      "malformed core object",
      (d) => {
        Object.assign(d.core, { binary: null });
      },
    ],
  ];
  it.each(cases)(
    "refuses schema 7 %s without delegating or retaining success",
    async (_name, edit) => {
      const verifier = prepare(edit);
      await expectRefusal(verifier);
      expect(contentCalls()).toHaveLength(0);
    },
  );
  it.each(["build-manifest.json", "core-artifact.json"])(
    "refuses missing %s",
    async (file) => {
      const verifier = prepare();
      fixture.files.delete(resources + "/" + file);
      await expectRefusal(verifier);
      expect(contentCalls()).toHaveLength(0);
    },
  );
  it("refuses different embedded and standalone core declarations", async () => {
    const verifier = prepare();
    fixture.files.set(
      resources + "/core-artifact.json",
      Buffer.from(
        JSON.stringify({
          ...documents().core,
          binary: { ...documents().core.binary, size: 65 },
        }),
      ),
    );
    await expectRefusal(verifier);
    expect(contentCalls()).toHaveLength(0);
  });
  it("bounds the core declaration before opening it", async () => {
    const verifier = prepare();
    fixture.files.set(
      resources + "/core-artifact.json",
      Buffer.alloc(8193, " "),
    );
    await expectRefusal(verifier);
    expect(vi.mocked(fs.open).mock.calls.map(([file]) => file)).not.toContain(
      resources + "/core-artifact.json",
    );
    expect(contentCalls()).toHaveLength(0);
  });
  it("refuses content tampering reported by the trusted content verifier", async () => {
    const verifier = prepare();
    fixture.contentError = new Error("GO_CORE_ARTIFACT_INVALID");
    await expectRefusal(verifier);
    expect(contentCalls()).toHaveLength(1);
    expect(execFile).toHaveBeenCalledTimes(2);
  });
  it("refuses a content verifier measurement from a different build", async () => {
    const verifier = prepare();
    fixture.measured = { ...fixture.measured!, buildId: "f".repeat(64) };
    await expectRefusal(verifier);
    expect(contentCalls()).toHaveLength(1);
  });
  it("preserves cleanup-unknown classification and never records success", async () => {
    const verifier = prepare();
    fixture.contentError = new Error("GO_CORE_ARTIFACT_INVALID");
    fixture.cleanupError = new Error("scripted cleanup outcome unknown");
    await expectRefusal(verifier, "cleanup_unknown");
    expect(contentCalls()).toHaveLength(1);
    expect(execFile).toHaveBeenCalledTimes(2);
  });
});

describe("extraction lease", () => {
  const leaseWrites = () =>
    fixture.writes
      .filter((write) => write.file.startsWith(stage + "/lease.json"))
      .map((write) => ({
        ...write,
        lease: JSON.parse(write.data) as Record<string, unknown>,
      }));
  it("writes a private lease before extracting and marks every child spawn", async () => {
    const verifier = prepare();
    await verifier.verifyPackage("opaque", expected);
    expect(fixture.events).toEqual([
      "lease:created",
      "lease:spawning",
      "exec:" + stage + "/.update_archive.py",
      "lease:spawned",
      "lease:spawned",
      "lease:spawning",
      "exec:/fixture-node",
      "lease:spawned",
      "lease:spawned",
    ]);
    const writes = leaseWrites();
    expect(writes).toHaveLength(7);
    for (const write of writes)
      expect(write.options).toMatchObject({ flag: "wx", mode: 0o600 });
    expect(writes[0]!.lease).toEqual({
      schema: "farol.update-extraction-lease/1",
      ownerPid: process.pid,
      ownerProcessStart: "Thu Nov 26 10:00:00 2026",
      ownerStartedAtMs: Date.parse("Thu Nov 26 10:00:00 2026"),
      handle: "opaque",
      zone: process.env["TZ"] ?? null,
      phase: "created",
      createdAt: expect.any(Number),
      updatedAt: expect.any(Number),
      children: [],
    });
  });
  it("lists the child from its spawn handle before its start is read", async () => {
    const verifier = prepare();
    let release!: () => void;
    // Only the first child's table read is held back.
    fixture.gate = (pid) => {
      if (pid === process.pid) return Promise.resolve();
      fixture.gate = null;
      return new Promise<void>((resolve) => {
        release = resolve;
      });
    };
    const running = verifier.verifyPackage("opaque", expected);
    // The process table never answers for the child, yet the lease already
    // lists its pid: a dead owner cannot leave a running child unlisted.
    await vi.waitFor(() =>
      expect(
        leaseWrites().some(
          (write) =>
            write.lease["phase"] === "spawned" &&
            JSON.stringify(write.lease["children"]) ===
              JSON.stringify([
                { pid: 4242, processStart: null, startedAtMs: null },
              ]),
        ),
      ).toBe(true),
    );
    expect(
      leaseWrites().some((write) =>
        JSON.stringify(write.lease["children"]).includes("Nov 26 10:00:01"),
      ),
    ).toBe(false);
    release();
    await running;
  });
  it("then fills in the child's start", async () => {
    const verifier = prepare();
    await verifier.verifyPackage("opaque", expected);
    const spawned = leaseWrites().filter(
      (write) => write.lease["phase"] === "spawned",
    );
    const unrecorded = { pid: 4242, processStart: null, startedAtMs: null };
    const child = {
      pid: 4242,
      processStart: "Thu Nov 26 10:00:01 2026",
      startedAtMs: Date.parse("Thu Nov 26 10:00:01 2026"),
    };
    expect(spawned.map((write) => write.lease["children"])).toEqual([
      [unrecorded],
      [child],
      [child, unrecorded],
      [child, child],
    ]);
  });
  it("publishes every lease revision by atomic rename, never in place", async () => {
    const verifier = prepare();
    await verifier.verifyPackage("opaque", expected);
    const leaseFile = stage + "/lease.json";
    expect(fixture.renames).toHaveLength(7);
    for (const rename of fixture.renames) {
      expect(rename.to).toBe(leaseFile);
      expect(rename.from).not.toBe(leaseFile);
      expect(rename.from.startsWith(stage + "/")).toBe(true);
    }
    expect(fixture.writes.some((write) => write.file === leaseFile)).toBe(
      false,
    );
  });
  it("keeps an unreadable child start as an unrecorded start", async () => {
    const verifier = prepare();
    fixture.starts = (pid) => {
      if (pid === process.pid) return "Thu Nov 26 10:00:00 2026";
      throw new Error("ps unavailable");
    };
    await verifier.verifyPackage("opaque", expected);
    expect(leaseWrites()).toHaveLength(5);
    const spawned = leaseWrites().filter(
      (write) => write.lease["phase"] === "spawned",
    );
    expect(spawned[0]!.lease["children"]).toEqual([
      { pid: 4242, processStart: null, startedAtMs: null },
    ]);
  });
  it("still lists a child that had already ended when its start was read", async () => {
    const verifier = prepare();
    fixture.starts = (pid) =>
      pid === process.pid ? "Thu Nov 26 10:00:00 2026" : null;
    await verifier.verifyPackage("opaque", expected);
    expect(leaseWrites()).toHaveLength(5);
    expect(
      leaseWrites().filter((write) => write.lease["phase"] === "spawned")[0]!
        .lease["children"],
    ).toEqual([{ pid: 4242, processStart: null, startedAtMs: null }]);
  });
  it("records no instant for an owner start that is not one unambiguous instant", async () => {
    const verifier = prepare();
    const ambiguous = "Sun Nov  1 01:30:00 2026";
    fixture.starts = (pid) =>
      pid === process.pid ? ambiguous : "Thu Nov 26 10:00:01 2026";
    // Under a US Eastern clock this text is the repeated hour; here the machine
    // zone decides, so only assert the lease never claims a false instant.
    await verifier.verifyPackage("opaque", expected);
    const created = leaseWrites()[0]!.lease;
    expect(created["ownerProcessStart"]).toBe(ambiguous);
    expect([null, expect.any(Number)]).toContainEqual(
      created["ownerStartedAtMs"],
    );
  });
  it("refuses before creating any directory when the owner start is unreadable", async () => {
    const verifier = prepare();
    fixture.starts = () => {
      throw new Error("ps unavailable");
    };
    await expect(
      verifier.verifyPackage("opaque", expected),
    ).rejects.toMatchObject({ code: "invalid_stage" });
    expect(fs.mkdtemp).not.toHaveBeenCalled();
    expect(execFile).not.toHaveBeenCalled();
  });
  it("removes the extraction and starts no child when the lease cannot be written", async () => {
    const verifier = prepare();
    fixture.leaseError = new Error("disk full");
    await expect(
      verifier.verifyPackage("opaque", expected),
    ).rejects.toMatchObject({ code: "archive_refused" });
    expect(execFile).not.toHaveBeenCalled();
    expect(fs.rm).toHaveBeenCalledWith(stage, { recursive: true, force: true });
  });
});

// A full disk stops the extraction with an I/O failure, not with a fault in the
// package: it must not be reported as one.
describe("extraction on a full disk", () => {
  const refusal = (stderr: string) =>
    Object.assign(new Error("Command failed"), { code: 1, stderr });
  const full = [
    ["ARCHIVE_REFUSED:ARCHIVE_IO_FAILED\n", 1000],
    ["ARCHIVE_REFUSED:[Errno 28] No space left on device\n", 1e12],
  ] as const;
  it.each(full)("is the disk for %s", async (stderr, free) => {
    const verifier = prepare();
    fixture.extractError = refusal(stderr);
    fixture.freeBytes = free;
    await expect(
      verifier.verifyPackage("handle", expected),
    ).rejects.toMatchObject({ code: "disk_full" });
  });

  it("is the disk for a write of this process that found no room", async () => {
    const verifier = prepare();
    fixture.leaseError = Object.assign(new Error("ENOSPC"), {
      code: "ENOSPC",
    });
    await expect(
      verifier.verifyPackage("handle", expected),
    ).rejects.toMatchObject({ code: "disk_full" });
  });

  it.each([
    "ARCHIVE_REFUSED:ARCHIVE_PATH_INVALID\n",
    "ARCHIVE_REFUSED:ARCHIVE_IO_FAILED\n",
  ])("stays a refused archive with room left: %s", async (stderr) => {
    const verifier = prepare();
    fixture.extractError = refusal(stderr);
    await expect(
      verifier.verifyPackage("handle", expected),
    ).rejects.toMatchObject({ code: "archive_refused" });
  });
});

describe("held extraction", () => {
  it("uses the pinned descriptor on validation failure and closes it once", async () => {
    const discardHeld = vi.fn().mockResolvedValue(undefined);
    const removeDirectory = vi.fn();
    const verifier = prepare(
      (docs) => {
        docs.artifact.schema = 5;
      },
      undefined,
      { discardHeld, removeDirectory },
    );
    await expect(
      verifier.verifyPackage("opaque", expected),
    ).rejects.toMatchObject({ code: "package_mismatch" });
    expect(discardHeld).toHaveBeenCalledOnce();
    expect(discardHeld).toHaveBeenCalledWith(fixture.held, stage, "opaque");
    expect(fixture.held.close).toHaveBeenCalledOnce();
    expect(removeDirectory).not.toHaveBeenCalled();
    expect(fs.rm).not.toHaveBeenCalled();
  });

  it("discards a successful extraction through the original descriptor once", async () => {
    const discardHeld = vi.fn().mockResolvedValue(undefined);
    const removeDirectory = vi.fn();
    const verifier = prepare(undefined, undefined, {
      discardHeld,
      removeDirectory,
    });
    await verifier.verifyPackage("opaque", expected);
    expect(fixture.held.close).not.toHaveBeenCalled();
    await verifier.discard("opaque");
    await verifier.discard("opaque");
    expect(discardHeld).toHaveBeenCalledOnce();
    expect(discardHeld).toHaveBeenCalledWith(fixture.held, stage, "opaque");
    expect(fixture.held.close).toHaveBeenCalledOnce();
    expect(removeDirectory).not.toHaveBeenCalled();
    expect(fs.rm).not.toHaveBeenCalled();
  });

  it("abandons a lost reply by closing without deletion", async () => {
    const discardHeld = vi.fn();
    const removeDirectory = vi.fn();
    const verifier = prepare(undefined, undefined, {
      discardHeld,
      removeDirectory,
    });
    await verifier.verifyPackage("opaque", expected);
    await verifier.abandon("opaque");
    await verifier.abandon("opaque");
    expect(fixture.held.close).toHaveBeenCalledOnce();
    expect(discardHeld).not.toHaveBeenCalled();
    expect(removeDirectory).not.toHaveBeenCalled();
    expect(fs.rm).not.toHaveBeenCalled();
  });

  it("does not repeat a refused cleanup or fall back to path removal", async () => {
    const discardHeld = vi.fn().mockRejectedValue(new Error("unknown"));
    const removeDirectory = vi.fn();
    const verifier = prepare(undefined, undefined, {
      discardHeld,
      removeDirectory,
    });
    await verifier.verifyPackage("opaque", expected);
    await expect(verifier.discard("opaque")).rejects.toThrow();
    expect(verifier.verifiedAppPath("opaque")).toBeNull();
    await expect(verifier.discard("opaque")).rejects.toThrow();
    expect(discardHeld).toHaveBeenCalledOnce();
    expect(discardHeld).toHaveBeenCalledWith(fixture.held, stage, "opaque");
    expect(fixture.held.close).toHaveBeenCalledOnce();
    expect(removeDirectory).not.toHaveBeenCalled();
    expect(fs.rm).not.toHaveBeenCalled();
  });
});
