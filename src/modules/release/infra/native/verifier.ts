import { createHash } from "node:crypto";
import { execFile, type PromiseWithChild } from "node:child_process";
import { constants, type BigIntStats } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import { promisify } from "node:util";
import { diskFull } from "./failure";
import { captureInstalledProcessStart } from "./helper";
import {
  createLeaseWriter,
  EXTRACTION_PREFIX,
  readProcessIdentity,
  type ProcessRead,
} from "./lease";
import type {
  PackageIdentity,
  RetainedReleaseManifest,
} from "../../domain/github";

const execFileAsync = promisify(execFile);
// Reviewed Go extractor; the legacy filename is a schema-6 transport boundary.
export const UPDATE_ARCHIVE_HELPER_SHA256 =
  "1e8dcf65b154252491c2329e4bf293a562426ffbc25ecee97b2c0f6444eb1beb";
const UPDATE_ARCHIVE_MAX_BYTES = 8 * 1024 * 1024;
type MeasuredIdentity = PackageIdentity & Readonly<{ buildVersion: string }>;
export type VerifiedStagedPackage = Readonly<{
  identity: MeasuredIdentity;
  stagedAppPath: string;
  stagingRoot: string;
}>;
export class PackageVerificationError extends Error {
  override readonly name = "PackageVerificationError";
  constructor(
    readonly code:
      | "invalid_handle"
      | "invalid_stage"
      | "stage_capacity"
      | "archive_refused"
      | "disk_full"
      | "cleanup_unknown"
      | "package_mismatch",
    cause?: unknown,
  ) {
    super(code, { cause });
  }
}

// The extractor says only that it could not read or write, and it removes what
// it had written. With less room left than the package takes unpacked, that
// was the disk: a Farol archive unpacks to less than four times its size.
async function ranOutOfRoom(
  cause: unknown,
  directory: string,
  archiveSize: number,
): Promise<boolean> {
  if (diskFull(cause)) return true;
  const stderr = String((cause as { stderr?: unknown } | null)?.stderr ?? "");
  if (/^ARCHIVE_REFUSED:\[Errno (28|69)\]/mu.test(stderr)) return true;
  if (!stderr.includes("ARCHIVE_REFUSED:ARCHIVE_IO_FAILED")) return false;
  try {
    const { bsize, bavail } = await fs.statfs(directory);
    return bsize * bavail < 4 * archiveSize;
  } catch {
    return false;
  }
}

function sameRegularFile(before: BigIntStats, after: BigIntStats): boolean {
  return (
    after.isFile() &&
    before.dev === after.dev &&
    before.ino === after.ino &&
    before.mode === after.mode &&
    before.nlink === after.nlink &&
    before.uid === after.uid &&
    before.gid === after.gid &&
    before.size === after.size &&
    before.mtimeNs === after.mtimeNs &&
    before.ctimeNs === after.ctimeNs
  );
}

