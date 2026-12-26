import { afterEach, describe, expect, it, vi } from "vitest";
const race = vi.hoisted(() => ({
  afterMetadata: null as null | ((file: unknown) => Promise<void>),
  onRead: null as null | ((file: unknown) => Promise<"short" | void>),
  onSync: null as null | ((file: unknown) => Promise<void>),
  onMkdir: null as null | ((file: unknown) => Promise<void>),
  onWrite: null as null | ((file: unknown) => Promise<void>),
  onClose: null as null | ((file: unknown) => Promise<void>),
  ownerUid: null as number | null,
}));
vi.mock("node:fs/promises", async (original) => {
  const actual = await original<typeof import("node:fs/promises")>();
  return {
    ...actual,
    lstat: async (...args: Parameters<typeof actual.lstat>) => {
      const info = await actual.lstat(...args);
      await race.afterMetadata?.(args[0]);
      return race.ownerUid === null ||
        typeof args[0] !== "string" ||
        !args[0].endsWith(".zip")
        ? info
        : Object.assign(Object.create(Object.getPrototypeOf(info)), info, {
            uid: args[1]?.bigint ? BigInt(race.ownerUid) : race.ownerUid,
          });
    },
    mkdir: async (...args: Parameters<typeof actual.mkdir>) => {
      await race.onMkdir?.(args[0]);
      return actual.mkdir(...args);
    },
    open: async (...args: Parameters<typeof actual.open>) => {
      const file = await actual.open(...args);
      return new Proxy(file, {
        get(target, property) {
          if (property === "stat")
            return async (...options: Parameters<typeof file.stat>) => {
              const info = await target.stat(...options);
              await race.afterMetadata?.(args[0]);
              return info;
            };
          if (property === "read")
            return async (
              buffer: Buffer,
              offset: number,
              length: number,
              position: number,
            ) => {
              if ((await race.onRead?.(args[0])) === "short")
                return { bytesRead: 0, buffer };
              return target.read(buffer, offset, length, position);
            };
          if (property === "write")
            return async (...options: unknown[]) => {
              await race.onWrite?.(args[0]);
              return (target.write as (...a: unknown[]) => unknown).apply(
                target,
                options,
              );
            };
          if (property === "sync")
            return async () => {
              await race.onSync?.(args[0]);
              await target.sync();
            };
          if (property === "close")
            return async () => {
              await target.close();
              await race.onClose?.(args[0]);
            };
          const value: unknown = Reflect.get(target, property, target);
          return typeof value === "function" ? value.bind(target) : value;
        },
      });
    },
  };
});
import { createHash, randomUUID } from "node:crypto";
import {
  chmod,
  link,
  lstat,
  mkdir,
  mkdtemp,
  readFile,
  readdir,
  realpath,
  rename,
  rm,
  symlink,
  unlink,
  writeFile,
} from "node:fs/promises";
import path from "node:path";
import { PackageVerificationError } from "../../src/modules/release/infra/native/verifier";
import { tmpdir } from "node:os";
import {
  createGithubUpdateTransport,
  type GithubUpdateTransport,
  type HttpsResponse,
  type OpenHttps,
} from "../../src/modules/release/infra/native/transport";
import {
  GITHUB_RELEASES_API,
  type ReleaseManifest,
} from "../../src/modules/release/domain/github";

// All responses are scripted in memory. No test makes a GitHub or other network request.
const manifestAsset =
  "https://github.com/legrch/farol/releases/download/v0.1.1/farol-release.json";
const cdn =
  "https://release-assets.githubusercontent.com/opaque?signature=fixture";
