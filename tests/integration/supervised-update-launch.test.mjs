// Host transport only. No real process, descriptors, bundle or profile are opened.
import { EventEmitter, once } from "node:events";
import { PassThrough, Writable } from "node:stream";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  spawn: vi.fn(),
  holdClosedAttempt: vi.fn(),
  capture: vi.fn(),
  compatibility: vi.fn(),
  qualify: vi.fn(),
  directories: vi.fn(),
  verifyExecutable: vi.fn(),
}));
vi.mock("node:child_process", () => ({ spawn: mocks.spawn }));
vi.mock("../../tooling/supervised-update-attempt.mjs", () => ({
  holdClosedAttempt: mocks.holdClosedAttempt,
}));
vi.mock("../../tooling/supervised-update-resources.mjs", () => ({
  captureClosedUpdateResources: mocks.capture,
}));
vi.mock("../../tooling/supervised-update-compatibility.mjs", () => ({
  requireClosedUpdateCompatibility: mocks.compatibility,
}));
vi.mock("../../tooling/supervised-update-profile.mjs", () => ({
  qualifyClosedProfile: mocks.qualify,
}));
vi.mock("../../tooling/supervised-update-directories.mjs", () => ({
  withClosedDirectories: mocks.directories,
}));
vi.mock("../../src/pkg/kernel/infra/artifact.ts", () => ({
  createCoreArtifactVerifier: () => ({
    verifyCoreExecutable: mocks.verifyExecutable,
  }),
}));
import { prepareClosedUpdate } from "../../tooling/supervised-update-launch.mjs";

const appPath = "/fixture/target/Farol.app";
const artifactFile = "/fixture/target/artifact.json";
const executable = appPath + "/Contents/Resources/app/farol-backend";
const expected = {
  buildId: "a".repeat(64),
  artifactSha256: "b".repeat(64),
};
const approved = Object.freeze({ ...expected, binarySha256: "c".repeat(64) });
const record = {
  artifactSha256: expected.artifactSha256,
  buildId: expected.buildId,
  operationId: "3".repeat(32),
  schema: "farol.closed-update-result/1",
  status: "verified_closed",
};
const recoveryId = "7".repeat(32);
const profileDigest = "d".repeat(64);
const reply =
  JSON.stringify({
    artifactSha256: record.artifactSha256,
    buildId: record.buildId,
    operationId: record.operationId,
    profileDigest,
    recoveryId,
    schema: record.schema,
    status: record.status,
  }) + "\n";
const request = {
  privateDirectory: "/fixture/private",
  recoveryParent: "/fixture/recovery",
};
const recoveryRoot =
  request.recoveryParent + "/farol-closed-pair-" + "7".repeat(32);
const profileMarkerSha256 = "7".repeat(64);
const frame = JSON.stringify({
  selection: { expected },
  ...request,
  recoveryId,
  profileMarkerSha256,
});
const binding = {
  profileId: "fixture",
  root: "/fixture/profile",
  device: "17",
  inode: "9007199254740993",
};
const unknown = "UPDATE_CLOSED_RESULT_UNKNOWN";

function loanFrame(refusal) {
  const loan = JSON.parse(frame);
  if (refusal === "marker") loan.profileMarkerSha256 = "1".repeat(64);
  if (refusal === "loan artifact")
    loan.selection.expected.artifactSha256 = "f".repeat(64);
  return JSON.stringify(loan);
}

beforeEach(() => {
  vi.resetAllMocks();
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "performance"] });
});
afterEach(() => {
  vi.useRealTimers();
});

