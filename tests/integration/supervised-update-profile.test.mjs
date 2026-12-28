import { createHash } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { promotionUserData } from "../../tooling/promotion-obligations.mjs";
import { prepareClosedUpdate } from "../../tooling/supervised-update-launch.mjs";
import { qualifyClosedProfile } from "../../tooling/supervised-update-profile.mjs";

// Real existing-only storage reader over disposable markers. The OS account
// and Desktop launch pins are doubles. No installed profile or process is used.
const qualify = vi.hoisted(() => vi.fn());
vi.mock("../../apps/desktop/bridge/release/profile.ts", () => ({
  qualifyProfileLaunch: qualify,
}));

const launch = vi.hoisted(() => ({
  capture: vi.fn(),
  compatibility: vi.fn(),
  directories: vi.fn(),
  verifyExecutable: vi.fn(),
  spawn: vi.fn(),
}));
vi.mock("node:child_process", () => ({ spawn: launch.spawn }));
vi.mock("../../tooling/supervised-update-resources.mjs", () => ({
  captureClosedUpdateResources: launch.capture,
}));
vi.mock("../../tooling/supervised-update-compatibility.mjs", () => ({
  requireClosedUpdateCompatibility: launch.compatibility,
}));
vi.mock("../../tooling/supervised-update-directories.mjs", () => ({
  withClosedDirectories: launch.directories,
}));
vi.mock("../../src/pkg/kernel/infra/artifact.ts", () => ({
  createCoreArtifactVerifier: () => ({
    verifyCoreExecutable: launch.verifyExecutable,
  }),
}));

const platform = Object.getOwnPropertyDescriptor(process, "platform");
const uid = process.getuid() || 501;
let home;
let root;
let marker;
let identity;
let close;
let beforeSpawn;

function writeMarker(values = {}) {
  const record = {
    schema: "farol-native-profile/2",
    profileId: "test-profile",
    computerId: "test-computer",
    ...values,
  };
  fs.writeFileSync(marker, JSON.stringify(record), { mode: 0o600 });
}

function createRoot() {
  for (const child of ["computer", "task", "chat"])
    fs.mkdirSync(path.join(root, child), { mode: 0o700, recursive: true });
  writeMarker();
}

beforeEach(() => {
  home = fs.realpathSync(
    fs.mkdtempSync(path.join(os.tmpdir(), "closed-profile-")),
  );
  root = path.join(promotionUserData(home), "farol-state", "go-core");
  marker = path.join(root, "profile.json");
  createRoot();
  const stat = fs.lstatSync(root, { bigint: true });
  identity = { device: String(stat.dev), inode: String(stat.ino) };
  Object.defineProperty(process, "platform", { ...platform, value: "darwin" });
  vi.spyOn(process, "getuid").mockReturnValue(uid);
  vi.spyOn(process, "geteuid").mockReturnValue(uid);
  vi.spyOn(os, "userInfo").mockReturnValue({ uid, homedir: home });
  vi.stubEnv("HOME", path.join(home, "ignored"));
  close = vi.fn(() => ({ state: "closed" }));
  beforeSpawn = vi.fn(() => ({
    state: "qualified",
    binding: { home, root, profileId: "test-profile", ...identity },
  }));
  qualify
    .mockReset()
    .mockReturnValue({ state: "qualified", profile: { beforeSpawn, close } });
});

afterEach(() => {
  Object.defineProperty(process, "platform", platform);
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
  fs.rmSync(home, { recursive: true, force: true });
});

it.each([1, 2])(
  "retains the pins for an existing v%i profile until caller close",
  (version) => {
    writeMarker({ schema: `farol-native-profile/${version}` });
    const original = fs.readFileSync(marker);
    const { dev, ino } = fs.lstatSync(marker, { bigint: true });
    const opened = vi.spyOn(fs, "openSync");
    const release = watchMarkerClose();
    const owner = qualifyClosedProfile();
    const fd = retainedMarker(opened);
    const expected = createHash("sha256")
      .update(
        Buffer.concat([
          Buffer.from(["farol.profile-marker/1", dev, ino, ""].join("\n")),
          original,
        ]),
      )
      .digest("hex");
    expect(Object.isFrozen(owner)).toBe(true);
    expect(owner.markerSha256).toBe(expected);
    const selection = { home, root, profileId: "test-profile" };
    expect(qualify).toHaveBeenCalledWith(selection);
    expect(owner.beforeSpawn()).toEqual({
      state: "qualified",
      binding: { ...selection, ...identity },
    });
    expect(fs.fstatSync(fd, { bigint: true })).toMatchObject({ dev, ino });
    expect(owner.beforeSpawn()).toMatchObject({
      code: "PROFILE_LAUNCH_CONSUMED",
    });
    expect(fs.fstatSync(fd, { bigint: true })).toMatchObject({ dev, ino });
    expect(release.spy).not.toHaveBeenCalledWith(fd);
    expect(beforeSpawn).toHaveBeenCalledTimes(1);
    expect(close).not.toHaveBeenCalled();
    const closed = owner.close();
    expect(closed).toEqual({ state: "closed" });
    expect(owner.close()).toBe(closed);
    expectReleasedOnce(release, fd, { dev, ino });
    expect(close).toHaveBeenCalledTimes(1);
    expect(fs.readFileSync(marker)).toEqual(original);
    expect(fs.readdirSync(path.join(root, "computer"))).toEqual([]);
  },
);

