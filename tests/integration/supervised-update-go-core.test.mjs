import { PassThrough } from "node:stream";
import { describe, expect, it } from "vitest";
import { createBuildIdentity } from "../../tooling/build-identity-contract.mjs";
import {
  readClosedUpdateResult,
  selectSupervisedGoCore,
} from "../../tooling/supervised-update-go-core.mjs";

// Pure values only. The resource observation captures the declaration from the
// verified package (see supervised-update-resources.test.mjs); this selector
// only checks it against the owner's selected build.
const identity = createBuildIdentity({
  version: "0.3.0-owner.beta.1",
  updateChannel: "github-owner-beta",
  buildVersion: "18",
  builtAt: "2026-10-20T00:00:00.000Z",
  sourceCommit: "a".repeat(40),
  sourceTreeDigest: "b".repeat(64),
  sourceDirty: false,
});
const expected = {
  version: identity.version,
  buildVersion: identity.buildVersion,
  buildId: identity.buildId,
  sourceCommit: identity.sourceCommit,
  sourceTreeDigest: identity.sourceTreeDigest,
  artifactSha256: "c".repeat(64),
};
const declaration = (changes = {}) => ({
  schema: "farol-core-artifact/1",
  build: {
    buildId: identity.buildId,
    sourceSHA: identity.sourceCommit,
    sourceTreeDigest: identity.sourceTreeDigest,
    platform: { goos: "darwin", goarch: "arm64" },
  },
  binary: { path: "farol-backend", size: 4096, sha256: "d".repeat(64) },
  ...changes,
});
const captured = (changes = {}) => ({
  core: declaration(),
  identity,
  ...changes,
});

// Synthetic stdout and close events only. No process or installation is started.
describe("closed Go update terminal result", () => {
  const recoveryId = "f".repeat(32);
  const record = {
    artifactSha256: expected.artifactSha256,
    buildId: expected.buildId,
    operationId: "0123456789abcdef".repeat(2),
    profileDigest: "d".repeat(64),
    recoveryId,
    schema: "farol.closed-update-result/1",
    status: "verified_closed",
  };
  const line = (changes = {}) =>
    JSON.stringify({ ...record, ...changes }) + "\n";
  const bytes = Buffer.from(line());
  const unknown = /^UPDATE_CLOSED_RESULT_UNKNOWN$/u;
  const ended = { readableEnded: true, errored: null };

  it("requires stdout EOF even after complete bytes and a clean process exit", () => {
    const stdout = new PassThrough();
    stdout.write(bytes);
    const received = stdout.read();
    expect(received).toEqual(bytes);
    stdout.destroy();
    expect(stdout.readableEnded).toBe(false);
    for (const stream of [
      stdout,
      null,
      { ...ended, errored: new Error("lost") },
    ]) {
      expect(() =>
        readClosedUpdateResult(stream, received, 0, null, expected, recoveryId),
      ).toThrow(unknown);
    }
  });

  it("accepts exactly the selected build and artifact after a clean exit", () => {
    const result = readClosedUpdateResult(
      ended,
      bytes,
      0,
      null,
      expected,
      recoveryId,
    );
    expect(result).toStrictEqual(record);
    expect(Object.isFrozen(result)).toBe(true);
  });

  it("requires the original recovery ID even for a canonical reply", () => {
    expect(() =>
      readClosedUpdateResult(ended, bytes, 0, null, expected),
    ).toThrow(unknown);
  });

  it.each([
    { invalid: "a".repeat(31) },
    { invalid: "a".repeat(33) },
    { invalid: "F".repeat(32) },
    { invalid: "g".repeat(32) },
    { invalid: ["a".repeat(32)] },
  ])("rejects a matching but invalid recovery ID $invalid", ({ invalid }) => {
    const reply = Buffer.from(line({ recoveryId: invalid }));
    expect(() =>
      readClosedUpdateResult(ended, reply, 0, null, expected, invalid),
    ).toThrow(unknown);
  });

  it.each([
    ["empty", ""],
    ["malformed", "{private-output\n"],
    ["null", "null\n"],
    ["missing LF", line().trimEnd()],
    ["truncated", line().slice(0, -2)],
    ["extra line", line() + line()],
    ["CRLF", line().replace("\n", "\r\n")],
    ["duplicate field", '{"status":"unknown",' + line().slice(1)],
    [
      "duplicate recovery ID",
      '{"recoveryId":"' + recoveryId + '",' + line().slice(1),
    ],
    [
      "duplicate profile digest",
      '{"profileDigest":"' + record.profileDigest + '",' + line().slice(1),
    ],
    ["extra field", line({ extra: true })],
    ["prior shape", line({ profileDigest: undefined, recoveryId: undefined })],
    ["missing profile digest", line({ profileDigest: undefined })],
    ["missing recovery ID", line({ recoveryId: undefined })],
    ["another recovery ID", line({ recoveryId: "e".repeat(32) })],
    ["short profile digest", line({ profileDigest: "f".repeat(63) })],
    ["long profile digest", line({ profileDigest: "f".repeat(65) })],
    ["uppercase profile digest", line({ profileDigest: "A".repeat(64) })],
    ["non-hex profile digest", line({ profileDigest: "g".repeat(64) })],
    [
      "non-string profile digest",
      line({ profileDigest: [record.profileDigest] }),
    ],
    ["wrong schema", line({ schema: "farol.closed-update-result/2" })],
    ["wrong status", line({ status: "unknown" })],
    ["wrong build", line({ buildId: "e".repeat(64) })],
    ["wrong artifact", line({ artifactSha256: "a".repeat(64) })],
    ["short ID", line({ operationId: "a".repeat(31) })],
    ["long ID", line({ operationId: "a".repeat(33) })],
    ["uppercase ID", line({ operationId: "A".repeat(32) })],
    ["non-string ID", line({ operationId: [record.operationId] })],
  ])("returns an opaque unknown for %s", (_name, text) => {
    expect(() =>
      readClosedUpdateResult(
        ended,
        Buffer.from(text),
        0,
        null,
        expected,
        recoveryId,
      ),
    ).toThrow(unknown);
  });

  it("requires bounded bytes and rejects invalid UTF-8", () => {
    for (const data of [
      line(),
      Buffer.alloc(513),
      Buffer.concat([bytes, Buffer.of(0xff)]),
    ]) {
      expect(() =>
        readClosedUpdateResult(ended, data, 0, null, expected, recoveryId),
      ).toThrow(unknown);
    }
  });

  it.each([
    ["buildId", "a".repeat(63)],
    ["artifactSha256", "F".repeat(64)],
  ])("rejects a matching but invalid %s", (key, value) => {
    const claim = { [key]: value };
    expect(() =>
      readClosedUpdateResult(
        ended,
        Buffer.from(line(claim)),
        0,
        null,
        {
          ...expected,
          ...claim,
        },
        recoveryId,
      ),
    ).toThrow(unknown);
  });

  it.each([
    [null, null],
    [undefined, null],
    [1, null],
    [0, "SIGTERM"],
    [null, "SIGKILL"],
    [0, undefined],
  ])(
    "requires a confirmed successful close for code %s and signal %s",
    (code, signal) => {
      expect(() =>
        readClosedUpdateResult(
          ended,
          bytes,
          code,
          signal,
          expected,
          recoveryId,
        ),
      ).toThrow(unknown);
    },
  );
});

