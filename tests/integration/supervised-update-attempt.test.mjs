import { createHash } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  holdClosedAttempt,
  readClosedAttempt,
} from "../../tooling/supervised-update-attempt.mjs";

// Disposable attempt metadata only. Pair contents are synthetic and never
// establish a completed backup, an installed version or permission to restore.
const recoveryId = "ab".repeat(16);
const invalid = /^UPDATE_CLOSED_ATTEMPT_INVALID$/;
let root;
let parent;
let evidence;
let record;
let pair;

function write(bytes) {
  fs.writeFileSync(evidence.file, bytes, { mode: 0o600 });
  evidence.sha256 = createHash("sha256").update(bytes).digest("hex");
}

function expectUnconfirmed() {
  const result = readClosedAttempt(evidence);
  expect(result).toStrictEqual({ status: "unconfirmed", root: pair });
  expect(Object.isFrozen(result)).toBe(true);
}

beforeEach(() => {
  root = fs.mkdtempSync(
    path.join(fs.realpathSync(os.tmpdir()), "farol-attempt-"),
  );
  parent = path.join(root, "recovery");
  fs.mkdirSync(parent, { mode: 0o700 });
  const { dev, ino } = fs.statSync(parent, { bigint: true });
  record = {
    schema: "farol.closed-update-attempt/1",
    recoveryId,
    parentDevice: String(dev),
    parentInode: String(ino),
    profileMarkerSha256: "1".repeat(64),
    sourceBuildId: "2".repeat(64),
    sourceDigest: "3".repeat(64),
    targetBuildId: "4".repeat(64),
    targetDigest: "5".repeat(64),
    archiveSha256: "6".repeat(64),
  };
  evidence = {
    file: path.join(parent, "farol-closed-attempt-" + recoveryId),
    sha256: "",
  };
  pair = path.join(parent, "farol-closed-pair-" + recoveryId);
  write(JSON.stringify(record) + "\n");
});

afterEach(() => {
  if (root) fs.rmSync(root, { recursive: true, force: true });
  root = undefined;
});