it.each(["profile.json", "task", "computer", "chat"])(
  "leaves missing %s absent",
  (name) => {
    const missing = path.join(root, name);
    fs.rmSync(missing, { recursive: true });
    expect(qualifyClosedProfile).toThrow(/^UPDATE_CLOSED_PROFILE_REFUSED$/u);
    expect(fs.existsSync(missing)).toBe(false);
    expect(qualify).not.toHaveBeenCalled();
  },
);

it("preserves an unreadable marker without leaking its contents", () => {
  fs.writeFileSync(marker, "unfinished private marker");
  expect(qualifyClosedProfile).toThrow(/^UPDATE_CLOSED_PROFILE_REFUSED$/u);
  expect(fs.readFileSync(marker, "utf8")).toBe("unfinished private marker");
});

it("rejects a refused bridge selection", () => {
  qualify.mockReturnValueOnce({ state: "refused" });
  expect(qualifyClosedProfile).toThrow(/^UPDATE_CLOSED_PROFILE_REFUSED$/u);
  expect(beforeSpawn).not.toHaveBeenCalled();
});

it("refuses a different pinned root even if the original name was restored", () => {
  beforeSpawn.mockReturnValueOnce({
    state: "qualified",
    binding: { home, root, profileId: "test-profile", ...identity, inode: "0" },
  });
  const owner = qualifyClosedProfile();
  expect(owner.beforeSpawn()).toMatchObject({ code: "PROFILE_CHANGED" });
  expect(close).not.toHaveBeenCalled();
  owner.close();
  expect(close).toHaveBeenCalledTimes(1);
});

it("preserves the bridge's unknown result and retains pins until close", () => {
  const failure = {
    state: "unknown",
    code: "PROFILE_BOUNDARY_UNKNOWN",
    retry: "never",
  };
  beforeSpawn.mockReturnValueOnce(failure);
  const owner = qualifyClosedProfile();
  expect(owner.beforeSpawn()).toBe(failure);
  expect(close).not.toHaveBeenCalled();
  owner.close();
  expect(close).toHaveBeenCalledTimes(1);
});

function replaceMarker() {
  const replacement = marker + ".other";
  fs.writeFileSync(replacement, fs.readFileSync(marker), { mode: 0o600 });
  fs.renameSync(replacement, marker);
}

const changes = [
  ["identical marker on a new inode", replaceMarker],
  [
    "trailing whitespace on the original inode",
    () => fs.appendFileSync(marker, " "),
  ],
  ["another link to the marker", () => fs.linkSync(marker, marker + ".alias")],
  ["marker permissions", () => fs.chmodSync(marker, 0o640)],
  ["computer", () => writeMarker({ computerId: "other-computer" })],
  ["profile", () => writeMarker({ profileId: "other-profile" })],
  [
    "root with matching marker",
    () => {
      fs.renameSync(root, root + ".original");
      createRoot();
    },
  ],
];

it.each(changes)(
  "releases pins on a changed %s during capture",
  (_, change) => {
    qualify.mockImplementationOnce(() => {
      change();
      return { state: "qualified", profile: { beforeSpawn, close } };
    });
    expect(qualifyClosedProfile).toThrow(/^UPDATE_CLOSED_PROFILE_REFUSED$/u);
    expect(close).toHaveBeenCalledTimes(1);
    expect(beforeSpawn).not.toHaveBeenCalled();
  },
);

it.each(changes)(
  "consumes a launch on changed %s before spawn",
  (_, change) => {
    const owner = qualifyClosedProfile();
    change();
    const changed = fs.readFileSync(marker);
    expect(owner.beforeSpawn()).toEqual({
      state: "refused",
      code: "PROFILE_CHANGED",
      retry: "never",
    });
    expect(fs.readFileSync(marker)).toEqual(changed);
    writeMarker();
    expect(owner.beforeSpawn()).toMatchObject({
      code: "PROFILE_LAUNCH_CONSUMED",
    });
    expect(beforeSpawn).not.toHaveBeenCalled();
    owner.close();
    expect(close).toHaveBeenCalledTimes(1);
  },
);

