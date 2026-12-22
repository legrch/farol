import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import { randomUUID } from "node:crypto";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  E2E_WINDOW_LIFETIME_PREFIX,
  type E2EWindowLifetimeFrame,
  type FrozenSnapshot,
} from "./e2e-window-observer.ts";
import type { E2EWindowBootstrapPorts } from "./bootstrap.ts";
import { windowFixture } from "../../../tests/support/window.ts";

// Consumer-owned port fixtures only; no Electron runtime or native window proof.
const electron = vi.hoisted(() => ({
  app: { on: vi.fn(), once: vi.fn(), getPath: vi.fn() },
  BrowserWindow: { getAllWindows: vi.fn(() => []) },
  writeSync: vi.fn((_fd: number, line: string) => line.length),
}));
vi.mock("electron", () => electron);
vi.mock("node:fs", async (original) => ({
  ...(await original<typeof import("node:fs")>()),
  writeSync: electron.writeSync,
}));

const temporaryRoots: string[] = [];
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
  for (const root of temporaryRoots.splice(0))
    fs.rmSync(root, { recursive: true, force: true });
});

function proofFixture() {
  const root = fs.realpathSync(
    fs.mkdtempSync(path.join(os.tmpdir(), "farol-e2e-home-")),
  );
  temporaryRoots.push(root);
  fs.chmodSync(root, 0o700);
  const home = path.join(root, "home");
  const library = path.join(home, "Library");
  const appData = path.join(library, "Application Support");
  for (const directory of [home, library, appData])
    fs.mkdirSync(directory, { mode: 0o700 });
  const proof: string = randomUUID();
  fs.writeFileSync(path.join(root, ".farol-e2e-root"), proof, { mode: 0o600 });
  return {
    FAROL_E2E: "1",
    HOME: home,
    FAROL_E2E_APP_DATA: appData,
    FAROL_E2E_TEST_ROOT: root,
    FAROL_E2E_TEST_PROOF: proof,
  };
}

async function bootstrapFixture(
  env: E2EWindowBootstrapPorts["env"],
  argv = ["--preview-window-mode=hidden"],
) {
  vi.stubEnv("FAROL_E2E", undefined); // Default import remains inert in port tests.
  const { installE2EWindowObserver } = await import("./bootstrap.ts");
  const app = {};
  const ports: E2EWindowBootstrapPorts = {
    env,
    argv,
    pid: 1234,
    app,
    existingWindows: vi.fn(() => []),
    subscribeCreated: vi.fn(),
    onNodeExit: vi.fn(),
    onAppQuit: vi.fn(),
    write: vi.fn(),
  };
  return { ports, install: () => installE2EWindowObserver(ports) };
}