describe("readClosedAttempt", () => {
  it("locates only the named attempt and never certifies missing, partial or apparently complete evidence", () => {
    const previous = path.join(parent, "farol-closed-pair-" + "c".repeat(32));
    fs.mkdirSync(previous);
    fs.writeFileSync(path.join(previous, "preservation.json"), "{}\n");
    expectUnconfirmed();
    fs.mkdirSync(pair);
    fs.mkdirSync(path.join(pair, "profile"));
    expectUnconfirmed();
    fs.mkdirSync(path.join(pair, "Farol.app"));
    fs.writeFileSync(
      path.join(pair, "preservation.json"),
      JSON.stringify({ recoveryId }) + "\n",
    );
    expectUnconfirmed();
  });

  it("checks the exact bytes against the caller's digest", () => {
    expect(() =>
      readClosedAttempt({ ...evidence, sha256: "f".repeat(64) }),
    ).toThrow(invalid);
    expect(() =>
      readClosedAttempt({ ...evidence, sha256: evidence.sha256.toUpperCase() }),
    ).toThrow(invalid);
    fs.writeFileSync(
      evidence.file,
      JSON.stringify({ ...record, sourceDigest: "a".repeat(64) }) + "\n",
    );
    expect(() => readClosedAttempt(evidence)).toThrow(invalid);
  });

  it("rejects a replaced parent even with the original file and digest", () => {
    const moved = path.join(root, "prior");
    fs.renameSync(parent, moved);
    fs.mkdirSync(parent, { mode: 0o700 });
    fs.renameSync(
      path.join(moved, path.basename(evidence.file)),
      evidence.file,
    );
    expect(() => readClosedAttempt(evidence)).toThrow(invalid);
  });

  it.each([
    [
      "invalid UTF-8",
      (json) => Buffer.concat([Buffer.from(json), Buffer.from([0xff, 10])]),
    ],
    ["oversized input", (json) => json + " ".repeat(128 * 1024) + "\n"],
    ["missing newline", (json) => json],
    [
      "duplicate field",
      (json) => json.replace("{", '{"schema":"farol.closed-update-attempt/1",'),
    ],
    [
      "reordered fields",
      () =>
        JSON.stringify(Object.fromEntries(Object.entries(record).reverse())) +
        "\n",
    ],
    [
      "unknown field",
      () => JSON.stringify({ ...record, status: "verified" }) + "\n",
    ],
    [
      "missing field",
      () => JSON.stringify({ ...record, sourceBuildId: undefined }) + "\n",
    ],
    [
      "unknown schema",
      () =>
        JSON.stringify({ ...record, schema: "farol.closed-update-attempt/2" }) +
        "\n",
    ],
    [
      "wrong parent device",
      () =>
        JSON.stringify({
          ...record,
          parentDevice: String(BigInt(record.parentDevice) + 1n),
        }) + "\n",
    ],
  ])("rejects %s even with a matching digest", (_, encode) => {
    write(encode(JSON.stringify(record)));
    expect(() => readClosedAttempt(evidence)).toThrow(invalid);
  });

  it.each([
    "profileMarkerSha256",
    "sourceBuildId",
    "sourceDigest",
    "targetBuildId",
    "targetDigest",
    "archiveSha256",
  ])("checks the format of %s", (key) => {
    write(JSON.stringify({ ...record, [key]: "A".repeat(64) }) + "\n");
    expect(() => readClosedAttempt(evidence)).toThrow(invalid);
  });

  it("rejects a symlink to the original file", () => {
    const original = path.join(parent, "original");
    fs.renameSync(evidence.file, original);
    fs.symlinkSync(original, evidence.file);
    expect(() => readClosedAttempt(evidence)).toThrow(invalid);
  });

  it("rejects another link to the same file", () => {
    fs.linkSync(evidence.file, path.join(parent, "another"));
    expect(() => readClosedAttempt(evidence)).toThrow(invalid);
  });

  it("rejects a symlinked recovery parent", () => {
    const alias = path.join(root, "alias");
    fs.symlinkSync(parent, alias);
    expect(() =>
      readClosedAttempt({
        ...evidence,
        file: path.join(alias, path.basename(evidence.file)),
      }),
    ).toThrow(invalid);
  });

  it("requires private permissions on both file and parent", () => {
    fs.chmodSync(evidence.file, 0o640);
    expect(() => readClosedAttempt(evidence)).toThrow(invalid);
    fs.chmodSync(evidence.file, 0o600);
    fs.chmodSync(parent, 0o750);
    expect(() => readClosedAttempt(evidence)).toThrow(invalid);
  });

  it("rejects a noncanonical path and mismatched filename", () => {
    expect(() =>
      readClosedAttempt({
        ...evidence,
        file: parent + "/./" + path.basename(evidence.file),
      }),
    ).toThrow(invalid);
    const other = path.join(parent, "farol-closed-attempt-" + "d".repeat(32));
    fs.renameSync(evidence.file, other);
    expect(() => readClosedAttempt({ ...evidence, file: other })).toThrow(
      invalid,
    );
  });

  it.each(["file", "sha256"])(
    "rejects an accessor for %s without invoking it",
    (key) => {
      const get = vi.fn(() => evidence[key]);
      const input = Object.defineProperty({ ...evidence }, key, { get });
      expect(() => readClosedAttempt(input)).toThrow(invalid);
      expect(get).not.toHaveBeenCalled();
    },
  );
});

it("binds the reserved ID and both builds to the original serialized request", () => {
  const held = holdClosedAttempt(evidence);
  const frame = {
    recoveryId,
    recoveryParent: parent,
    profileMarkerSha256: record.profileMarkerSha256,
    expectedSource: {
      buildId: record.sourceBuildId,
      digest: record.sourceDigest,
    },
    selection: {
      expected: {
        buildId: record.targetBuildId,
        artifactSha256: record.targetDigest,
      },
    },
    manifest: { archiveSha256: record.archiveSha256 },
  };
  try {
    expect(held.recoveryId).toBe(recoveryId);
    expect(held.root).toBe(pair);
    held.before(frame);
    for (const mutate of [
      (f) => {
        f.recoveryId = "c".repeat(32);
      },
      (f) => {
        f.recoveryParent = root;
      },
      (f) => {
        f.profileMarkerSha256 = "a".repeat(64);
      },
      (f) => {
        f.expectedSource.buildId = "a".repeat(64);
      },
      (f) => {
        f.expectedSource.digest = "a".repeat(64);
      },
      (f) => {
        f.selection.expected.buildId = "a".repeat(64);
      },
      (f) => {
        f.selection.expected.artifactSha256 = "a".repeat(64);
      },
      (f) => {
        f.manifest.archiveSha256 = "a".repeat(64);
      },
    ]) {
      const changed = structuredClone(frame);
      mutate(changed);
      expect(() => held.before(changed)).toThrow(invalid);
    }
    fs.symlinkSync(path.join(root, "missing"), pair);
    expect(() => held.before(frame)).toThrow(invalid);
  } finally {
    held.close();
  }
});