async function fixture(refusal, noPipes = false, evidence) {
  const close = vi.fn(() => ({ state: "closed" }));
  const releaseDirectories = vi.fn();
  const releaseResources = vi.fn();
  const verify = vi.fn(async () => true);
  const remember = vi.fn(() => true);
  const beforeSpawn = vi.fn(() => ({ state: "qualified", binding }));
  const check = vi.fn();
  mocks.qualify.mockReturnValue({
    beforeSpawn,
    close,
    markerSha256: profileMarkerSha256,
  });
  const resources = {
    app: appPath,
    verify,
    async withClosedUpdate(input, marker, use) {
      expect(input).toStrictEqual(request);
      expect(marker).toBe(profileMarkerSha256);
      try {
        return await use({
          frame: loanFrame(refusal),
          applicationFD: 41,
          metadataFD: 42,
          recoveryRoot:
            refusal === "other root" ? recoveryRoot + "0" : recoveryRoot,
          goCoreBuild: { buildId: expected.buildId },
          goCoreArtifact: {
            build: { buildId: expected.buildId },
            binary: {
              path: "farol-backend",
              sha256:
                refusal === "loan binary"
                  ? "e".repeat(64)
                  : approved.binarySha256,
            },
          },
        });
      } finally {
        releaseResources();
      }
    },
  };
  mocks.capture.mockResolvedValue(resources);
  mocks.compatibility.mockReturnValue(approved);
  mocks.directories.mockImplementation(async (directory, recovery, use) => {
    expect([directory, recovery]).toEqual([
      request.privateDirectory,
      request.recoveryParent,
    ]);
    try {
      return await use({ privateFD: 43, recoveryFD: 44, check });
    } finally {
      releaseDirectories();
    }
  });
  mocks.verifyExecutable.mockReturnValue(executable);

  const chunks = [];
  const input = new Writable({
    write(chunk, _encoding, done) {
      chunks.push(Buffer.from(chunk));
      done();
    },
  });
  const stdout = new PassThrough();
  const child = Object.assign(new EventEmitter(), {
    stdout,
    stdio: [null, stdout, null, input, null, null, null, null],
    kill: vi.fn(() => true),
  });
  const started = Promise.withResolvers();
  mocks.spawn.mockImplementation(() => {
    if (noPipes) {
      delete child.stdout;
      delete child.stdio;
      queueMicrotask(() => {
        child.emit(
          "error",
          Object.assign(new Error("spawn failed"), { code: "EMFILE" }),
        );
        started.resolve();
      });
    } else queueMicrotask(() => child.emit("spawn"));
    return child;
  });
  const selection = { appPath, artifactFile, expected };
  if (refusal === "compatibility") {
    mocks.compatibility.mockImplementationOnce(() => {
      throw new Error(artifactFile);
    });
    await expect(prepareClosedUpdate(selection)).rejects.toThrow(
      /^UPDATE_CLOSED_LAUNCH_REFUSED$/u,
    );
    expect(mocks.compatibility).toHaveBeenCalledExactlyOnceWith(resources);
    expect(mocks.compatibility.mock.calls[0][0]).toBe(resources);
    expect(mocks.qualify).not.toHaveBeenCalled();
    expect(mocks.directories).not.toHaveBeenCalled();
    expect(remember).not.toHaveBeenCalled();
    expect(mocks.spawn).not.toHaveBeenCalled();
    return;
  }
  const run = await prepareClosedUpdate(selection);
  expect(mocks.capture).toHaveBeenCalledExactlyOnceWith(selection);
  expect(mocks.compatibility).toHaveBeenCalledExactlyOnceWith(resources);
  expect(mocks.compatibility.mock.calls[0][0]).toBe(resources);
  const finished = once(input, "finish");
  if (refusal) {
    if (refusal === "profile unknown")
      mocks.qualify.mockImplementationOnce(() => {
        throw new Error("UPDATE_CLOSED_PROFILE_UNKNOWN");
      });
    if (refusal === "beforeSpawn unknown")
      beforeSpawn.mockReturnValueOnce({ state: "unknown" });
    if (refusal === "close unknown") {
      beforeSpawn.mockReturnValueOnce({ state: "refused" });
      close.mockReturnValueOnce({ state: "unknown" });
    }
    if (refusal === "locator") remember.mockResolvedValue(false);
    if (refusal === "exception")
      remember.mockRejectedValue(new Error(recoveryRoot));
    if (refusal === "resources") verify.mockResolvedValue(false);
    if (refusal === "binary")
      mocks.verifyExecutable.mockImplementation(() => {
        throw new Error(executable);
      });
    if (refusal === "directory")
      check.mockImplementation(() => {
        throw new Error(recoveryRoot);
      });
    if (refusal === "profile")
      beforeSpawn.mockReturnValue({ state: "refused" });
    await expect(run(request, remember).result).rejects.toThrow(
      refusal.endsWith(" unknown")
        ? unknown
        : /^UPDATE_CLOSED_LAUNCH_REFUSED$/u,
    );
    expect(() => run(request, remember)).toThrow("UPDATE_CLOSED_LAUNCH_SPENT");
    expect(close).toHaveBeenCalledTimes(refusal === "profile unknown" ? 0 : 1);
    const loans = refusal === "profile unknown" ? 0 : 1;
    expect(releaseDirectories).toHaveBeenCalledTimes(loans);
    expect(releaseResources).toHaveBeenCalledTimes(loans);
    if (
      ["marker", "other root", "loan binary", "loan artifact"].includes(refusal)
    )
      expect(remember).not.toHaveBeenCalled();
    expect(mocks.spawn).not.toHaveBeenCalled();
    return;
  }
  const {
    result: pending,
    settled,
    recovery,
  } = run(request, evidence ?? remember);
  await Promise.race([
    noPipes ? started.promise : finished,
    pending.then(() => {
      throw new Error("Result arrived before the request was sent");
    }),
  ]);

  function held() {
    expect(recovery()).toStrictEqual({
      status: "unconfirmed",
      root: recoveryRoot,
    });
    expect(Object.isFrozen(recovery())).toBe(true);
    expect(mocks.verifyExecutable).toHaveBeenCalledOnce();
    expect(close).not.toHaveBeenCalled();
    expect(releaseDirectories).not.toHaveBeenCalled();
    expect(releaseResources).not.toHaveBeenCalled();
  }
  async function finish(text) {
    child.emit("exit", 0, null);
    const eof = once(stdout, "end");
    stdout.end(text);
    await eof;
    held();
    child.emit("close", 0, null);
  }
  return {
    run,
    pending,
    settled,
    recovery,
    remember,
    verify,
    beforeSpawn,
    close,
    releaseDirectories,
    releaseResources,
    child,
    chunks,
    held,
    finish,
  };
}