describe("supervised target Go declaration", () => {
  it("returns the verified package's own declaration and canonical build", () => {
    const result = selectSupervisedGoCore({ goCore: captured(), expected });
    expect(result.goCoreArtifact).toEqual(declaration());
    expect(result.goCoreBuild).toEqual(identity);
    expect(Object.isFrozen(result)).toBe(true);
  });

  it.each([
    ["a package with no compiled core", null],
    ["a null core", captured({ core: null })],
    ["an array core", captured({ core: [] })],
    ["a non-object capture", "core"],
  ])("requires a compiled core: %s", (_name, goCore) => {
    expect(() => selectSupervisedGoCore({ goCore, expected })).toThrow(
      "UPDATE_HELPER_GO_CORE_REQUIRED",
    );
  });

  it.each([
    ["version", { version: "0.3.0-owner.beta.2" }],
    ["build version", { buildVersion: "19" }],
    ["build id", { buildId: "e".repeat(64) }],
    ["source commit", { sourceCommit: "f".repeat(40) }],
    ["source tree", { sourceTreeDigest: "e".repeat(64) }],
  ])("refuses a build that is not the selected %s", (_name, claim) => {
    expect(() =>
      selectSupervisedGoCore({
        goCore: captured(),
        expected: { ...expected, ...claim },
      }),
    ).toThrow("UPDATE_HELPER_GO_CORE_REQUIRED");
  });

  it("refuses a dirty build identity", () => {
    const dirty = createBuildIdentity({ ...identity, sourceDirty: true });
    expect(() =>
      selectSupervisedGoCore({
        goCore: captured({ identity: dirty }),
        expected: { ...expected, buildId: dirty.buildId },
      }),
    ).toThrow("UPDATE_HELPER_GO_CORE_REQUIRED");
  });

  it("refuses a non-canonical build identity and a declaration for another build", () => {
    expect(() =>
      selectSupervisedGoCore({
        goCore: captured({ identity: { ...identity, builtAt: "yesterday" } }),
        expected,
      }),
    ).toThrow("BUILD_IDENTITY_INVALID");
    expect(() =>
      selectSupervisedGoCore({
        goCore: captured({
          core: declaration({
            build: { ...declaration().build, sourceSHA: "9".repeat(40) },
          }),
        }),
        expected,
      }),
    ).toThrow("GO_CORE_ARTIFACT_INVALID");
  });
});
