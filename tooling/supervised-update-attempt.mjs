import { createHash } from "node:crypto";
import {
  closeSync,
  constants,
  fstatSync,
  lstatSync,
  openSync,
  readSync,
} from "node:fs";
import path from "node:path";
import { types } from "node:util";
import { privateDirectoryIdentity } from "./supervised-update-directories.mjs";

const invalid = "UPDATE_CLOSED_ATTEMPT_INVALID";
const limit = 2048;
const digests = [
  "profileMarkerSha256",
  "sourceBuildId",
  "sourceDigest",
  "targetBuildId",
  "targetDigest",
  "archiveSha256",
];

function requireValue(ok) {
  if (!ok) throw new Error(invalid);
}

function digest(value) {
  return typeof value === "string" && /^[0-9a-f]{64}$/u.test(value);
}

function reference(input) {
  requireValue(
    input &&
      typeof input === "object" &&
      !types.isProxy(input) &&
      [Object.prototype, null].includes(Object.getPrototypeOf(input)) &&
      Reflect.ownKeys(input).length === 2,
  );
  const field = (name) => {
    const item = Object.getOwnPropertyDescriptor(input, name);
    requireValue(item?.enumerable && "value" in item);
    return item.value;
  };
  const file = field("file");
  const sha256 = field("sha256");
  requireValue(
    digest(sha256) &&
      typeof file === "string" &&
      Buffer.byteLength(file) <= 4096 &&
      path.resolve(file) === file &&
      /^farol-closed-attempt-[0-9a-f]{32}$/u.test(path.basename(file)),
  );
  return { file, sha256 };
}

function privateFile(info, original) {
  requireValue(
    info.isFile() &&
      info.nlink === 1n &&
      info.uid === BigInt(process.geteuid()) &&
      (info.mode & 0o7777n) === 0o600n &&
      info.size > 0n &&
      info.size <= BigInt(limit) &&
      info.dev === original.dev &&
      info.ino === original.ino &&
      info.ctimeNs === original.ctimeNs &&
      info.size === original.size,
  );
}

function observe(fd, file, sha256, original) {
  const parent = privateDirectoryIdentity(path.dirname(file));
  privateFile(lstatSync(file, { bigint: true }), original);
  privateFile(fstatSync(fd, { bigint: true }), original);
  const buffer = Buffer.alloc(limit + 1);
  const length = readSync(fd, buffer, 0, buffer.length, 0);
  requireValue(BigInt(length) === original.size);
  const bytes = buffer.subarray(0, length);
  requireValue(createHash("sha256").update(bytes).digest("hex") === sha256);
  const value = JSON.parse(bytes.toString("utf8"));
  const recoveryId = value.recoveryId;
  requireValue(
    typeof recoveryId === "string" &&
      /^[0-9a-f]{32}$/u.test(recoveryId) &&
      path.basename(file) === "farol-closed-attempt-" + recoveryId &&
      digests.every((key) => digest(value[key])),
  );
  const record = {
    schema: "farol.closed-update-attempt/1",
    recoveryId,
    parentDevice: String(parent.dev),
    parentInode: String(parent.ino),
    ...Object.fromEntries(digests.map((key) => [key, value[key]])),
  };
  // Re-encoding also rejects duplicate names, unknown fields and lossy UTF-8.
  requireValue(bytes.equals(Buffer.from(JSON.stringify(record) + "\n")));
  privateFile(fstatSync(fd, { bigint: true }), original);
  privateFile(lstatSync(file, { bigint: true }), original);
  return record;
}

// The trusted caller already retained the exact file and digest outside the
// launcher. Neither the target nor a directory listing selects an attempt.
export function holdClosedAttempt(input) {
  let fd;
  try {
    const { file, sha256 } = reference(input);
    const parent = path.dirname(file);
    privateDirectoryIdentity(parent);
    const original = lstatSync(file, { bigint: true });
    privateFile(original, original);
    fd = openSync(
      file,
      constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK,
    );
    const check = () => observe(fd, file, sha256, original);
    const record = check();
    const recoveryId = record.recoveryId;
    const root = path.join(parent, "farol-closed-pair-" + recoveryId);
    return Object.freeze({
      recoveryId,
      root,
      before(frame) {
        check();
        requireValue(
          frame.recoveryId === recoveryId &&
            frame.recoveryParent === parent &&
            frame.profileMarkerSha256 === record.profileMarkerSha256 &&
            frame.expectedSource.buildId === record.sourceBuildId &&
            frame.expectedSource.digest === record.sourceDigest &&
            frame.selection.expected.buildId === record.targetBuildId &&
            frame.selection.expected.artifactSha256 === record.targetDigest &&
            frame.manifest.archiveSha256 === record.archiveSha256,
        );
        // Go still creates the pair exclusively under the held parent.
        requireValue(lstatSync(root, { throwIfNoEntry: false }) === undefined);
      },
      check,
      close() {
        const held = fd;
        fd = undefined;
        closeSync(held);
      },
    });
  } catch {
    try {
      if (fd !== undefined) closeSync(fd);
    } catch {
      // No observation may escape a failed open or teardown.
    }
    throw new Error(invalid);
  }
}

// Safe to reopen after process loss. A locator says nothing about whether
// capture, installation or verification completed and cannot authorize retry.
export function readClosedAttempt(input) {
  const held = holdClosedAttempt(input);
  try {
    return Object.freeze({ status: "unconfirmed", root: held.root });
  } finally {
    held.close();
  }
}