it("lends only the selected inputs and accepts a bound result after close", async () => {
  const f = await fixture();
  expect(mocks.compatibility).toHaveBeenCalledBefore(mocks.qualify);
  expect(mocks.compatibility).toHaveBeenCalledOnce();
  expect(f.remember).toHaveBeenCalledExactlyOnceWith(recoveryRoot);
  expect(f.remember).toHaveBeenCalledBefore(mocks.spawn);
  expect(f.beforeSpawn).toHaveBeenCalledBefore(mocks.spawn);
  expect(mocks.verifyExecutable).toHaveBeenCalledBefore(mocks.spawn);
  expect(f.verify).toHaveBeenCalledBefore(mocks.spawn);
  expect(mocks.spawn).toHaveBeenCalledExactlyOnceWith(
    executable,
    [
      "apply-closed-release",
      "--profile",
      binding.profileId,
      "--profile-root",
      binding.root,
      "--profile-device",
      binding.device,
      "--profile-inode",
      binding.inode,
      "--expected-build",
      expected.buildId,
    ],
    {
      cwd: "/",
      env: { LANG: "C.UTF-8", PATH: "/usr/bin:/bin" },
      stdio: ["ignore", "pipe", "ignore", "pipe", 41, 42, 43, 44],
    },
  );
  expect(Buffer.concat(f.chunks)).toEqual(Buffer.from(frame));
  await f.finish(reply);
  const result = await f.pending;
  expect(result).toStrictEqual(record);
  expect(f.recovery()).toStrictEqual({
    status: "verified",
    root: recoveryRoot,
    operationId: record.operationId,
    profileDigest,
  });
  expect(Object.isFrozen(f.recovery())).toBe(true);
  expect(Object.isFrozen(result)).toBe(true);
  expect(mocks.verifyExecutable).toHaveBeenCalledTimes(2);
  expect(f.close).toHaveBeenCalledOnce();
  expect(f.releaseDirectories).toHaveBeenCalledOnce();
  expect(f.releaseResources).toHaveBeenCalledOnce();
  expect(() => f.run(request, f.remember)).toThrow(
    "UPDATE_CLOSED_LAUNCH_SPENT",
  );
  expect(mocks.spawn).toHaveBeenCalledOnce();
});