it("refuses a closed owner before reading storage again", () => {
  const owner = qualifyClosedProfile();
  owner.close();
  fs.unlinkSync(marker);
  expect(owner.beforeSpawn()).toMatchObject({ code: "PROFILE_CLOSED" });
  expect(beforeSpawn).not.toHaveBeenCalled();
});

it.each([
  ["linux", 501, 501],
  ["darwin", 0, 0],
  ["darwin", 501, 502],
])(
  "refuses an unsupported platform or uid before account lookup (%s %i %i)",
  (system, real, effective) => {
    Object.defineProperty(process, "platform", { ...platform, value: system });
    process.getuid.mockReturnValue(real);
    process.geteuid.mockReturnValue(effective);
    expect(qualifyClosedProfile).toThrow(/^UPDATE_CLOSED_PROFILE_REFUSED$/u);
    expect(os.userInfo).not.toHaveBeenCalled();
  },
);

it("preserves uncertainty from initial qualification without exposing details", () => {
  qualify.mockReturnValueOnce({
    state: "unknown",
    code: "PROFILE_CLEANUP_UNKNOWN",
    retry: "never",
  });
  expect(qualifyClosedProfile).toThrow(/^UPDATE_CLOSED_PROFILE_UNKNOWN$/u);
  expect(beforeSpawn).not.toHaveBeenCalled();
  expect(close).not.toHaveBeenCalled();
});

it.each(["reported", "thrown"])(
  "preserves %s cleanup failure after marker change",
  (mode) => {
    qualify.mockImplementationOnce(() => {
      writeMarker({ computerId: "changed" });
      return { state: "qualified", profile: { beforeSpawn, close } };
    });
    close.mockImplementationOnce(() => {
      if (mode === "thrown") throw new Error(root);
      return {
        state: "unknown",
        code: "PROFILE_CLEANUP_UNKNOWN",
        retry: "never",
      };
    });
    expect(qualifyClosedProfile).toThrow(/^UPDATE_CLOSED_PROFILE_UNKNOWN$/u);
    expect(beforeSpawn).not.toHaveBeenCalled();
    expect(close).toHaveBeenCalledOnce();
  },
);

it("checks again after the bridge consumes the launch", () => {
  const owner = qualifyClosedProfile();
  beforeSpawn.mockImplementationOnce(() => {
    replaceMarker();
    return {
      state: "qualified",
      binding: { home, root, profileId: "test-profile", ...identity },
    };
  });
  expect(owner.beforeSpawn()).toMatchObject({ code: "PROFILE_CHANGED" });
  owner.close();
});

it("checks exact bytes even when metadata looks unchanged", () => {
  fs.appendFileSync(marker, " ");
  const owner = qualifyClosedProfile();
  const original = fs.lstatSync(marker, { bigint: true });
  const stat = fs.lstatSync;
  const fstat = fs.fstatSync;
  vi.spyOn(fs, "lstatSync").mockImplementation((name, options) =>
    name === marker && options?.bigint ? original : stat(name, options),
  );
  vi.spyOn(fs, "fstatSync").mockImplementation((fd, options) => {
    const current = fstat(fd, options);
    return current.ino === original.ino && current.dev === original.dev
      ? original
      : current;
  });
  fs.writeFileSync(marker, fs.readFileSync(marker, "utf8").trimEnd() + "\n");
  expect(owner.beforeSpawn()).toMatchObject({ code: "PROFILE_CHANGED" });
  expect(beforeSpawn).not.toHaveBeenCalled();
  owner.close();
});

function retainedMarker(opened) {
  const index = opened.mock.calls.findIndex(([name]) => name === marker);
  expect(index).toBeGreaterThanOrEqual(0);
  expect(opened.mock.calls[index][1]).toBe(
    fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW | fs.constants.O_NONBLOCK,
  );
  return opened.mock.results[index].value;
}

// The OS can reuse a closed descriptor before the next assertion runs.
function watchMarkerClose() {
  const closeFile = fs.closeSync;
  const closed = [];
  const spy = vi.spyOn(fs, "closeSync").mockImplementation((fd) => {
    const { dev, ino } = fs.fstatSync(fd, { bigint: true });
    closeFile(fd);
    closed.push({ fd, dev, ino });
  });
  return { spy, closed };
}