async function pinnedHelper(file: string): Promise<Buffer> {
  try {
    const before = await fs.lstat(file, { bigint: true });
    if (
      !before.isFile() ||
      before.nlink !== 1n ||
      before.size < 1n ||
      before.size > BigInt(UPDATE_ARCHIVE_MAX_BYTES) ||
      (before.mode & 0o022n) !== 0n
    )
      throw new PackageVerificationError("invalid_stage");
    const handle = await fs.open(
      file,
      constants.O_RDONLY | constants.O_NONBLOCK | constants.O_NOFOLLOW,
    );
    try {
      const opened = await handle.stat({ bigint: true });
      if (!sameRegularFile(before, opened))
        throw new PackageVerificationError("invalid_stage");
      // One sentinel byte detects growth without ever allocating or reading
      // beyond the checked helper size plus one.
      const buffer = Buffer.alloc(Number(opened.size) + 1);
      let total = 0;
      while (total < buffer.length) {
        const { bytesRead } = await handle.read(
          buffer,
          total,
          buffer.length - total,
          total,
        );
        if (bytesRead === 0) break;
        total += bytesRead;
      }
      if (
        total !== Number(opened.size) ||
        !sameRegularFile(opened, await handle.stat({ bigint: true })) ||
        !sameRegularFile(opened, await fs.lstat(file, { bigint: true }))
      )
        throw new PackageVerificationError("invalid_stage");
      const bytes = buffer.subarray(0, total);
      if (
        createHash("sha256").update(bytes).digest("hex") !==
        UPDATE_ARCHIVE_HELPER_SHA256
      )
        throw new PackageVerificationError("invalid_stage");
      return bytes;
    } finally {
      await handle.close();
    }
  } catch (cause) {
    if (cause instanceof PackageVerificationError) throw cause;
    throw new PackageVerificationError("invalid_stage", cause);
  }
}
async function privateParent(directory: string): Promise<void> {
  const stat = await fs.lstat(directory);
  if (
    !stat.isDirectory() ||
    stat.isSymbolicLink() ||
    stat.uid !== process.getuid?.() ||
    (stat.mode & 0o077) !== 0
  )
    throw new PackageVerificationError("invalid_stage");
}
async function readArtifact(
  file: string,
  maxBytes = 65536,
  expectedSha256?: string,
): Promise<unknown> {
  try {
    const before = await fs.lstat(file, { bigint: true });
    if (!before.isFile() || before.size < 2n || before.size > BigInt(maxBytes))
      throw new PackageVerificationError("package_mismatch");
    const handle = await fs.open(
      file,
      constants.O_RDONLY | constants.O_NONBLOCK | constants.O_NOFOLLOW,
    );
    try {
      const opened = await handle.stat({ bigint: true });
      if (!sameRegularFile(before, opened))
        throw new PackageVerificationError("package_mismatch");
      // The checked size plus one sentinel bounds allocation and detects growth.
      const buffer = Buffer.alloc(Number(opened.size) + 1);
      let total = 0;
      while (total < buffer.length) {
        const { bytesRead } = await handle.read(
          buffer,
          total,
          buffer.length - total,
          total,
        );
        if (bytesRead === 0) break;
        total += bytesRead;
      }
      if (
        total !== Number(opened.size) ||
        !sameRegularFile(opened, await handle.stat({ bigint: true })) ||
        !sameRegularFile(opened, await fs.lstat(file, { bigint: true }))
      )
        throw new PackageVerificationError("package_mismatch");
      const bytes = buffer.subarray(0, total);
      if (
        expectedSha256 !== undefined &&
        createHash("sha256").update(bytes).digest("hex") !== expectedSha256
      )
        throw new PackageVerificationError("package_mismatch");
      return JSON.parse(bytes.toString("utf8")) as unknown;
    } finally {
      await handle.close();
    }
  } catch (cause) {
    if (cause instanceof PackageVerificationError) throw cause;
    throw new PackageVerificationError("package_mismatch", cause);
  }
}
function claimsMatch(
  value: unknown,
  expected: RetainedReleaseManifest,
): boolean {
  if (value === null || typeof value !== "object" || Array.isArray(value))
    return false;
  const a = value as Record<string, unknown>;
  return (
    a.product === expected.product &&
    a.bundleId === expected.bundleId &&
    a.version === expected.version &&
    a.buildVersion === expected.buildVersion &&
    a.sourceCommit === expected.sourceCommit &&
    a.sourceTreeDigest === expected.sourceTreeDigest &&
    a.buildId === expected.buildId &&
    a.artifactSha256 === expected.artifactSha256 &&
    a.sourceDirty === false &&
    a.notarized === expected.notarized &&
    a.updateChannel ===
      (expected.channel === "owner-beta"
        ? "github-owner-beta"
        : "github-stable") &&
    (a.signing as Record<string, unknown> | null)?.kind === expected.signing
  );
}
function record(value: unknown): Record<string, unknown> | null {
  return value !== null && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}
