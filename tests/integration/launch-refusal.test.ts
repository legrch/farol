import fs from "node:fs";
import path from "node:path";
import { randomUUID } from "node:crypto";
import { afterEach, expect, it } from "vitest";
import { spawnCore } from "../../apps/desktop/engine/bridge/process/spawn";
import { unstatedProfile } from "../../apps/desktop/engine/bridge/channel/handshake";
import { createStartup } from "../../apps/desktop/host/startup/startup";
import { leaveRunMarker } from "../support/marker";
import { createRestartPolicy } from "../../apps/desktop/engine/restart";
import { goCoreExecutable } from "../support/rules";
import { profileParent, writeSettings } from "../support/settings";
import { firstSettings } from "../support/first-run";

const roots: string[] = [];
afterEach(() => {
  for (const root of roots.splice(0))
    fs.rmSync(root, { recursive: true, force: true });
});

function fixture() {
  const state = fs.realpathSync(
    fs.mkdtempSync(path.join(profileParent(), "farol-refuse-")),
  );
  fs.chmodSync(state, 0o700);
  roots.push(state);
  const home = path.join(state, "home");
  fs.mkdirSync(home, { mode: 0o700 });
  const launch = {
    stateDirectory: state,
    home,
    ownerId: "owner-desktop",
    startupMode: "fresh" as const,
    hostLifetimeId: randomUUID(),
    childLaunchId: randomUUID(),
  };
  const start = (
    overrides: Partial<typeof launch> & { computerId?: string } = {},
  ) =>
    spawnCore(goCoreExecutable(), unstatedProfile, "development", 15000, {
      ...launch,
      ...overrides,
    });
  const check = () =>
    spawnCore(
      goCoreExecutable(),
      "settings-check",
      "development",
      15000,
      undefined,
      state,
    );
  return { state, home, start, check };
}

async function refused(
  start: () => ReturnType<typeof spawnCore>,
  code: string,
) {
  const policy = createRestartPolicy({
    now: () => 1,
    quitting: () => false,
    leaseHeld: () => false,
  });
  policy.startupFinished();
  expect(policy.lost(true)).toEqual({ kind: "start" });
  expect(policy.spawning()).toEqual({ kind: "start" });
  const error = await start().then(
    async (client) => {
      await client.close();
      throw new Error("unexpected handshake");
    },
    (cause: unknown) => cause,
  );
  expect(error).toMatchObject({ state: "refused", code });
  expect(policy.startFailed(error)).toEqual({ kind: "stop", cause: "refused" });
  expect(policy.look()).toEqual({ kind: "stop", cause: "refused" });
}

it.each([
  ["corrupt", "SETTINGS_CORRUPT"],
  ["unsafe", "SETTINGS_UNSAFE"],
  ["legacy", "CONFIG_RENAME_REQUIRED"],
  ["argument", "PROFILE_BINDING_INVALID"],
  ["home", "PROFILE_PATH_REFUSED"],
  ["newer", "FAROL_PROFILE_NEWER_THAN_BUILD"],
] as const)(
  "answers the handshake once for %s and allows no restart",
  async (kind, code) => {
    const { state, home, start } = fixture();
    const root = path.join(state, "go-core");
    const file = path.join(state, "config.json");
    if (kind === "corrupt" || kind === "unsafe")
      fs.writeFileSync(file, "{", { mode: kind === "unsafe" ? 0o644 : 0o600 });
    if (kind === "legacy")
      fs.writeFileSync(path.join(state, "product-settings.json"), "{}", {
        mode: 0o600,
      });
    if (kind === "newer") {
      fs.mkdirSync(root, { mode: 0o700 });
      fs.writeFileSync(
        path.join(root, "profile.json"),
        JSON.stringify({ schema: "farol-native-profile/3" }),
        { mode: 0o600 },
      );
    }
    const before = fs.readdirSync(state, { recursive: true });
    await refused(
      () =>
        start(
          kind === "argument"
            ? { home: "relative" }
            : kind === "home"
              ? { home: path.join(home, "missing") }
              : {},
        ),
      code,
    );
    expect(fs.readdirSync(state, { recursive: true })).toEqual(before);
    if (kind === "corrupt" || kind === "unsafe")
      expect(fs.readFileSync(file, "utf8")).toBe("{");
  },
);

it("checks the saved Computer and the fresh claim before serving a second host", async () => {
  const { start } = fixture();
  const first = await start();
  try {
    expect(first.savedSettings).toBe(false);
    await refused(
      () => start({ computerId: randomUUID() }),
      "SETTINGS_COMPUTER_MISMATCH",
    );
    await refused(() => start(), "FRESH_SESSION_CLAIM_BUSY");
  } finally {
    await first.close();
  }
}, 30000);

it.each([
  ["another Computer", "SETTINGS_COMPUTER_MISMATCH"],
  ["a newer profile", "FAROL_PROFILE_NEWER_THAN_BUILD"],
] as const)(
  "preserves crash evidence when admission refuses %s",
  async (_kind, code) => {
    const { state, start, check } = fixture();
    const first = await start();
    await first.close();
    if (code === "SETTINGS_COMPUTER_MISMATCH") {
      writeSettings(state, firstSettings(randomUUID()));
    } else {
      fs.writeFileSync(
        path.join(state, "go-core", "profile.json"),
        JSON.stringify({ schema: "farol-native-profile/3" }),
      );
    }
    await leaveRunMarker(state, {
      pid: 2 ** 31 - 1, // No process can hold this PID on macOS or Linux.
      now: Date.now(),
      bootTime: null,
      processStart: null,
    });
    const marker = path.join(state, "running.json");
    const history = path.join(state, "run-history");
    const prior = path.join(history, randomUUID());
    fs.mkdirSync(history, { mode: 0o700 });
    fs.mkdirSync(prior, { mode: 0o700 });
    fs.copyFileSync(marker, path.join(prior, "running.json"));
    const evidence = () => ({
      marker: fs.readFileSync(marker),
      history: fs.readdirSync(history, { recursive: true }),
      archived: fs.readFileSync(path.join(prior, "running.json")),
      settings: fs.readFileSync(path.join(state, "config.json")),
    });
    const before = evidence();
    const startup = createStartup({
      app: { whenReady: async () => {}, hasSingleInstanceLock: () => true },
      stateRoot: state,
      compiledGoCore: {},
      checkSettings: async () => {
        const probe = await check();
        await probe.close();
      },
      desktopAdmission: { quitInProgress: false },
      primaryInstanceLock: () => true,
      runtimeStopping: () => false,
      startupStage: () => {},
    });
    await expect(startup.admit(async () => true)).rejects.toMatchObject({
      state: "refused",
      code,
    });
    expect(evidence()).toEqual(before);
    await refused(start, code);
    expect(evidence()).toEqual(before);
  },
);

it("checks recovery without provisioning, and never substitutes defaults for corruption", async () => {
  const { state, start, check } = fixture();
  const empty = await check();
  await empty.close();
  expect(fs.readdirSync(state)).toEqual(["home"]);
  writeSettings(state, firstSettings(randomUUID()));
  const saved = await start();
  try {
    expect(saved.savedSettings).toBe(true);
  } finally {
    await saved.close();
  }
  fs.writeFileSync(path.join(state, "config.json"), "{");
  await refused(check, "SETTINGS_CORRUPT");
});