it.each(["exit", "eof"])(
  "keeps the result pending across a full turn before close with %s first",
  async (first) => {
    const f = await fixture();
    const published = vi.fn();
    const settled = vi.fn();
    f.pending.then(published, published);
    f.settled.then(settled);
    const eof = once(f.child.stdout, "end");
    if (first === "exit") f.child.emit("exit", 0, null);
    f.child.stdout.end(reply);
    await eof;
    if (first === "eof") f.child.emit("exit", 0, null);
    await new Promise((resolve) => setImmediate(resolve));
    expect(published).not.toHaveBeenCalled();
    expect(settled).not.toHaveBeenCalled();
    f.held();
    f.child.emit("close", 0, null);
    await expect(f.pending).resolves.toStrictEqual(record);
    await f.settled;
    expect(published).toHaveBeenCalledExactlyOnceWith(record);
    expect(settled).toHaveBeenCalledOnce();
  },
);

it("leaves a bound result unconfirmed when closing the held attempt throws", async () => {
  const evidence = {
    file: request.recoveryParent + "/farol-closed-attempt-" + recoveryId,
    sha256: "8".repeat(64),
  };
  const held = {
    recoveryId,
    root: recoveryRoot,
    before: vi.fn(),
    check: vi.fn(() => true),
    close: vi.fn(() => {
      throw new Error("close failed");
    }),
  };
  mocks.holdClosedAttempt.mockReturnValueOnce(held);
  const f = await fixture(undefined, false, evidence);
  const rejected = expect(f.pending).rejects.toThrow(
    /^UPDATE_CLOSED_RESULT_UNKNOWN$/u,
  );
  expect(mocks.holdClosedAttempt).toHaveBeenCalledExactlyOnceWith(evidence);
  expect(held.close).not.toHaveBeenCalled();
  await f.finish(reply);
  await f.settled;
  await rejected;
  expect(held.check).toHaveBeenCalledOnce();
  expect(held.check).toHaveBeenCalledBefore(held.close);
  expect(held.close).toHaveBeenCalledOnce();
  expect(f.recovery()).toStrictEqual({
    status: "unconfirmed",
    root: recoveryRoot,
  });
  expect(f.close).toHaveBeenCalledOnce();
  expect(f.releaseDirectories).toHaveBeenCalledOnce();
  expect(f.releaseResources).toHaveBeenCalledOnce();
  expect(() => f.run(request, evidence)).toThrow("UPDATE_CLOSED_LAUNCH_SPENT");
  expect(mocks.spawn).toHaveBeenCalledOnce();
});