const manifest: ReleaseManifest = {
  schema: "farol.github-release/1",
  repository: "legrch/farol",
  channel: "stable",
  product: "Farol",
  bundleId: "io.github.legrch.farol",
  version: "0.1.1",
  buildVersion: "2",
  sourceCommit: "b".repeat(40),
  sourceTreeDigest: "c".repeat(64),
  buildId: "a".repeat(64),
  artifactSha256: "d".repeat(64),
  archiveSha256: "e".repeat(64),
  archiveName: "Farol-0.1.1-darwin-arm64.zip",
  archiveSize: 3,
  platform: "darwin",
  arch: "arm64",
  signing: "unsigned",
  notarized: false,
  sourceDirty: false,
};
const roots: string[] = [];
const archiveManifest = (bytes: Buffer): ReleaseManifest => ({
  ...manifest,
  archiveSize: bytes.length,
  archiveSha256: createHash("sha256").update(bytes).digest("hex"),
});

async function privateRoot(): Promise<string> {
  const root = await realpath(
    await mkdtemp(path.join(tmpdir(), "farol-github-transport-")),
  );
  roots.push(root);
  return root;
}
async function expectEmptySlot(directory: string): Promise<void> {
  const names = await readdir(directory);
  expect(names).toHaveLength(1);
  expect((await lstat(path.join(directory, names[0]!))).size).toBe(0);
}

afterEach(async () => {
  race.afterMetadata = null;
  race.onRead = null;
  race.onSync = null;
  race.onMkdir = null;
  race.onWrite = null;
  race.onClose = null;
  race.ownerUid = null;
  for (const root of roots.splice(0)) {
    await chmod(root, 0o700).catch(() => undefined);
    await chmod(path.join(root, "github-updates"), 0o700).catch(
      () => undefined,
    );
    await rm(root, { recursive: true, force: true });
  }
});

function response(
  statusCode: number,
  chunks: readonly Uint8Array[] = [],
  headers: Record<string, string> = {},
  complete = true,
): HttpsResponse {
  return {
    statusCode,
    headers,
    body: {
      async *[Symbol.asyncIterator]() {
        for (const chunk of chunks) yield chunk;
      },
    },
    complete: () => complete,
    destroy: vi.fn(),
  };
}

function scripted(...replies: HttpsResponse[]): OpenHttps {
  const next = [...replies];
  return vi.fn(async () => {
    const reply = next.shift();
    if (!reply) throw new Error("unexpected network request");
    return reply;
  });
}

function transport(root: string, openHttps: OpenHttps = scripted()) {
  const verifyPackage = vi.fn(async () => ({
    identity: {
      product: "Farol",
      bundleId: "io.github.legrch.farol",
      version: "0.1.1",
      buildVersion: "2",
      updateChannel: "github-stable",
      buildId: "a".repeat(64),
      sourceCommit: "b".repeat(40),
      sourceTreeDigest: "c".repeat(64),
      artifactSha256: "d".repeat(64),
      signing: "unsigned",
      notarized: false,
    },
    stagedAppPath: "/fixture/stage/Farol.app",
    stagingRoot: "/fixture/stage",
  }));
  return {
    instance: createGithubUpdateTransport({
      privateStateDirectory: root,
      openHttps,
      verifyPackage,
    }),
    verifyPackage,
  };
}

/** Import `bytes` from a file beside the update folder. */
async function importing(
  instance: GithubUpdateTransport,
  root: string,
  bytes: Buffer,
) {
  const source = path.join(root, `selected-${randomUUID()}`);
  await writeFile(source, bytes, { mode: 0o600 });
  return instance.importLocal(source, archiveManifest(bytes));
}

/** A private archive that `instance` staged, by its handle. */
async function staged(...given: Parameters<typeof importing>) {
  const result = await importing(...given);
  if (!result.ok) throw new Error(JSON.stringify(result));
  return result.value.handle;
}