function exactKeys(
  value: Record<string, unknown>,
  keys: readonly string[],
): boolean {
  return (
    Object.keys(value).length === keys.length &&
    keys.every((key) => Object.hasOwn(value, key))
  );
}
// This consumer projection binds schema 7 to the expected release before the
// trusted content verifier measures its files, Mach-O header and complete tree.
// It does not promote the core declaration's own hash to trusted provenance.
function goClaimsMatch(
  embedded: unknown,
  core: unknown,
  expected: RetainedReleaseManifest,
): boolean {
  const manifest = record(embedded);
  const declaration = record(core);
  const build = record(declaration?.build);
  const platform = record(build?.platform);
  const binary = record(declaration?.binary);
  const hashes = record(manifest?.entrySha256);
  return (
    manifest !== null &&
    declaration !== null &&
    build !== null &&
    platform !== null &&
    binary !== null &&
    hashes !== null &&
    manifest.schema === 4 &&
    manifest.sourceMode === "head-exact" &&
    manifest.inputExact === true &&
    manifest.dirty === false &&
    typeof manifest.inputLedgerSha256 === "string" &&
    /^[a-f0-9]{64}$/u.test(manifest.inputLedgerSha256) &&
    manifest.product === expected.product &&
    manifest.bundleId === expected.bundleId &&
    manifest.version === expected.version &&
    manifest.buildId === expected.buildId &&
    manifest.sourceCommit === expected.sourceCommit &&
    manifest.sourceTreeDigest === expected.sourceTreeDigest &&
    Array.isArray(manifest.entries) &&
    manifest.entries.filter((entry) => entry === "core-artifact.json")
      .length === 1 &&
    manifest.entries.filter((entry) => entry === "farol-backend").length ===
      1 &&
    JSON.stringify(manifest.core) === JSON.stringify(core) &&
    exactKeys(declaration, ["schema", "build", "binary"]) &&
    declaration.schema === "farol-core-artifact/1" &&
    exactKeys(build, [
      "buildId",
      "sourceSHA",
      "sourceTreeDigest",
      "platform",
    ]) &&
    build.buildId === expected.buildId &&
    build.sourceSHA === expected.sourceCommit &&
    build.sourceTreeDigest === expected.sourceTreeDigest &&
    exactKeys(platform, ["goos", "goarch"]) &&
    platform.goos === expected.platform &&
    platform.goarch === expected.arch &&
    exactKeys(binary, ["path", "size", "sha256"]) &&
    binary.path === "farol-backend" &&
    typeof binary.size === "number" &&
    Number.isSafeInteger(binary.size) &&
    binary.size >= 64 &&
    binary.size <= 128 * 1024 * 1024 &&
    typeof binary.sha256 === "string" &&
    /^[a-f0-9]{64}$/u.test(binary.sha256) &&
    hashes["farol-backend"] === binary.sha256 &&
    typeof hashes["core-artifact.json"] === "string" &&
    /^[a-f0-9]{64}$/u.test(hashes["core-artifact.json"])
  );
}
function measuredMatches(
  a: MeasuredIdentity,
  e: RetainedReleaseManifest,
): boolean {
  return (
    a.product === e.product &&
    a.bundleId === e.bundleId &&
    a.version === e.version &&
    a.buildVersion === e.buildVersion &&
    a.buildId === e.buildId &&
    a.sourceCommit === e.sourceCommit &&
    a.sourceTreeDigest === e.sourceTreeDigest &&
    a.artifactSha256 === e.artifactSha256 &&
    a.signing === e.signing &&
    a.notarized === e.notarized
  );
}