describe("first-import E2E window bootstrap", () => {
  it("is the first main import and depends only on minimal validation and observer modules", () => {
    const main = fs.readFileSync("src/apps/desktop/main.ts", "utf8");
    expect(
      main.startsWith('import "../../../apps/desktop/bridge/bootstrap.ts";\n'),
    ).toBe(true);
    const source = fs.readFileSync("apps/desktop/bridge/bootstrap.ts", "utf8");
    const dependencies = [...source.matchAll(/from "([^" ]+)"/gu)].map(
      (match) => match[1],
    );
    expect(dependencies).toEqual([
      "electron",
      "node:fs",
      "../host/settings.ts",
      "../window/placement.ts",
      "./e2e-window-observer.ts",
    ]);
    const pure = fs.readFileSync(
      "apps/desktop/bridge/e2e-window-observer.ts",
      "utf8",
    );
    expect(pure).not.toMatch(/\bimport\b|\bprocess\b|node:|electron/u);
  });

  it.each([
    "ordinary",
    "visible",
    "invalid-mode",
    "invalid-proof",
    "missing-proof",
    "invalid-home",
  ])(
    "installs no hooks or readback on %s launch and never reads native paths",
    async (kind) => {
      const env = proofFixture();
      if (kind === "ordinary") env.FAROL_E2E = "0";
      if (kind === "invalid-proof") env.FAROL_E2E_TEST_PROOF = randomUUID();
      if (kind === "missing-proof") env.FAROL_E2E_TEST_PROOF = "";
      if (kind === "invalid-home") env.HOME = "/invalid-e2e-home";
      const argv =
        kind === "visible"
          ? ["--preview-window-mode=secondary-visible"]
          : kind === "invalid-mode"
            ? ["--preview-window-mode=hidden", "--preview-window-mode=hidden"]
            : ["--preview-window-mode=hidden"];
      const f = await bootstrapFixture(env, argv);
      const lstat = vi.spyOn(fs, "lstatSync");
      const realpath = vi.spyOn(fs.realpathSync, "native");
      f.install();
      expect(Object.getOwnPropertyNames(f.ports.app)).toEqual([]);
      for (const call of [
        f.ports.existingWindows,
        f.ports.subscribeCreated,
        f.ports.onNodeExit,
        f.ports.onAppQuit,
        f.ports.write,
      ])
        expect(call).not.toHaveBeenCalled();
      if (kind !== "invalid-proof") {
        expect(lstat).not.toHaveBeenCalled();
        expect(realpath).not.toHaveBeenCalled();
      }
      for (const [candidate] of lstat.mock.calls)
        expect(
          String(candidate).startsWith(env.FAROL_E2E_TEST_ROOT + "/") ||
            candidate === env.FAROL_E2E_TEST_ROOT,
        ).toBe(true);
      expect(electron.app.getPath).not.toHaveBeenCalled();
    },
  );

  it("reuses physical proof, exposes only a frozen snapshot function and synchronous frames", async () => {
    const f = await bootstrapFixture(proofFixture());
    const lstat = vi.spyOn(fs, "lstatSync");
    f.install();
    expect(lstat).toHaveBeenCalled();
    const descriptor = Object.getOwnPropertyDescriptor(
      f.ports.app,
      "__farolE2EWindowLifetime",
    )!;
    expect(descriptor).toMatchObject({ writable: false, configurable: false });
    expect(descriptor.set).toBeUndefined();
    const snapshot = descriptor.value as () => FrozenSnapshot;
    expect(snapshot()).toMatchObject({ pid: 1234, observerFault: false });
    const created = vi.mocked(f.ports.subscribeCreated).mock.calls[0]![0];
    const w = windowFixture();
    created(w.window);
    w.fire("show");
    vi.mocked(f.ports.onNodeExit).mock.calls[0]![0](0);
    vi.mocked(f.ports.onAppQuit).mock.calls[0]![0](0);
    w.fire("focus");
    const frames = vi.mocked(f.ports.write).mock.calls.map(([line]) => {
      expect(line.startsWith(E2E_WINDOW_LIFETIME_PREFIX)).toBe(true);
      expect(line.endsWith("\n")).toBe(true);
      return JSON.parse(
        line.slice(E2E_WINDOW_LIFETIME_PREFIX.length),
      ) as E2EWindowLifetimeFrame;
    });
    expect(frames.map((frame) => frame.event)).toEqual([
      "armed",
      "created",
      "show",
      "node-exit",
      "app-quit",
      "focus",
    ]);
    expect(frames.at(-1)).toMatchObject({
      violations: 2,
      createdWindows: 1,
      pid: 1234,
    });
    expect(electron.app.getPath).not.toHaveBeenCalled();
  });

  it("publishes both terminal frames once for the drained hard exit, which skips quit and exit", async () => {
    const f = await bootstrapFixture(proofFixture());
    const mod = await import("./bootstrap.ts");
    f.install();
    const drained = mod.e2eDrainedExitObservation();
    expect(drained).toBeTypeOf("function");
    drained!();
    drained!();
    // A later graceful hook for the same kind adds nothing.
    vi.mocked(f.ports.onNodeExit).mock.calls[0]![0](0);
    vi.mocked(f.ports.onAppQuit).mock.calls[0]![0](0);
    const frames = vi
      .mocked(f.ports.write)
      .mock.calls.map(
        ([line]) =>
          JSON.parse(
            line.slice(E2E_WINDOW_LIFETIME_PREFIX.length),
          ) as E2EWindowLifetimeFrame,
      );
    expect(frames.map((frame) => [frame.event, frame.exitCode])).toEqual([
      ["armed", null],
      ["app-quit", 0],
      ["node-exit", 0],
    ]);
  });

  it("destroys open windows first so the drained hard exit satisfies the consumer's terminal proof", async () => {
    const f = await bootstrapFixture(proofFixture());
    const mod = await import("./bootstrap.ts");
    const w = windowFixture();
    const ports = {
      ...f.ports,
      destroyWindows: vi.fn(() => w.fire("closed")),
    };
    mod.installE2EWindowObserver(ports);
    vi.mocked(f.ports.subscribeCreated).mock.calls[0]![0](w.window);
    const snapshot = Object.getOwnPropertyDescriptor(
      f.ports.app,
      "__farolE2EWindowLifetime",
    )!.value as () => FrozenSnapshot;
    const before = snapshot();
    expect(before.openWindows).toBe(1);
    mod.e2eDrainedExitObservation()!();
    // Everything is already written when the call returns: nothing is queued
    // behind the SIGKILL that follows.
    const frames = vi
      .mocked(f.ports.write)
      .mock.calls.map(
        ([line]) =>
          JSON.parse(
            line.slice(E2E_WINDOW_LIFETIME_PREFIX.length),
          ) as E2EWindowLifetimeFrame,
      );
    expect(frames.map((frame) => frame.event)).toEqual([
      "armed",
      "created",
      "closed",
      "app-quit",
      "node-exit",
    ]);
    const { assertWindowLifetime } = (await import(
      // @ts-expect-error The harness library is plain JavaScript without types.
      "../../../tests/e2e/lib/native-window-observation.mjs"
    )) as {
      assertWindowLifetime: (
        before: unknown,
        trace: unknown,
        exit: unknown,
      ) => { final: { openWindows: number } };
    };
    const proof = assertWindowLifetime(
      before,
      { frames, malformed: false, overflow: false, complete: true },
      { pid: 1234, code: 0, signal: null },
    );
    expect(proof.final.openWindows).toBe(0);
  });

  it("executes the first-import installation with exact native ports after valid proof", async () => {
    vi.resetModules();
    const env = proofFixture();
    for (const [key, value] of Object.entries(env)) vi.stubEnv(key, value);
    vi.stubEnv("FAROL_ENVIRONMENT", undefined);
    vi.stubEnv("FAROL_ACCEPTANCE_PROFILE", undefined);
    const argv = process.argv;
    const exits: ((code: number) => void)[] = [];
    const once = process.once.bind(process);
    vi.spyOn(process, "once").mockImplementation((event, listener) => {
      if (event === "exit") {
        exits.push(listener as (code: number) => void);
        return process;
      }
      return once(event, listener);
    });
    electron.app.on.mockClear();
    electron.app.once.mockClear();
    electron.BrowserWindow.getAllWindows.mockClear();
    electron.writeSync.mockClear();
    try {
      process.argv = ["electron", "main.cjs", "--preview-window-mode=hidden"];
      await import("./bootstrap.ts");
    } finally {
      process.argv = argv;
    }
    expect(electron.app.on).toHaveBeenCalledWith(
      "browser-window-created",
      expect.any(Function),
    );
    expect(electron.app.on.mock.invocationCallOrder[0]).toBeLessThan(
      electron.BrowserWindow.getAllWindows.mock.invocationCallOrder[0]!,
    );
    expect(electron.app.once).toHaveBeenCalledWith(
      "quit",
      expect.any(Function),
    );
    expect(exits).toHaveLength(1);
    exits[0]!(0);
    const quit = electron.app.once.mock.calls[0]![1] as (
      _event: unknown,
      code: number,
    ) => void;
    quit({}, 0);
    const lines = electron.writeSync.mock.calls.map(([fd, line]) => {
      expect(fd).toBe(2);
      return JSON.parse(
        line.slice(E2E_WINDOW_LIFETIME_PREFIX.length),
      ) as E2EWindowLifetimeFrame;
    });
    expect(lines.map((frame) => frame.event)).toEqual([
      "armed",
      "node-exit",
      "app-quit",
    ]);
    expect(lines.every((frame) => frame.pid === process.pid)).toBe(true);
    expect(electron.app.getPath).not.toHaveBeenCalled();
  });
});