describe("GitHub release feed URL policy (pure scripted responses)", () => {
  it("reads only the new catalogue and its pinned manifest redirect", async () => {
    const openHttps = scripted(
      response(200, [Buffer.from("[]")]),
      response(302, [], { location: cdn }),
      response(200, [Buffer.from('{"repository":"legrch/farol"}')]),
    );
    const { instance } = transport("/unused-source-fixture", openHttps);
    expect(await instance.fetchJson(GITHUB_RELEASES_API, 1024)).toMatchObject({
      ok: true,
      value: { value: [], finalUrl: GITHUB_RELEASES_API, redirects: [] },
    });
    expect(await instance.fetchJson(manifestAsset, 1024)).toMatchObject({
      ok: true,
      value: {
        value: { repository: "legrch/farol" },
        finalUrl: cdn,
        redirects: [manifestAsset, cdn],
      },
    });
    expect(vi.mocked(openHttps).mock.calls.map(([url]) => url)).toEqual([
      "https://api.github.com/repos/legrch/farol/releases?per_page=100",
      manifestAsset,
      cdn,
    ]);
  });

  it.each([
    "https://api.github.com/repos/legrch/farol-releases/releases?per_page=100",
    "https://api.github.com/repos/legrch/farol/releases/latest",
    "https://api.github.com/repos/other/farol/releases?per_page=100",
    "https://github.com/legrch/farol-releases/releases/download/v0.1.1/farol-release.json",
    "https://github.com/legrch/farol-releases/releases/download/v0.1.1/Farol-0.1.1-darwin-arm64.zip",
    "https://github.com/other/farol/releases/download/v0.1.1/file.zip",
    "https://github.com/legrch/other/releases/download/v0.1.1/file.zip",
    "https://github.com/legrch/farol/releases/download/v0.1.1/file.zip?override=old",
  ])("refuses retired and foreign URLs before any IO (%s)", async (url) => {
    const openHttps = scripted();
    const { instance } = transport("/unused-source-fixture", openHttps);
    expect(await instance.fetchJson(url, 1024)).toMatchObject({
      ok: false,
      reason: "invalid_url",
    });
    expect(openHttps).not.toHaveBeenCalled();
  });

  it("refuses a new-feed redirect back to the old asset repository", async () => {
    const openHttps = scripted(
      response(302, [], {
        location: manifestAsset.replace("/farol/", "/farol-releases/"),
      }),
    );
    const { instance } = transport("/unused-source-fixture", openHttps);
    expect(await instance.fetchJson(manifestAsset, 1024)).toMatchObject({
      ok: false,
      reason: "redirect",
    });
    expect(openHttps).toHaveBeenCalledTimes(1);
  });
});