/** The private download adapter resolves handles; a handle is never interpreted as a path. */
export function createUpdatePackageVerifier(
  options: Readonly<{
    archivePathForHandle(handle: string): Promise<string>;
    stagingParent: string;
    extractorPath: string;
    verifierPath: string;
    nodeExecutable?: string;
    // Composition may supply authenticated private executable resources.
    // This must settle before any package tool starts; a refusal has no fallback.
    executionResources?(): Promise<Readonly<{
      extractorPath: string;
      verifierPath: string;
      nodeExecutable: string;
      recheck(): Promise<void>;
    }> | null>;
    // Electron callers supply physical removal; ASAR files are not directories.
    removeDirectory?(directory: string, force: boolean): Promise<void>;
    discardHeld?(
      descriptor: Readonly<{ fd: number }>,
      directory: string,
      handle: string,
    ): Promise<void>;
    // One `ps` read. It identifies this process and its children in each
    // extraction's lease; the default is the updater's own start capture.
    processTable?: ProcessRead;
  }>,
) {
  const processTable: ProcessRead =
    options.processTable ??
    (async (pid) => ({
      stdout: await captureInstalledProcessStart(pid),
      stderr: "",
    }));
  const removeDirectory =
    options.removeDirectory ??
    ((directory: string, force: boolean) =>
      fs.rm(directory, { recursive: true, force }));
  const verified = new Map<
    string,
    {
      result: VerifiedStagedPackage | null;
      dispose: (remove: boolean) => Promise<void>;
    }
  >();
  return {
    async verifyPackage(
      handle: string,
      expected: RetainedReleaseManifest,
    ): Promise<VerifiedStagedPackage> {
      if (!handle || verified.has(handle))
        throw new PackageVerificationError("invalid_handle");
      const execution = await options.executionResources?.();
      await execution?.recheck();
      await privateParent(options.stagingParent);
      // Normal callers discard an extraction after use. A crash may leave its
      // owned directory behind; bound those obligations without deleting a
      // stage whose previous verification/cleanup outcome is not reconciled.
      let stages = 0;
      let entries = 0;
      for await (const entry of await fs.opendir(options.stagingParent)) {
        entries++;
        if (entry.name.startsWith(EXTRACTION_PREFIX)) stages++;
        if (stages >= 2 || entries > 1024)
          throw new PackageVerificationError("stage_capacity");
      }
      const extractorBytes = await pinnedHelper(
        execution?.extractorPath ?? options.extractorPath,
      );
      const archivePath = await options.archivePathForHandle(handle);
      if (!path.isAbsolute(archivePath))
        throw new PackageVerificationError("invalid_handle");
      // The lease names this process, so read its identity before a directory
      // exists: an unreadable identity then leaves nothing to clean up.
      let owner: Awaited<ReturnType<typeof readProcessIdentity>>;
      try {
        owner = await readProcessIdentity(process.pid, processTable);
      } catch (cause) {
        throw new PackageVerificationError("invalid_stage", cause);
      }
      if (owner === null) throw new PackageVerificationError("invalid_stage");
      const stagingRoot = await fs.mkdtemp(
        path.join(await fs.realpath(options.stagingParent), EXTRACTION_PREFIX),
      );
      const discardHeld = options.discardHeld;
      let pinned: Awaited<ReturnType<typeof fs.open>> | undefined;
      let consumed = false;
      const dispose = async (remove: boolean) => {
        if (consumed) throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
        consumed = true;
        if (!discardHeld) {
          if (remove) await removeDirectory(stagingRoot, true);
          return;
        }
        if (!pinned) throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
        try {
          if (remove) await discardHeld(pinned, stagingRoot, handle);
        } finally {
          await pinned.close();
        }
      };
      try {
        if (discardHeld) {
          pinned = await fs.open(
            stagingRoot,
            constants.O_DIRECTORY |
              constants.O_NOFOLLOW |
              constants.O_RDONLY |
              constants.O_NONBLOCK,
          );
          const held = await pinned.stat({ bigint: true });
          const named = await fs.lstat(stagingRoot, { bigint: true });
          if (
            !held.isDirectory() ||
            !named.isDirectory() ||
            held.dev !== named.dev ||
            held.ino !== named.ino ||
            (held.mode & 0o777n) !== 0o700n ||
            Number(held.uid) !== process.geteuid?.()
          )
            throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
        }
        const lease = createLeaseWriter({
          directory: stagingRoot,
          ownerPid: process.pid,
          owner,
          handle,
          zone: process.env["TZ"] ?? null,
        });
        await lease.create();
        // The lease is written before the first byte is extracted. Each child
        // is announced before it exists and identified right after.
        const runChild = async <T>(
          spawn: () => PromiseWithChild<T>,
        ): Promise<T> => {
          await lease.beginSpawn();
          const running = spawn();
          // A test double may not expose the child; the lease then lists none.
          const pid = running.child?.pid;
          // The pid is on the spawn handle already: list the child before
          // anything is awaited, then fill in its start. Both writes are
          // queued behind each other, so a failed start read costs only the
          // start, which leaves the child unknown while its pid runs.
          const identified = (async () => {
            if (pid === undefined) return;
            const listed = lease.childSpawned(pid);
            listed.catch(() => undefined);
            try {
              const identity = await readProcessIdentity(pid, processTable);
              await listed;
              if (identity !== null) await lease.childIdentified(pid, identity);
            } catch {
              await listed;
            }
          })();
          try {
            return await running;
          } finally {
            await identified.catch(() => undefined);
          }
        };
        const extractorCopy = path.join(stagingRoot, ".update_archive.py");
        await fs.writeFile(extractorCopy, extractorBytes, {
          flag: "wx",
          mode: 0o700,
        });
        const { stdout } = await runChild(() =>
          execFileAsync(
            extractorCopy,
            [
              archivePath,
              stagingRoot,
              String(expected.archiveSize),
              expected.archiveSha256,
            ],
            {
              encoding: "utf8",
              maxBuffer: 8192,
              timeout: 600_000,
              env: { PATH: "/usr/bin:/bin" },
            },
          ),
        );
        const extracted = JSON.parse(stdout) as {
          appPath?: unknown;
          artifactPath?: unknown;
        };
        const artifact = await readArtifact(
          path.join(stagingRoot, "artifact.json"),
        );
        const schema =
          artifact !== null &&
          typeof artifact === "object" &&
          !Array.isArray(artifact)
            ? (artifact as Record<string, unknown>)["schema"]
            : null;
        // Historical schema-5 packages remain available to the standalone
        // archive verifier. Installing one into Farol.app would strand its
        // embedded updater at the retired fixed slot, so this route admits
        // only the two explicit branded generations.
        if (schema !== 6 && schema !== 7)
          throw new PackageVerificationError("package_mismatch");
        const stagedAppPath = path.join(stagingRoot, "Farol.app");
        if (
          extracted.appPath !== stagedAppPath ||
          extracted.artifactPath !== path.join(stagingRoot, "artifact.json")
        )
          throw new PackageVerificationError("archive_refused");
        if (!claimsMatch(artifact, expected))
          throw new PackageVerificationError("package_mismatch");
        if (schema === 7) {
          const resources = path.join(stagedAppPath, "Contents/Resources/app");
          const embedded = await readArtifact(
            path.join(resources, "build-manifest.json"),
          );
          const coreHash = record(record(embedded)?.entrySha256)?.[
            "core-artifact.json"
          ];
          if (typeof coreHash !== "string" || !/^[a-f0-9]{64}$/u.test(coreHash))
            throw new PackageVerificationError("package_mismatch");
          const core = await readArtifact(
            path.join(resources, "core-artifact.json"),
            8192,
            coreHash,
          );
          if (!goClaimsMatch(embedded, core, expected))
            throw new PackageVerificationError("package_mismatch");
        }
        let identity: MeasuredIdentity;
        try {
          await execution?.recheck();
          const { stdout: verifiedJson } = await runChild(() =>
            execFileAsync(
              execution?.nodeExecutable ??
                options.nodeExecutable ??
                process.execPath,
              [
                execution?.verifierPath ?? options.verifierPath,
                path.join(stagingRoot, "artifact.json"),
                stagedAppPath,
                expected.version,
                expected.buildVersion,
                expected.channel === "owner-beta"
                  ? "github-owner-beta"
                  : "github-stable",
              ],
              {
                encoding: "utf8",
                maxBuffer: 8192,
                timeout: 600_000,
                env: {
                  PATH: "/usr/bin:/bin",
                  ELECTRON_RUN_AS_NODE: "1",
                  ELECTRON_NO_ASAR: "1",
                },
              },
            ),
          );
          identity = JSON.parse(verifiedJson) as MeasuredIdentity;
        } catch (cause) {
          throw new PackageVerificationError("package_mismatch", cause);
        }
        if (!measuredMatches(identity, expected))
          throw new PackageVerificationError("package_mismatch");
        const result = { identity, stagedAppPath, stagingRoot };
        verified.set(handle, { result, dispose });
        return result;
      } catch (cause) {
        try {
          await dispose(true);
        } catch (cleanupError) {
          throw new PackageVerificationError("cleanup_unknown", cleanupError);
        }
        if (cause instanceof PackageVerificationError) throw cause;
        throw new PackageVerificationError(
          (await ranOutOfRoom(
            cause,
            options.stagingParent,
            expected.archiveSize,
          ))
            ? "disk_full"
            : "archive_refused",
          cause,
        );
      }
    },
    /** In-memory binding only. After restart, reverify the opaque handle. */
    verifiedAppPath(handle: string): string | null {
      return verified.get(handle)?.result?.stagedAppPath ?? null;
    },
    async discard(handle: string): Promise<void> {
      const result = verified.get(handle);
      if (result) {
        result.result = null;
        await result.dispose(true);
      }
      verified.delete(handle);
    },
    // Losing the placement reply closes our descriptor without deleting evidence.
    async abandon(handle: string): Promise<void> {
      const result = verified.get(handle);
      if (result) {
        result.result = null;
        await result.dispose(false);
      }
      verified.delete(handle);
    },
  };
}