it.each([
  "loss",
  "overflow",
  "child error",
  "timeout",
  "target changed",
  "another attempt",
  "release failed",
])("retains custody through close on %s and never retries", async (failure) => {
  const f = await fixture();
  const rejected = expect(f.pending).rejects.toThrow(unknown);
  if (failure === "target changed")
    mocks.verifyExecutable.mockReturnValueOnce(
      "/fixture/replaced/farol-backend",
    );
  if (failure === "child error")
    f.child.emit("error", new Error("transport lost"));
  if (failure === "overflow") f.child.stdout.write(Buffer.alloc(513, 32));
  if (failure === "timeout") {
    await vi.advanceTimersByTimeAsync(604999);
    expect(f.child.kill).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(f.child.kill).toHaveBeenCalledExactlyOnceWith("SIGTERM");
  }
  await vi.advanceTimersByTimeAsync(0);
  f.held();
  expect(() => f.run(request, f.remember)).toThrow(
    "UPDATE_CLOSED_LAUNCH_SPENT",
  );
  if (failure === "release failed")
    f.close.mockReturnValueOnce({ state: "unknown" });
  let bytes = failure === "loss" ? "" : reply;
  if (failure === "another attempt")
    bytes = reply.replace(recoveryId, "6".repeat(32));
  await f.finish(bytes);
  await rejected;
  await f.settled;
  expect(f.recovery()).toStrictEqual({
    status: "unconfirmed",
    root: recoveryRoot,
  });
  expect(f.close).toHaveBeenCalledOnce();
  expect(f.releaseDirectories).toHaveBeenCalledOnce();
  expect(f.releaseResources).toHaveBeenCalledOnce();
  expect(mocks.spawn).toHaveBeenCalledOnce();
});

it("refuses an incompatible target before accessing the profile", async () => {
  await fixture("compatibility");
});

it.each([
  "loan binary",
  "loan artifact",
  "locator",
  "other root",
  "marker",
  "exception",
  "resources",
  "binary",
  "directory",
  "profile",
])(
  "spends the attempt before spawn on failed %s confirmation",
  async (reason) => {
    await fixture(reason);
  },
);

it.each(["profile unknown", "beforeSpawn unknown", "close unknown"])(
  "does not downgrade %s to a clean refusal",
  async (reason) => {
    await fixture(reason);
  },
);

it("keeps the original loan through asynchronous spawn failure without stdio", async () => {
  const f = await fixture(undefined, true);
  const rejected = expect(f.pending).rejects.toThrow(unknown);
  f.held();
  expect(f.chunks).toHaveLength(0);
  f.child.emit("close", -1, null);
  await rejected;
  await f.settled;
  expect(f.close).toHaveBeenCalledOnce();
  expect(f.releaseDirectories).toHaveBeenCalledOnce();
  expect(f.releaseResources).toHaveBeenCalledOnce();
  expect(() => f.run(request, f.remember)).toThrow(
    "UPDATE_CLOSED_LAUNCH_SPENT",
  );
  expect(mocks.spawn).toHaveBeenCalledOnce();
});

it.each(["failed signal", "exit without close"])(
  "reports UNKNOWN at the deadline and retains custody after %s",
  async (scenario) => {
    const f = await fixture();
    const reported = vi.fn();
    const unwound = vi.fn();
    const notice = f.pending.catch(reported);
    f.settled.then(unwound);
    if (scenario === "failed signal") f.child.kill.mockReturnValue(false);
    else f.child.emit("exit", 0, null);
    await vi.advanceTimersByTimeAsync(605000);
    expect(reported).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ message: unknown }),
    );
    await notice;
    expect(f.child.kill).toHaveBeenCalledTimes(
      scenario === "failed signal" ? 1 : 0,
    );
    expect(unwound).not.toHaveBeenCalled();
    f.held();
    expect(() => f.run(request, f.remember)).toThrow(
      "UPDATE_CLOSED_LAUNCH_SPENT",
    );
    if (scenario === "failed signal") f.child.emit("exit", 0, null);
    const eof = once(f.child.stdout, "end");
    f.child.stdout.end(reply);
    await eof;
    f.held();
    f.child.emit("close", 0, null);
    await f.settled;
    expect(unwound).toHaveBeenCalledOnce();
    expect(f.recovery()).toStrictEqual({
      status: "unconfirmed",
      root: recoveryRoot,
    });
    expect(f.close).toHaveBeenCalledOnce();
    expect(f.releaseDirectories).toHaveBeenCalledOnce();
    expect(f.releaseResources).toHaveBeenCalledOnce();
    await expect(f.pending).rejects.toThrow(unknown);
    expect(mocks.spawn).toHaveBeenCalledOnce();
  },
);