describe("GitHub HTTPS transport", () => {
  it.each(["opening", "streaming"] as const)(
    "cancels the owned %s request and asks for nothing more",
    async (phase) => {
      const root = await privateRoot();
      let reached!: () => void;
      const started = new Promise<void>((resolve) => {
        reached = resolve;
      });
      let release!: () => void;
      let seenSignal: AbortSignal | undefined;
      const network: OpenHttps = vi.fn(
        async (_url, _headers, _timeout, signal) => {
          seenSignal = signal;
          const stopped = new Promise<never>((_resolve, reject) => {
            release = () => reject(new Error("fixture cancelled"));
            signal?.addEventListener("abort", release, { once: true });
          });
          if (phase === "opening") {
            reached();
            return stopped;
          }
          return {
            ...response(200),
            body: {
              async *[Symbol.asyncIterator]() {
                yield Buffer.from("partial");
                reached();
                await stopped;
              },
            },
            complete: () => false,
          };
        },
      );
      const { instance } = transport(root, network);
      const reading = instance.fetchJson(GITHUB_RELEASES_API, 100);
      await started;
      instance.cancelPending?.();
      const cancelledByTransport = seenSignal?.aborted === true;
      // Also settle the scripted response on RED.
      release();
      const result = await reading;
      expect(cancelledByTransport).toBe(true);
      expect(result).toMatchObject({
        ok: false,
        certainty: "known",
      });
      expect(await instance.fetchJson(GITHUB_RELEASES_API, 100)).toMatchObject({
        ok: false,
      });
      expect(network).toHaveBeenCalledTimes(1);
    },
  );

  it("reclaims matching retained bytes in a cold transport and reuses the empty slot", async () => {
    const root = await privateRoot();
    const bytes = Buffer.from("retained archive");
    const handle = await staged(transport(root).instance, root, bytes);
    const network = scripted();
    const cold = transport(root, network);
    expect(
      await cold.instance.reclaimRetained(handle, archiveManifest(bytes)),
    ).toMatchObject({
      ok: true,
    });
    expect(network).not.toHaveBeenCalled();
    await expectEmptySlot(path.dirname(handle));
    expect(cold.verifyPackage).not.toHaveBeenCalled();
    expect(await staged(cold.instance, root, Buffer.from("NEW"))).toBe(handle);
  });

  it("rejects absent, malformed, wrong hash, wrong size and oversized manifests without mutation", async () => {
    const root = await privateRoot();
    const bytes = Buffer.from("retained archive");
    const handle = await staged(transport(root).instance, root, bytes);
    const cold = transport(root).instance;
    const good = archiveManifest(bytes);
    const stage = path.dirname(handle);
    expect(
      await cold.reclaimRetained(
        path.join(stage, "00000000-0000-0000-0000-000000000000.zip"),
        good,
      ),
    ).toMatchObject({ ok: false, certainty: "known" });
    expect(
      await cold.reclaimRetained(path.join(stage, "not-a-uuid.zip"), good),
    ).toMatchObject({ ok: false, certainty: "known" });
    expect(
      await cold.reclaimRetained(handle, {
        ...good,
        archiveSha256: "0".repeat(64),
      }),
    ).toMatchObject({ ok: false, certainty: "known" });
    expect(
      await cold.reclaimRetained(handle, {
        ...good,
        archiveSize: bytes.length - 1,
      }),
    ).toMatchObject({ ok: false, certainty: "known" });
    expect(
      await cold.reclaimRetained(handle, {
        ...good,
        archiveSize: 2_147_483_649,
      }),
    ).toMatchObject({ ok: false, certainty: "known" });
    expect(await readFile(handle)).toEqual(bytes);
  });

  it("rejects special, unowned, public and aliased retained handles", async () => {
    const root = await privateRoot();
    const bytes = Buffer.from("retained archive");
    const handle = await staged(transport(root).instance, root, bytes);
    const good = archiveManifest(bytes);
    const cold = transport(root).instance;
    const outside = path.join(root, "outside.zip");
    await writeFile(outside, bytes, { mode: 0o600 });
    await rename(handle, handle + ".saved");
    await symlink(outside, handle);
    expect(await cold.reclaimRetained(handle, good)).toMatchObject({
      ok: false,
    });
    await unlink(handle);
    await mkdir(handle);
    expect(await cold.reclaimRetained(handle, good)).toMatchObject({
      ok: false,
    });
    await rm(handle, { recursive: true });
    await link(handle + ".saved", handle);
    expect(await cold.reclaimRetained(handle, good)).toMatchObject({
      ok: false,
    });
    await unlink(handle + ".saved");
    await chmod(handle, 0o644);
    expect(await cold.reclaimRetained(handle, good)).toMatchObject({
      ok: false,
    });
    await chmod(handle, 0o600);
    race.ownerUid = process.getuid!() + 1;
    expect(await cold.reclaimRetained(handle, good)).toMatchObject({
      ok: false,
    });
    race.ownerUid = null;
    expect(await readFile(handle)).toEqual(bytes);
  });

  it("treats an already empty owned handle as completed reclamation without writing", async () => {
    const root = await privateRoot();
    const bytes = Buffer.from("retained archive");
    const first = transport(root).instance;
    const handle = await staged(first, root, bytes);
    expect(await first.discard(handle)).toMatchObject({
      ok: true,
    });
    const cold = transport(root).instance;
    race.onRead = async () => {
      throw new Error("unexpected read");
    };
    race.onSync = async () => {
      throw new Error("unexpected sync");
    };
    expect(
      await cold.reclaimRetained(handle, archiveManifest(bytes)),
    ).toMatchObject({ ok: true });
    await expectEmptySlot(path.dirname(handle));
  });

  it("preserves a replacement installed between metadata check and open", async () => {
    const root = await privateRoot();
    const bytes = Buffer.from("retained archive");
    const handle = await staged(transport(root).instance, root, bytes);
    race.afterMetadata = async (file) => {
      if (file !== handle) return;
      race.afterMetadata = null;
      await rename(handle, handle + ".original");
      await writeFile(handle, bytes, { mode: 0o600 });
    };
    expect(
      await transport(root).instance.reclaimRetained(
        handle,
        archiveManifest(bytes),
      ),
    ).toMatchObject({ ok: false, certainty: "unknown" });
    expect(await readFile(handle)).toEqual(bytes);
    expect(await readFile(handle + ".original")).toEqual(bytes);
  });

  it("reports unknown for a short read or a replacement during bounded reading", async () => {
    const root = await privateRoot();
    const bytes = Buffer.from("retained archive");
    const handle = await staged(transport(root).instance, root, bytes);
    const cold = transport(root).instance;
    race.onRead = async () => "short";
    expect(
      await cold.reclaimRetained(handle, archiveManifest(bytes)),
    ).toMatchObject({ ok: false, certainty: "unknown" });
    race.onRead = async (file) => {
      if (file !== handle) return;
      race.onRead = null;
      await rename(handle, handle + ".original");
      await writeFile(handle, bytes, { mode: 0o600 });
    };
    expect(
      await cold.reclaimRetained(handle, archiveManifest(bytes)),
    ).toMatchObject({ ok: false, certainty: "unknown" });
    expect(await readFile(handle)).toEqual(bytes);
    expect(await readFile(handle + ".original")).toEqual(bytes);
  });

  it("never reports successful reclamation after sync or close fails", async () => {
    for (const failing of ["sync", "close"] as const) {
      const root = await privateRoot();
      const bytes = Buffer.from("retained archive");
      const handle = await staged(transport(root).instance, root, bytes);
      const cold = transport(root).instance;
      const fault = async (file: unknown) => {
        if (file === handle) throw new Error("injected failure");
      };
      if (failing === "sync") race.onSync = fault;
      else race.onClose = fault;
      expect(
        await cold.reclaimRetained(handle, archiveManifest(bytes)),
      ).toMatchObject({ ok: false, certainty: "unknown" });
      race.onSync = null;
      race.onClose = null;
      await expectEmptySlot(path.dirname(handle));
    }
  });

  it("never deletes a replacement installed after the cleanup metadata check", async () => {
    const root = await privateRoot();
    const { instance } = transport(root);
    const handle = await staged(instance, root, Buffer.from("ZIP"));
    race.afterMetadata = async (file) => {
      if (file !== handle) return;
      race.afterMetadata = null;
      await rename(handle, handle + ".original");
      await writeFile(handle, "replacement", { mode: 0o600 });
    };
    expect(await instance.discard(handle)).toMatchObject({
      ok: false,
      certainty: "unknown",
    });
    expect(await readFile(handle, "utf8")).toBe("replacement");
  });
  it("discards only an unchanged archive issued by this transport", async () => {
    const root = await privateRoot();
    const { instance } = transport(root);
    const handle = await staged(instance, root, Buffer.from("ZIP"));
    const foreign = path.join(root, "outside.zip");
    await writeFile(foreign, "keep");
    expect(await instance.discard(foreign)).toMatchObject({
      ok: false,
      reason: "invalid_handle",
    });
    expect(await readFile(foreign, "utf8")).toBe("keep");
    expect(await instance.discard(handle)).toMatchObject({
      ok: true,
    });
    await expectEmptySlot(path.dirname(handle));
    expect(await staged(instance, root, Buffer.from("NEW"))).toBe(handle);
    expect(await readFile(handle, "utf8")).toBe("NEW");
    expect(await instance.discard(handle)).toMatchObject({
      ok: true,
    });
    await expectEmptySlot(path.dirname(handle));
  });
  it("preserves a replaced archive and reports unknown cleanup", async () => {
    const root = await privateRoot();
    const { instance } = transport(root);
    const handle = await staged(instance, root, Buffer.from("ZIP"));
    await unlink(handle);
    await writeFile(handle, "replacement", { mode: 0o600 });
    expect(await instance.discard(handle)).toMatchObject({
      ok: false,
      reason: "stage_cleanup",
      certainty: "unknown",
    });
    expect(await readFile(handle, "utf8")).toBe("replacement");
  });
  it("does not downgrade a failed extraction cleanup to a retryable mismatch", async () => {
    const root = await privateRoot();
    const { instance, verifyPackage } = transport(root);
    const handle = await staged(instance, root, Buffer.from("ZIP"));
    verifyPackage.mockRejectedValue(
      new PackageVerificationError("cleanup_unknown"),
    );
    expect(await instance.verifyPackage(handle, manifest)).toMatchObject({
      ok: false,
      certainty: "unknown",
      reason: "stage_cleanup",
    });
    expect(await readFile(handle, "utf8")).toBe("ZIP");
  });
  it("reports retained verification capacity without claiming a bad archive", async () => {
    const root = await privateRoot();
    const { instance, verifyPackage } = transport(root);
    const handle = await staged(instance, root, Buffer.from("ZIP"));
    verifyPackage.mockRejectedValue(
      new PackageVerificationError("stage_capacity"),
    );
    expect(await instance.verifyPackage(handle, manifest)).toEqual({
      ok: false,
      kind: "stage_unavailable",
      reason: "stage_capacity",
      certainty: "known",
    });
    expect(await readFile(handle, "utf8")).toBe("ZIP");
    expect(verifyPackage).toHaveBeenCalledTimes(1);
  });
  it("fetches bounded pinned API JSON without credentials", async () => {
    const root = await privateRoot();
    const openHttps = scripted(
      response(200, [Buffer.from('[{"tag_name":"v0.1.1"}]')]),
    );
    const { instance } = transport(root, openHttps);
    expect(await instance.fetchJson(GITHUB_RELEASES_API, 1024)).toMatchObject({
      ok: true,
      value: {
        value: [{ tag_name: "v0.1.1" }],
        finalUrl: GITHUB_RELEASES_API,
        redirects: [],
      },
    });
    expect(openHttps).toHaveBeenCalledTimes(1);
    const [url, headers, timeout] = vi.mocked(openHttps).mock.calls[0]!;
    expect(url).toBe(GITHUB_RELEASES_API);
    expect(timeout).toBe(30_000);
    expect(Object.keys(headers).map((key) => key.toLowerCase())).not.toContain(
      "authorization",
    );
    expect(Object.keys(headers).map((key) => key.toLowerCase())).not.toContain(
      "cookie",
    );
  });

  it("accepts one pinned asset-to-CDN redirect and rejects API, foreign or repeated redirects", async () => {
    const root = await privateRoot();
    const good = transport(
      root,
      scripted(
        response(302, [], { location: cdn }),
        response(200, [Buffer.from("{}")]),
      ),
    ).instance;
    expect(await good.fetchJson(manifestAsset, 1024)).toMatchObject({
      ok: true,
      value: { value: {}, finalUrl: cdn, redirects: [manifestAsset, cdn] },
    });
    const apiRedirect = transport(
      root,
      scripted(response(302, [], { location: cdn })),
    ).instance;
    expect(
      await apiRedirect.fetchJson(GITHUB_RELEASES_API, 1024),
    ).toMatchObject({
      ok: false,
      reason: "redirect",
      certainty: "known",
    });
    const foreign = transport(
      root,
      scripted(response(302, [], { location: "https://evil.example/asset" })),
    ).instance;
    expect(await foreign.fetchJson(manifestAsset, 1024)).toMatchObject({
      ok: false,
      reason: "redirect",
    });
    const repeated = transport(
      root,
      scripted(
        response(302, [], { location: cdn }),
        response(302, [], { location: cdn }),
      ),
    ).instance;
    expect(await repeated.fetchJson(manifestAsset, 1024)).toMatchObject({
      ok: false,
      reason: "redirect",
    });
  });

  it("rejects foreign inputs without opening a socket", async () => {
    const root = await privateRoot();
    const openHttps = scripted();
    const { instance } = transport(root, openHttps);
    expect(
      await instance.fetchJson(
        "https://api.github.com/repos/other/repo/releases",
        100,
      ),
    ).toMatchObject({ ok: false, reason: "invalid_url" });
    expect(
      await instance.fetchJson(
        "http://github.com/legrch/farol/releases/download/v1/farol-release.json",
        100,
      ),
    ).toMatchObject({ ok: false, reason: "invalid_url" });
    expect(openHttps).not.toHaveBeenCalled();
  });

  it("bounds content length and measured streaming bytes", async () => {
    const root = await privateRoot();
    const announced = transport(
      root,
      scripted(response(200, [], { "content-length": "999" })),
    ).instance;
    expect(await announced.fetchJson(GITHUB_RELEASES_API, 4)).toMatchObject({
      ok: false,
      kind: "oversize",
      reason: "limit",
    });
    const streamed = transport(
      root,
      scripted(response(200, [Buffer.from("ab"), Buffer.from("cde")])),
    ).instance;
    expect(await streamed.fetchJson(GITHUB_RELEASES_API, 4)).toMatchObject({
      ok: false,
      kind: "oversize",
      reason: "limit",
    });
  });

  it("classifies incomplete streams and transport failures without retry", async () => {
    const root = await privateRoot();
    const incomplete = transport(
      root,
      scripted(response(200, [Buffer.from("partial")], {}, false)),
    ).instance;
    expect(await incomplete.fetchJson(GITHUB_RELEASES_API, 100)).toMatchObject({
      ok: false,
      kind: "interrupted",
      certainty: "known",
    });
    const openHttps = vi.fn(async () => {
      throw new Error("offline");
    });
    const failed = transport(root, openHttps).instance;
    expect(await failed.fetchJson(GITHUB_RELEASES_API, 100)).toMatchObject({
      ok: false,
      kind: "network_failure",
      certainty: "known",
    });
    expect(openHttps).toHaveBeenCalledTimes(1);
    const rateLimited = transport(root, scripted(response(429))).instance;
    expect(await rateLimited.fetchJson(GITHUB_RELEASES_API, 100)).toMatchObject(
      { ok: false, reason: "http_status" },
    );
  });

  it("rejects a completed response whose declared length differs from measured bytes", async () => {
    const root = await privateRoot();
    const json = transport(
      root,
      scripted(response(200, [Buffer.from("{}")], { "content-length": "3" })),
    ).instance;
    expect(await json.fetchJson(GITHUB_RELEASES_API, 100)).toMatchObject({
      ok: false,
      kind: "interrupted",
      reason: "content_length",
    });
  });

  it("rejects symlink state and forged or symlink staged handles", async () => {
    const root = await privateRoot();
    const link = path.join(root, "linked-state");
    await symlink(root, link);
    const blocked = transport(link).instance;
    expect(await importing(blocked, root, Buffer.from("abc"))).toMatchObject({
      ok: false,
      reason: "private_state",
    });
    const { instance, verifyPackage } = transport(root);
    expect(
      await instance.verifyPackage(path.join(root, "outside.zip"), manifest),
    ).toMatchObject({ ok: false, reason: "invalid_handle" });
    const stage = path.join(root, "github-updates");
    const fake = path.join(stage, "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa.zip");
    await writeFile(path.join(root, "outside.zip"), "other", { mode: 0o600 });
    await symlink(path.join(root, "outside.zip"), fake);
    expect(await instance.verifyPackage(fake, manifest)).toMatchObject({
      ok: false,
      reason: "invalid_handle",
    });
    expect(verifyPackage).not.toHaveBeenCalled();
  });
});

