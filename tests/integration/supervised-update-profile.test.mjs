import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { promotionUserData } from "../../tooling/promotion-obligations.mjs";
import { qualifyClosedProfile } from "../../tooling/supervised-update-profile.mjs";

// Real existing-only storage reader over disposable markers. The OS account
// and Desktop launch pins are doubles. No installed profile or process is used.
const qualify = vi.hoisted(() => vi.fn());
vi.mock("../../apps/desktop/bridge/profile.ts", () => ({
  qualifyProfileLaunch: qualify,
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
    const owner = qualifyClosedProfile();
    const selection = { home, root, profileId: "test-profile" };
    expect(qualify).toHaveBeenCalledWith(selection);
    expect(owner.beforeSpawn()).toEqual({
      state: "qualified",
      binding: { ...selection, ...identity },
    });
    expect(owner.beforeSpawn()).toMatchObject({
      code: "PROFILE_LAUNCH_CONSUMED",
    });
    expect(beforeSpawn).toHaveBeenCalledTimes(1);
    expect(close).not.toHaveBeenCalled();
    expect(owner.close()).toEqual({ state: "closed" });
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

const changes = [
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