function expectReleasedOnce({ spy, closed }, fd, identity) {
  expect(spy.mock.calls.filter(([value]) => value === fd)).toHaveLength(1);
  expect(closed.filter((entry) => entry.fd === fd)).toEqual([
    { fd, ...identity },
  ]);
}

it("refuses a marker swapped during remember before the supervisor can spawn", async () => {
  const build = { buildId: "a".repeat(64) };
  const expected = { ...build, artifactSha256: "b".repeat(64) };
  const approved = Object.freeze({ ...expected, binarySha256: "c".repeat(64) });
  launch.compatibility.mockReturnValueOnce(approved);
  const request = {
    privateDirectory: "/fixture/private",
    recoveryParent: "/fixture/recovery",
  };
  const check = vi.fn();
  launch.capture.mockResolvedValueOnce({
    app: "/fixture/Farol.app",
    verify: async () => true,
    withClosedUpdate(input, profileMarkerSha256, use) {
      return use({
        frame: JSON.stringify({
          ...input,
          selection: { expected },
          recoveryId: "7".repeat(32),
          profileMarkerSha256,
        }),
        recoveryRoot: "/fixture/recovery/farol-closed-pair-" + "7".repeat(32),
        goCoreBuild: build,
        goCoreArtifact: {
          build,
          binary: { path: "farol-backend", sha256: approved.binarySha256 },
        },
      });
    },
  });
  launch.directories.mockImplementationOnce(async (_, __, use) =>
    use({ check }),
  );
  launch.verifyExecutable.mockReturnValueOnce("/fixture/farol-backend");
  const run = await prepareClosedUpdate({ expected });
  const { dev, ino } = fs.lstatSync(marker, { bigint: true });
  const opened = vi.spyOn(fs, "openSync");
  const release = watchMarkerClose();
  const remember = vi.fn(() => {
    replaceMarker();
    return true;
  });
  const { result, settled } = run(request, remember);
  await expect(result).rejects.toThrow(/^UPDATE_CLOSED_LAUNCH_REFUSED$/u);
  await settled;
  expect(remember).toHaveBeenCalledExactlyOnceWith(
    "/fixture/recovery/farol-closed-pair-" + "7".repeat(32),
  );
  expect(fs.lstatSync(marker, { bigint: true })).not.toMatchObject({
    dev,
    ino,
  });
  expect(launch.verifyExecutable).toHaveBeenCalledOnce();
  expect(check).toHaveBeenCalledOnce();
  expect(beforeSpawn).not.toHaveBeenCalled();
  expect(launch.spawn).not.toHaveBeenCalled();
  expect(close).toHaveBeenCalledOnce();
  expectReleasedOnce(release, retainedMarker(opened), { dev, ino });
});

it("releases the descriptor on refusal even when the bridge loses custody", () => {
  const opened = vi.spyOn(fs, "openSync");
  let release;
  qualify.mockImplementationOnce(() => {
    release = vi.spyOn(fs, "closeSync");
    return {
      state: "unknown",
      code: "PROFILE_CLEANUP_UNKNOWN",
      retry: "never",
    };
  });
  expect(qualifyClosedProfile).toThrow(/^UPDATE_CLOSED_PROFILE_UNKNOWN$/u);
  expect(release).toHaveBeenCalledExactlyOnceWith(retainedMarker(opened));
});

it("closes the retained marker once despite uncertain bridge cleanup", () => {
  const opened = vi.spyOn(fs, "openSync");
  const owner = qualifyClosedProfile();
  const fd = retainedMarker(opened);
  expect(fs.fstatSync(fd).isFile()).toBe(true);
  close.mockImplementationOnce(() => {
    throw new Error(root);
  });
  const release = vi.spyOn(fs, "closeSync");
  expect(owner.close()).toEqual({
    state: "unknown",
    code: "PROFILE_CLEANUP_UNKNOWN",
    retry: "never",
  });
  expect(owner.close()).toMatchObject({ state: "unknown" });
  expect(release).toHaveBeenCalledExactlyOnceWith(fd);
  expect(close).toHaveBeenCalledOnce();
});

it("reports an uncertain marker close once and never retries the descriptor", () => {
  const owner = qualifyClosedProfile();
  const realClose = fs.closeSync;
  const release = vi.spyOn(fs, "closeSync").mockImplementationOnce((fd) => {
    realClose(fd);
    throw new Error(marker);
  });
  expect(owner.close()).toMatchObject({
    state: "unknown",
    code: "PROFILE_CLEANUP_UNKNOWN",
  });
  expect(owner.close()).toMatchObject({ state: "unknown" });
  expect(release).toHaveBeenCalledOnce();
  expect(close).toHaveBeenCalledOnce();
});