// Each of these has one cause and one thing to do; "check your connection" is
// neither for any of them.
describe("why a request or an import stopped", () => {
  afterEach(() => vi.restoreAllMocks());
  const now = Date.UTC(2026, 11, 24, 12);
  const hour = 60 * 60_000;
  const limited = (status: number, headers: Record<string, string> = {}) =>
    scripted(response(status, [], headers));

  it.each([
    [429, { "retry-after": "90" }, now + 90_000],
    [
      403,
      {
        "x-ratelimit-remaining": "0",
        "x-ratelimit-reset": String(now / 1000 + 600),
      },
      now + 600_000,
    ],
    // No time given: GitHub asks for at least a minute.
    [403, {}, now + 60_000],
    // A time farther than an hour is not waited for.
    [429, { "retry-after": "86400" }, now + hour],
    [
      403,
      { "x-ratelimit-remaining": "0", "x-ratelimit-reset": "1" },
      now + 60_000,
    ],
  ])("is GitHub's limit for %d %o", async (status, headers, retryAt) => {
    vi.spyOn(Date, "now").mockReturnValue(now);
    const json = transport(await privateRoot(), limited(status, headers));
    expect(
      await json.instance.fetchJson(GITHUB_RELEASES_API, 100),
    ).toMatchObject({ ok: false, kind: "rate_limited", retryAt });
  });

  it("is a withdrawn release for a file GitHub no longer has", async () => {
    const root = await privateRoot();
    for (const replies of [
      [response(404)],
      [response(302, [], { location: cdn }), response(404)],
    ]) {
      const instance = transport(root, scripted(...replies)).instance;
      expect(await instance.fetchJson(manifestAsset, 100)).toMatchObject({
        ok: false,
        kind: "release_withdrawn",
      });
    }
    // A missing catalogue is no withdrawn release.
    const catalogue = transport(root, limited(404)).instance;
    expect(await catalogue.fetchJson(GITHUB_RELEASES_API, 100)).toMatchObject({
      ok: false,
      kind: "network_failure",
    });
    // The file host answers 403 for an expired address, not for a limit.
    const expired = transport(
      root,
      scripted(response(302, [], { location: cdn }), response(403)),
    ).instance;
    expect(await expired.fetchJson(manifestAsset, 100)).toMatchObject({
      ok: false,
      kind: "network_failure",
    });
  });

  it.each(["onWrite", "onSync"] as const)(
    "is the disk when %s finds it full",
    async (step) => {
      const root = await privateRoot();
      // Once: emptying the file afterwards needs no room.
      let full = true;
      race[step] = async (file) => {
        if (!full || !String(file).endsWith(".zip")) return;
        full = false;
        throw Object.assign(new Error("ENOSPC"), { code: "ENOSPC" });
      };
      const { instance } = transport(root);
      expect(
        await importing(instance, root, Buffer.from("archive")),
      ).toMatchObject({
        ok: false,
        kind: "disk_full",
        certainty: "known",
      });
      await expectEmptySlot(path.join(root, "github-updates"));
    },
  );

  it("is the disk when the package check finds it full", async () => {
    const root = await privateRoot();
    for (const error of [
      new PackageVerificationError("disk_full"),
      Object.assign(new Error("ENOSPC"), { code: "ENOSPC" }),
    ]) {
      const { instance, verifyPackage } = transport(root);
      const handle = await staged(instance, root, Buffer.from("archive"));
      verifyPackage.mockRejectedValueOnce(error);
      expect(await instance.verifyPackage(handle, manifest)).toMatchObject({
        ok: false,
        kind: "disk_full",
        reason: "disk_full",
      });
    }
  });
});

// A fault of this Mac's update folder says nothing about the connection.
describe("a fault in the update folder", () => {
  it.each([
    ["the folder cannot be made", "EACCES", "stage_unavailable"],
    ["there is no room for the folder", "ENOSPC", "disk_full"],
  ] as const)("is its own cause when %s", async (_name, code, kind) => {
    const root = await privateRoot();
    race.onMkdir = async (name) => {
      if (String(name).endsWith("github-updates"))
        throw Object.assign(new Error(code), { code });
    };
    expect(
      await importing(transport(root).instance, root, Buffer.from("archive")),
    ).toMatchObject({
      ok: false,
      kind,
      certainty: "known",
    });
  });
});
