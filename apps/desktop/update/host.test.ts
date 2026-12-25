import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { InstalledUpdaterPorts } from "../../../src/modules/release/contract/updater";
import { BridgeError } from "../bridge/errors";
import { UpdateDriver } from "../bridge/update";
import type { Outcome } from "../bridge/wire";
import { initial } from "../renderer/snapshot";
import { createUpdateIntents } from "../renderer/updates/intents";
import { TaskMutationGate } from "../task/gate";
import type { InstalledUpdateRuntimeOptions } from "./runtime";
import {
  InstalledUpdateCommandSchema,
  type InstalledUpdateView,
  type NormalQuitUpdateRequest,
  type NormalQuitUpdateReceipt,
} from "../../../src/modules/release/contract/installed";
import { guidedSettingsFixture } from "../../../tests/fixtures/guided-onboarding";
import {
  createInstalledUpdateHost,
  type InstalledUpdateHostPorts,
  type InstalledUpdateOwner,
} from "./host";
import {
  openAdmission,
  openAuthority,
  ScriptedReservation,
} from "../../../tests/support/desktop-admission";
import { askedCheckRunning, startCodexRecheck } from "../host/recheck";

// Composition with scripted runtime/browser ports. No helper, installed image,
// real provider or production profile is exercised here; the cases about the
// save wait take a real promotion lease in a temporary directory.
const hosts: ReturnType<typeof createInstalledUpdateHost>[] = [];
const roots: string[] = [];
afterEach(async () => {
  for (const host of hosts.splice(0)) host.stopTimer();
  vi.useRealTimers();
  for (const root of roots.splice(0)) {
    await fs.rm(root, { recursive: true, force: true });
  }
});
function fixture(
  view: InstalledUpdateView = {
    phase: "unavailable",
    code: "UPDATE_NOT_INSTALLED",
  },
  hostCheck: () => boolean = () => false,
) {
  vi.useFakeTimers();
  const admission = openAdmission({
    chatGptReadonlyTask: () => false,
    directChatStart: () => false,
    workspaceEdit: () => false,
    codexAgent: () => false,
    hostCheck,
    connectorStart: () => false,
    engineRestart: () => false,
    engineDown: () => false,
  });
  const transition = new ScriptedReservation();
  const tasks = new TaskMutationGate();
  const connection = {
    stop: vi.fn(
      async (_kind: string, _deadlineAt?: number): Promise<object> => {
        throw new Error("Unexpected scripted drain");
      },
    ),
    resume: vi.fn(async (_signal: object): Promise<object> => {
      throw new Error("Unexpected scripted resume");
    }),
  };
  const updater = {
    snapshot: () => view,
    initialize: vi.fn(async () => {}),
    scheduledCheck: vi.fn(async () => {}),
    close: vi.fn(async () => {}),
    manualCheck: vi.fn(async () => {}),
    applyOnNormalQuit: vi.fn(
      async (
        _request: NormalQuitUpdateRequest,
      ): Promise<NormalQuitUpdateReceipt> => ({
        status: "skipped",
        code: "UPDATE_NOT_INSTALLED",
      }),
    ),
  };
  let captured!: InstalledUpdateRuntimeOptions;
  const ports: InstalledUpdateHostPorts = {
    buildEnvironment: "preview",
    sidecarOnly: false,
    directory: "/scripted/resources",
    build: { buildId: "scripted-build" } as InstalledUpdateHostPorts["build"],
    goCoreArtifact: null,
    desktopGoCore: () => null,
    physicalFiles: fs,
    idleCheckMs: 1000,
    createRuntime: vi.fn(async (options) => {
      captured = options;
      return updater as unknown as InstalledUpdateOwner;
    }),
    createHelperLifetime: () =>
      ({}) as ReturnType<InstalledUpdateHostPorts["createHelperLifetime"]>,
    operations: () => ({ record: vi.fn() }),
    userData: () => "/scripted/state",
    quit: vi.fn(),
    publish: vi.fn(),
    configurationChanged: vi.fn(),
    admission,
    configuration: () => ({
      snapshot: () => ({
        status: "ready" as const,
        settings: guidedSettingsFixture(),
      }),
    }),
    authority: openAuthority(transition),
    taskMutations: () => tasks,
    connection: () => connection as never,
    stopsAnswered: vi.fn(() => true),
    routes: () => [],
    saved: async () => true,
    launchRoot: () => "/scripted/launch",
    drained: (work) => work(),
    stage: vi.fn(),
    applyLayout: vi.fn(),
  };
  const host = createInstalledUpdateHost(ports);
  hosts.push(host);
  return {
    host,
    ports,
    admission,
    transition,
    tasks,
    connection,
    updater,
    runtime: () => captured,
  };
}

describe("installed update host", () => {
  it.each(["dev", "owner-preview"])(
    "%s never observes installed runtime inputs",
    async (buildEnvironment) => {
      const ports = new Proxy(
        { buildEnvironment },
        {
          get(target, key) {
            if (key === "buildEnvironment") return target.buildEnvironment;
            throw new Error(`Unexpected installed input: ${String(key)}`);
          },
        },
      ) as InstalledUpdateHostPorts;
      const host = createInstalledUpdateHost(ports);
      await host.initialize();
      expect(host.updater).toBeNull();
      expect(host.view).toEqual({
        phase: "unavailable",
        code: "UPDATE_NOT_INSTALLED",
      });
    },
  );

  it("joins repeated initialization without creating another runtime or timer", async () => {
    const f = fixture();
    const first = f.host.initialize();
    expect(f.host.initialize()).toBe(first);
    await first;
    expect(f.ports.createRuntime).toHaveBeenCalledOnce();
    expect(f.updater.initialize).toHaveBeenCalledOnce();
    expect(f.updater.scheduledCheck).toHaveBeenCalledOnce();
    expect(vi.getTimerCount()).toBe(1);
    f.host.stopTimer();
    expect(vi.getTimerCount()).toBe(0);
  });

  it("joins a runtime created after Quit without initializing or checking it", async () => {
    const f = fixture();
    let resolve!: (value: InstalledUpdateOwner) => void;
    const creation = new Promise<InstalledUpdateOwner>((finish) => {
      resolve = finish;
    });
    vi.mocked(f.ports.createRuntime).mockImplementation(() => creation);
    const initialization = f.host.initialize();
    f.admission.beginQuit();
    let closed = false;
    const closing = f.host.close().then(() => {
      closed = true;
    });
    await Promise.resolve();
    expect(closed).toBe(false);
    resolve(f.updater as unknown as InstalledUpdateOwner);
    await initialization;
    await closing;
    expect(closed).toBe(true);
    expect(f.updater.initialize).not.toHaveBeenCalled();
    expect(f.updater.scheduledCheck).not.toHaveBeenCalled();
    expect(f.updater.close).toHaveBeenCalledTimes(2);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("routes a current command but fences later commands after Quit", async () => {
    const f = fixture();
    await f.host.initialize();
    await f.host.command({ kind: "check" });
    expect(f.updater.manualCheck).toHaveBeenCalledOnce();
    f.admission.beginQuit();
    await f.host.command({ kind: "check" });
    expect(f.updater.manualCheck).toHaveBeenCalledOnce();
  });

  // The window still shows the ready package it was last given.
  it("settles a restart after a lost core as refused, not applied", async () => {
    const state = {
      initializing: false,
      view: {
        phase: "ready",
        version: "2.0.0",
        deferred: false,
      },
      quit: { status: "idle" },
      handoffSafe: true,
      pending: 0,
      lost: false,
    };
    const reply = (value: object) =>
      ({
        requestId: "request",
        context: { profileId: "profile", backendGeneration: "1" },
        ...value,
      }) as unknown as Outcome;
    let lose!: () => void;
    let published = false;
    const driver = new UpdateDriver(
      {
        request: async (method) => {
          if (method !== "release.update.next")
            return reply({ status: "ok", data: state });
          if (!published) {
            published = true;
            const effect = { effect: "1", kind: "publish", view: state.view };
            return reply({ status: "ok", data: { effect } });
          }
          return new Promise<Outcome>((resolve) => {
            lose = () =>
              resolve(
                reply({ status: "unavailable", code: "update_unavailable" }),
              );
          });
        },
      },
      {
        publish: (view: InstalledUpdateView) => f.runtime().publish(view),
        cancelPending: () => {},
      } as unknown as InstalledUpdaterPorts,
    );
    const f = fixture();
    let captured!: InstalledUpdateRuntimeOptions;
    vi.mocked(f.ports.createRuntime).mockImplementation(async (options) => {
      captured = options;
      return driver;
    });
    f.runtime = () => captured;
    await f.host.initialize();
    await vi.waitFor(() =>
      expect(f.host.view).toMatchObject({ phase: "ready" }),
    );
    const stale = f.host.view;
    lose();
    await vi.waitFor(() =>
      expect(f.host.view).toMatchObject({ phase: "unavailable" }),
    );
    const intents = createUpdateIntents({
      api: {
        installedUpdate: (command: unknown) => f.host.command(command),
      } as never,
      snapshot: () => ({
        ...initial,
        status: "current",
        environment: "preview",
        runtime: "ready",
        buildId: "3".repeat(64),
        update: stale,
      }),
      dispatch: async (_key, _payload, run) => run(),
      adopt: () => {},
      revision: () => 0,
    });
    await expect(
      intents.update("restart-confirmed", "2.0.0"),
    ).resolves.toStrictEqual({
      id: "update",
      state: "refused",
      code: "UPDATE_RESTART_REQUIRED",
    });
    expect(driver.ownerHandoffSafe()).toBe(true);
  });

  // The core was lost while a notice was being written: that stays shown, and
  // the offer beside it would settle a command as applied.
  it("answers a command that a lost core cannot take with the way out", async () => {
    const choices = {
      automaticUpdatePreference: {
        status: "unknown",
        enabled: false,
        code: "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
      },
      installOnQuitPreference: {
        status: "confirmed",
        enabled: false,
        scope: "install-on-normal-quit",
      },
    } as const;
    const kept: InstalledUpdateView = {
      phase: "available",
      version: "2.0.0",
      deferred: false,
      notice: {
        key: "unconfirmed",
        seen: false,
        blockedBy: "UPDATE_NOTICE_OUTCOME_UNKNOWN",
      },
      ...choices,
    };
    const f = fixture(kept);
    const lost = async () => {
      throw new BridgeError("refused", "UPDATE_RESTART_REQUIRED");
    };
    const refused = async () => ({
      status: "refused",
      code: "UPDATE_RESTART_REQUIRED",
    });
    Object.assign(f.updater, {
      manualCheck: lost,
      download: lost,
      skip: lost,
      later: lost,
      restart: lost,
      restartConfirmed: lost,
      acknowledgeNotice: lost,
      setAutomaticUpdatePreference: refused,
      setInstallOnQuitPreference: refused,
    });
    await f.host.initialize();
    for (const command of [
      { kind: "check" },
      { kind: "download" },
      { kind: "skip" },
      { kind: "later" },
      { kind: "restart" },
      { kind: "restart-confirmed", version: "2.0.0" },
      { kind: "notice-seen", noticeKey: "unconfirmed" },
      { kind: "set-automatic-update-preference", enabled: true },
      { kind: "set-install-on-quit-preference", enabled: true },
    ])
      expect(await f.host.command(command), command.kind).toStrictEqual({
        phase: "unavailable",
        code: "UPDATE_RESTART_REQUIRED",
        ...choices,
      });
    expect(f.host.view).toEqual(kept);
  });

  it("gives the runtime the core that started, once", async () => {
    const f = fixture();
    const updates = { request: vi.fn() };
    const desktopGoCore = vi.fn(() => ({ updates }));
    (f.ports as { desktopGoCore: unknown }).desktopGoCore = desktopGoCore;
    await f.host.initialize();
    await f.host.command({ kind: "check" });
    expect(f.runtime().updateCore).toBe(updates);
    expect(desktopGoCore).toHaveBeenCalledOnce();
  });

  describe("over a replaced engine", () => {
    // The first lifetime gives `next`, or says that it left something open.
    function succeeding(next: object | null) {
      const f = fixture();
      const updates = { request: vi.fn() };
      (f.ports as { desktopGoCore: unknown }).desktopGoCore = () => ({
        updates,
      });
      const successor = vi.fn((_core: unknown) => next);
      Object.assign(f.updater, { successor });
      return { ...f, updates, successor };
    }
    const lifetime = () => ({
      snapshot: () => ({ phase: "idle", checkedAt: null }),
      initialize: vi.fn(async () => {}),
      scheduledCheck: vi.fn(async () => {}),
      manualCheck: vi.fn(async () => {}),
      close: vi.fn(async () => {}),
    });

    it("begins the next lifetime once, for every later caller", async () => {
      const next = lifetime();
      const f = succeeding(next);
      await f.host.initialize();
      await f.host.engineReplaced();
      expect(f.successor).toHaveBeenCalledExactlyOnceWith(f.updates);
      expect(f.ports.createRuntime).toHaveBeenCalledOnce();
      expect(next.initialize).toHaveBeenCalledOnce();
      expect(f.host.updater).toBe(next);
      expect(f.host.view).toEqual({ phase: "idle", checkedAt: null });
      await f.host.command({ kind: "check" });
      expect(next.manualCheck).toHaveBeenCalledOnce();
      f.updater.scheduledCheck.mockClear();
      await vi.advanceTimersByTimeAsync(1000);
      expect(vi.getTimerCount()).toBe(1);
      expect(next.scheduledCheck).toHaveBeenCalledOnce();
      await f.host.close();
      expect(next.close).toHaveBeenCalled();
      expect(f.updater.scheduledCheck).not.toHaveBeenCalled();
      expect(f.updater.manualCheck).not.toHaveBeenCalled();
    });

    it("keeps the lost lifetime where it left something open", async () => {
      const f = succeeding(null);
      await f.host.initialize();
      const view = f.host.view;
      await f.host.engineReplaced();
      expect(f.successor).toHaveBeenCalledOnce();
      expect(f.host.updater).toBe(f.updater);
      expect(f.host.view).toBe(view);
      expect(f.updater.initialize).toHaveBeenCalledOnce();
    });

    it("waits for the first lifetime, and begins none before it", async () => {
      const next = lifetime();
      const f = succeeding(next);
      await f.host.engineReplaced();
      expect(f.successor).not.toHaveBeenCalled();
      let begun!: () => void;
      f.updater.initialize.mockImplementation(
        () => new Promise<void>((resolve) => (begun = resolve)),
      );
      const initialization = f.host.initialize();
      const replaced = f.host.engineReplaced();
      await vi.advanceTimersByTimeAsync(0);
      expect(f.successor).not.toHaveBeenCalled();
      begun();
      await initialization;
      await replaced;
      expect(f.host.updater).toBe(next);
    });

    it("begins none under a Quit", async () => {
      const f = succeeding(lifetime());
      await f.host.initialize();
      f.admission.beginQuit();
      await f.host.engineReplaced();
      expect(f.successor).not.toHaveBeenCalled();
    });

    it("joins one that begins as the app quits", async () => {
      const next = lifetime();
      const f = succeeding(next);
      await f.host.initialize();
      let begun!: () => void;
      next.initialize.mockImplementation(
        () => new Promise<void>((resolve) => (begun = resolve)),
      );
      const replaced = f.host.engineReplaced();
      await vi.advanceTimersByTimeAsync(0);
      f.admission.beginQuit();
      let closed = false;
      const closing = f.host.close().then(() => {
        closed = true;
      });
      await vi.advanceTimersByTimeAsync(0);
      expect(next.close).toHaveBeenCalledOnce();
      expect(closed).toBe(false);
      begun();
      await replaced;
      await closing;
      expect(next.scheduledCheck).not.toHaveBeenCalled();
    });
  });

  it("names no core to the runtime where none started", async () => {
    const f = fixture();
    await f.host.initialize();
    expect(f.runtime()).not.toHaveProperty("updateCore");
  });

  // Go publishes the mark beside its reply, and the renderer reads the reply.
  it("answers a seen notice with the owner's view, not the last published", async () => {
    const offered = { phase: "available", version: "2", deferred: false };
    const marked = (seen: boolean) =>
      ({
        ...offered,
        notice: { key: "version:2", seen, blockedBy: null },
      }) as unknown as InstalledUpdateView;
    let view = marked(false);
    const f = fixture();
    Object.assign(f.updater, {
      snapshot: () => view,
      acknowledgeNotice: vi.fn(async () => {
        view = marked(true);
      }),
    });
    await f.host.initialize();
    f.runtime().publish(marked(false));
    await expect(
      f.host.command({ kind: "notice-seen", noticeKey: "version:2" }),
    ).resolves.toStrictEqual(marked(true));
  });

  it("offers each published view to the attention port", async () => {
    const f = fixture();
    const attention = vi.fn();
    (f.ports as { attention?: unknown }).attention = attention;
    await f.host.initialize();
    const view = { phase: "available", version: "2", deferred: false };
    f.runtime().publish(view as unknown as InstalledUpdateView);
    expect(attention).toHaveBeenCalledWith(view);
  });

  describe("explicit Check for Updates", () => {
    const idle = {
      phase: "idle",
      checkedAt: 1,
    } as unknown as InstalledUpdateView;
    const failed = {
      phase: "failed",
      code: "UPDATE_CHECK_FAILED",
      recoveryRequired: false,
    } as unknown as InstalledUpdateView;
    it.each([idle, failed])("runs one manual check when %#", async (view) => {
      const f = fixture();
      await f.host.initialize();
      f.runtime().publish(view);
      const first = f.host.requestCheck();
      expect(f.host.requestCheck()).toBe(first);
      await first;
      expect(f.updater.manualCheck).toHaveBeenCalledOnce();
    });
    it.each(["checking", "downloading", "ready", "applying", "available"])(
      "does not check while %s",
      async (phase) => {
        const f = fixture();
        await f.host.initialize();
        f.runtime().publish({
          phase,
          version: "1",
        } as unknown as InstalledUpdateView);
        await f.host.requestCheck();
        expect(f.updater.manualCheck).not.toHaveBeenCalled();
      },
    );
    it("does not check after Quit begins", async () => {
      const f = fixture();
      await f.host.initialize();
      f.runtime().publish(idle);
      f.admission.beginQuit();
      await f.host.requestCheck();
      expect(f.updater.manualCheck).not.toHaveBeenCalled();
    });
  });

  it.each(["rollback", "recover"])(
    "refuses retired %s without changing retained state",
    async (kind) => {
      const retained = Object.freeze({
        phase: "failed" as const,
        code: "UPDATE_HANDOFF_UNKNOWN",
        recoveryRequired: true,
      });
      const f = fixture(retained);
      await f.host.initialize();
      for (const value of [{ kind }, { kind, staleField: true }]) {
        expect(InstalledUpdateCommandSchema.safeParse(value).success).toBe(
          false,
        );
        expect(await f.host.command(value)).toEqual({
          phase: "unavailable",
          code: "UPDATE_FORWARD_ONLY",
        });
        expect(f.host.view).toBe(retained);
      }
      expect(f.updater.manualCheck).not.toHaveBeenCalled();
    },
  );

  it("borrows Quit admission only inside its original preparation and keeps Quit closed after release", async () => {
    const f = fixture();
    const browser = vi.fn(async () => ({
      ok: false as const,
      code: "UPDATE_BROWSER_BUSY",
    }));
    const host = createInstalledUpdateHost({
      ...f.ports,
      routes: () => [
        { acquireUpdateIdle: browser, acquireUpdateClose: browser },
      ],
    });
    hosts.push(host);
    await host.initialize();
    f.admission.beginQuit();
    const original = {
      kind: "ordinary-quit" as const,
      deadlineAt: Date.now() + 1000,
      relaunch: false as const,
      requestQuit: false as const,
    };
    expect(
      await f.runtime().acquireAdmission(async () => true, original),
    ).toEqual({ ok: false, code: "UPDATE_WORK_PENDING" });
    f.updater.applyOnNormalQuit.mockImplementation(async (request) => {
      expect(request.deadlineAt).toBe(original.deadlineAt);
      const result = await f
        .runtime()
        .acquireAdmission(async () => true, original);
      expect(result).toEqual({ ok: false, code: "UPDATE_BROWSER_BUSY" });
      return { status: "skipped", code: "UPDATE_BROWSER_BUSY" };
    });
    await expect(
      host.quitPreparation.prepare({
        deadlineAt: original.deadlineAt,
        canStartEffect: () => true,
      }),
    ).resolves.toEqual({ status: "skipped", code: "UPDATE_BROWSER_BUSY" });
    expect(f.admission.quitInProgress).toBe(true);
    expect(f.admission.installedUpdateAdmission).toBe(false);
    expect(f.admission.acquire("chatgpt-task")).toBeNull();
    expect(
      await f.runtime().acquireAdmission(async () => true, original),
    ).toEqual({ ok: false, code: "UPDATE_WORK_PENDING" });
    expect(browser).toHaveBeenCalledOnce();
  });

  it.each(["UPDATE_BROWSER_BUSY", "UPDATE_BROWSER_RELEASE_UNCONFIRMED"])(
    "preserves release certainty for %s",
    async (code) => {
      const f = fixture();
      const browser = vi.fn(async () => ({ ok: false as const, code }));
      const route = { acquireUpdateIdle: browser, acquireUpdateClose: browser };
      // A single scripted browser refusal prevents all promotion/native effects.
      const host = createInstalledUpdateHost({
        ...f.ports,
        routes: () => [route],
      });
      hosts.push(host);
      await host.initialize();
      const result = await f.runtime().acquireAdmission(async () => true);
      expect(result).toEqual({ ok: false, code });
      const unknown = code === "UPDATE_BROWSER_RELEASE_UNCONFIRMED";
      expect(f.admission.installedUpdateAdmission).toBe(unknown);
      expect(f.transition.current() !== null).toBe(unknown);
      const claim = f.tasks.tryEnter();
      expect(claim === null).toBe(unknown);
      claim?.release();
      expect(f.connection.stop).not.toHaveBeenCalled();
      if (unknown) {
        expect(await f.runtime().acquireAdmission(async () => true)).toEqual({
          ok: false,
          code: "UPDATE_WORK_PENDING",
        });
        expect(browser).toHaveBeenCalledOnce();
      }
    },
  );

  // Admission up to the wait for the task owner's saves; what follows it is
  // stopped at its first port.
  async function atTheSaveWait(saved: InstalledUpdateHostPorts["saved"]) {
    const root = await fs.realpath(
      await fs.mkdtemp(path.join(os.tmpdir(), "farol-update-host-")),
    );
    roots.push(root);
    const f = fixture();
    // The lease takes real time; the fixture installs a fake clock.
    vi.useRealTimers();
    const reached = vi.fn(() => {
      throw new Error("STOP_AFTER_THE_SAVES");
    });
    const host = createInstalledUpdateHost({
      ...f.ports,
      userData: () => root,
      saved,
      launchRoot: reached,
    });
    hosts.push(host);
    await host.initialize();
    return {
      reached,
      admit: () => f.runtime().acquireAdmission(async () => true),
    };
  }

  it("waits for the task owner's saves before it goes on", async () => {
    let finish!: () => void;
    const ended = new Promise<void>((resolve) => {
      finish = resolve;
    });
    const saved = vi.fn(async () => {
      await ended;
      return true;
    });
    const h = await atTheSaveWait(saved);
    const admitting = h.admit();
    await vi.waitFor(() => expect(saved).toHaveBeenCalled());
    expect(h.reached).not.toHaveBeenCalled();
    finish();
    await admitting;
    expect(h.reached).toHaveBeenCalled();
  });

  it("closes and disturbs nothing while Go has work under way", async () => {
    const f = fixture();
    const order: string[] = [];
    vi.spyOn(f.admission, "settled").mockImplementation(async () => {
      order.push("settled");
    });
    vi.spyOn(f.admission, "told").mockImplementation(async () => {
      order.push("told");
      return true;
    });
    const enters = vi.spyOn(f.admission, "enterUpdate");
    const claims = vi.spyOn(f.tasks, "tryEnter");
    vi.spyOn(f.ports.authority, "hold").mockImplementation(async (kind) => {
      order.push(kind);
      return { held: false, status: "refused", code: "UPDATE_WORK_PENDING" };
    });
    const host = createInstalledUpdateHost(f.ports);
    hosts.push(host);
    await host.initialize();
    vi.mocked(f.ports.applyLayout).mockClear();
    await expect(
      f.runtime().acquireAdmission(async () => true),
    ).resolves.toEqual({ ok: false, code: "UPDATE_WORK_PENDING" });
    // What ended here, and whether the app quits, is told before Go is asked.
    expect(order).toEqual(["settled", "told", "update"]);
    expect(enters).not.toHaveBeenCalled();
    expect(claims).not.toHaveBeenCalled();
    expect(f.ports.applyLayout).not.toHaveBeenCalled();
  });

  it.each([
    ["a settings request began", "UPDATE_WORK_PENDING"],
    ["a task change began", "UPDATE_WORK_PENDING"],
    ["Quit began", "UPDATE_WORK_PENDING"],
    ["the settings became unreadable", "UPDATE_STATE_UNREADABLE"],
  ])("gives the hold back where %s while Go was asked", async (what, code) => {
    const f = fixture();
    const release = vi.fn(async () => undefined);
    let readable = true;
    const configuration = f.ports.configuration;
    const host = createInstalledUpdateHost({
      ...f.ports,
      configuration: () => (readable ? configuration() : null),
    });
    hosts.push(host);
    vi.spyOn(f.ports.authority, "hold").mockImplementation(async () => {
      if (what.startsWith("a settings"))
        void f.admission.withConfigurationRequest(
          () => new Promise<never>(() => undefined),
        );
      if (what.startsWith("a task")) f.tasks.tryEnter();
      if (what.startsWith("Quit")) f.admission.beginQuit();
      if (what.startsWith("the settings")) readable = false;
      return { held: true, release };
    });
    const enters = vi.spyOn(f.admission, "enterUpdate");
    await host.initialize();
    await expect(
      f.runtime().acquireAdmission(async () => true),
    ).resolves.toEqual({ ok: false, code });
    expect(release).toHaveBeenCalledOnce();
    expect(enters).not.toHaveBeenCalled();
  });

  it.each(["hold", "told"] as const)(
    "gives everything back where the question of %s is lost",
    async (lost) => {
      const f = fixture();
      const release = vi.fn(async () => undefined);
      vi.spyOn(f.ports.authority, "hold").mockImplementation(async () => {
        if (lost === "hold") throw new Error("lost");
        return { held: true, release };
      });
      // Go hears of the desktop before it is asked, and as the desktop closed.
      if (lost === "told")
        vi.spyOn(f.admission, "told")
          .mockResolvedValueOnce(true)
          .mockRejectedValueOnce(new Error("lost"));
      const host = createInstalledUpdateHost(f.ports);
      hosts.push(host);
      await host.initialize();
      // An update may be asked for again: nothing was started under it.
      await expect(
        f.runtime().acquireAdmission(async () => true),
      ).resolves.toEqual({ ok: false, code: "UPDATE_WORK_PENDING" });
      expect(f.admission.installedUpdateAdmission).toBe(false);
      expect(release).toHaveBeenCalledTimes(lost === "told" ? 1 : 0);
      const claim = f.tasks.tryEnter();
      expect(claim).not.toBeNull();
      claim!.release();
    },
  );

  it("asks for no hold where Go did not hear of the desktop", async () => {
    const f = fixture();
    vi.spyOn(f.admission, "told").mockResolvedValue(false);
    const hold = vi.spyOn(f.ports.authority, "hold");
    const host = createInstalledUpdateHost(f.ports);
    hosts.push(host);
    await host.initialize();
    await expect(
      f.runtime().acquireAdmission(async () => true),
    ).resolves.toEqual({ ok: false, code: "UPDATE_WORK_PENDING" });
    expect(hold).not.toHaveBeenCalled();
    expect(f.admission.installedUpdateAdmission).toBe(false);
  });

  // Go refuses an open desktop over a running command. The earlier version is
  // given back over one, so the desktop closes and says so first.
  it.each([
    ["refused", "UPDATE_WORK_PENDING"],
    ["unreadable settings", "UPDATE_STATE_UNREADABLE"],
  ])(
    "closes before it asks for a restore, and opens again: %s",
    async (what, code) => {
      const f = fixture();
      const order: string[] = [];
      let readable = true;
      const release = vi.fn(async () => undefined);
      vi.spyOn(f.admission, "told").mockImplementation(async () => {
        order.push(`told:${f.admission.installedUpdateAdmission}`);
        return true;
      });
      vi.spyOn(f.ports.authority, "hold").mockImplementation(async () => {
        order.push(`hold:${f.admission.installedUpdateAdmission}`);
        if (what === "refused")
          return {
            held: false,
            status: "refused",
            code: "UPDATE_WORK_PENDING",
          };
        readable = false;
        return { held: true, release };
      });
      const configuration = f.ports.configuration;
      const host = createInstalledUpdateHost({
        ...f.ports,
        configuration: () => (readable ? configuration() : null),
      });
      hosts.push(host);
      await host.initialize();
      await expect(
        f
          .runtime()
          .acquireAdmission(async () => true, undefined, undefined, true),
      ).resolves.toEqual({ ok: false, code });
      expect(order).toEqual(["told:true", "hold:true"]);
      expect(release).toHaveBeenCalledTimes(what === "refused" ? 0 : 1);
      expect(f.admission.installedUpdateAdmission).toBe(false);
      const claim = f.tasks.tryEnter();
      expect(claim).not.toBeNull();
      claim!.release();
    },
  );

  it("holds the update when a save cannot be shown to be kept", async () => {
    const h = await atTheSaveWait(async () => false);
    await expect(h.admit()).resolves.toEqual({
      ok: false,
      code: "UPDATE_WORK_PENDING",
    });
    expect(h.reached).not.toHaveBeenCalled();
  });

  // Go stops the connector for the update and gives it back where it is called
  // off; the promotion lease and the empty launch root are real.
  describe("the connector of an update", () => {
    async function admitted(
      stopped: object,
      resumed: object = { status: "done", answer: { outcome: "started" } },
      quit?: { deadlineAt: number },
      hostCheck?: () => boolean,
      restoring?: true,
    ) {
      const root = await fs.realpath(
        await fs.mkdtemp(path.join(os.tmpdir(), "farol-update-host-")),
      );
      roots.push(root);
      const f = fixture(undefined, hostCheck);
      vi.useRealTimers();
      const order: string[] = [];
      f.connection.stop.mockImplementation(async (kind) => {
        order.push(`stop:${kind}:${f.transition.current() !== null}`);
        return stopped;
      });
      f.connection.resume.mockImplementation(async () => {
        order.push(
          `resume:${f.transition.current() !== null}:${f.admission.installedUpdateAdmission}`,
        );
        return resumed;
      });
      const host = createInstalledUpdateHost({
        ...f.ports,
        userData: () => root,
        launchRoot: () => path.join(root, "launch"),
        drained: async (work) => {
          order.push("fence");
          try {
            return await work();
          } finally {
            order.push("unfence");
          }
        },
      });
      hosts.push(host);
      await host.initialize();
      const acquire = () =>
        f.runtime().acquireAdmission(
          async () => true,
          quit && {
            kind: "ordinary-quit",
            deadlineAt: quit.deadlineAt,
            relaunch: false,
            requestQuit: false,
          },
          undefined,
          restoring,
        );
      return { ...f, host, order, acquire };
    }
    const done = { status: "done", answer: { drain: "drain-1" } };

    it("is stopped once under the hold and the fence, and started by nobody", async () => {
      const h = await admitted(done);
      expect(await h.acquire()).toMatchObject({ ok: true });
      expect(h.order).toEqual(["fence", "stop:update:true", "unfence"]);
      expect(h.connection.stop).toHaveBeenCalledExactlyOnceWith(
        "update",
        undefined,
      );
      expect(h.transition.current()).not.toBeNull();
    });

    it.each(["some", "unknown"] as const)(
      "is not stopped while a handed-off task is %s under the hold",
      async (handedOff) => {
        const h = await admitted(done);
        const release = vi.fn(async () => undefined);
        vi.spyOn(h.ports.authority, "hold").mockResolvedValue({
          held: true,
          release,
          handedOff,
        });
        expect(await h.acquire()).toEqual({
          ok: false,
          code: "UPDATE_TASK_ROUTE_NEEDS_DRAIN",
        });
        expect(h.order).toEqual([]);
        expect(release).toHaveBeenCalledOnce();
        expect(h.admission.installedUpdateAdmission).toBe(false);
      },
    );

    it("is stopped for a restore as for an update", async () => {
      const h = await admitted(done, undefined, undefined, undefined, true);
      const result = await h.acquire();
      if (!result.ok) throw new Error(result.code);
      expect(h.order).toEqual(["fence", "stop:update:true", "unfence"]);
      expect(h.admission.installedUpdateAdmission).toBe(true);
      await result.release();
      expect(h.order.at(-1)).toBe("resume:false:false");
    });

    // Go answers so where a command that Quit ends is not confirmed to be over.
    it("puts the update of a Quit off where its stop is not confirmed", async () => {
      const deadlineAt = Date.now() + 60_000;
      const h = await admitted(
        {
          status: "unknown",
          code: "CONNECTOR_STOP_UNCONFIRMED",
          answer: { drain: "drain-1" },
        },
        undefined,
        { deadlineAt },
      );
      h.admission.beginQuit();
      const admissions: unknown[] = [];
      h.updater.applyOnNormalQuit.mockImplementation(async () => {
        admissions.push(await h.acquire());
        return { status: "skipped", code: "UPDATE_NOT_INSTALLED" };
      });
      await h.host.quitPreparation.prepare({
        deadlineAt,
        canStartEffect: () => true,
      });
      expect(admissions).toEqual([
        { ok: false, code: "UPDATE_WORK_DRAIN_UNCONFIRMED" },
      ]);
      expect(h.connection.resume).not.toHaveBeenCalled();
      expect(h.transition.current()).toBeNull();
    });

    it("is given back where a task was handed off before it stopped", async () => {
      const h = await admitted({
        status: "done",
        answer: { drain: "drain-1", handedOff: "some" },
      });
      expect(await h.acquire()).toEqual({
        ok: false,
        code: "UPDATE_TASK_ROUTE_NEEDS_DRAIN",
      });
      expect(h.order.at(-1)).toBe("resume:false:false");
      expect(h.connection.resume).toHaveBeenCalledOnce();
    });

    it("stops for the update where Go says that none is unfinished", async () => {
      const h = await admitted({
        status: "done",
        answer: { drain: "drain-1", handedOff: "none" },
      });
      vi.spyOn(h.ports.authority, "hold").mockResolvedValue({
        held: true,
        release: async () => undefined,
        handedOff: "none",
      });
      expect(await h.acquire()).toMatchObject({ ok: true });
    });

    it("is given back once, for the drain Go named, after everything is released", async () => {
      const h = await admitted(done);
      const result = await h.acquire();
      if (!result.ok) throw new Error(result.code);
      await Promise.all([result.release(), result.release()]);
      expect(h.order.at(-1)).toBe("resume:false:false");
      expect(h.connection.resume).toHaveBeenCalledExactlyOnceWith({
        kind: "calledoff",
        drain: "drain-1",
      });
      expect(h.ports.stage).toHaveBeenCalledExactlyOnceWith(
        "update-abort-connector-resumed",
      );
      expect(h.ports.configurationChanged).toHaveBeenCalledOnce();
    });

    it.each([
      [{ status: "done", answer: { outcome: "start-refused" } }, "refused"],
      [{ status: "refused", code: "SETTINGS_INPUT_INVALID" }, "refused"],
      [{ status: "unknown" }, "failed"],
    ])("says of a call-off answered %j that it %s", async (answer, word) => {
      const h = await admitted(done, answer);
      const result = await h.acquire();
      if (!result.ok) throw new Error(result.code);
      await result.release();
      expect(h.ports.stage).toHaveBeenCalledExactlyOnceWith(
        `update-abort-connector-resume-${word}`,
      );
      expect(h.connection.resume).toHaveBeenCalledOnce();
    });

    it("stays stopped while a Stop of the owner has no done answer", async () => {
      const h = await admitted(done);
      vi.mocked(h.ports.stopsAnswered).mockReturnValue(false);
      const result = await h.acquire();
      if (!result.ok) throw new Error(result.code);
      await result.release();
      expect(h.connection.resume).not.toHaveBeenCalled();
      expect(h.ports.stage).toHaveBeenCalledExactlyOnceWith(
        "update-abort-connector-resume-refused",
      );
    });

    // Go keeps the drain of a desktop that it still takes as closed.
    const closed = { status: "refused", code: "AUTHORITY_CHANGE_IN_PROGRESS" };
    it("is asked for once more where Go still took the desktop as closed", async () => {
      const h = await admitted(done);
      h.connection.resume.mockResolvedValueOnce(closed);
      const result = await h.acquire();
      if (!result.ok) throw new Error(result.code);
      const told = vi.spyOn(h.admission, "told");
      await result.release();
      // The release itself, and once more before the second ask.
      expect(told.mock.calls.length).toBeGreaterThanOrEqual(2);
      expect(h.connection.resume.mock.calls).toEqual([
        [{ kind: "calledoff", drain: "drain-1" }],
        [{ kind: "calledoff", drain: "drain-1" }],
      ]);
      expect(h.ports.stage).toHaveBeenCalledExactlyOnceWith(
        "update-abort-connector-resumed",
      );
    });

    it("reports a refusal that stays, asked twice at most", async () => {
      const h = await admitted(done, closed);
      const result = await h.acquire();
      if (!result.ok) throw new Error(result.code);
      await result.release();
      expect(h.connection.resume).toHaveBeenCalledTimes(2);
      expect(h.ports.stage).toHaveBeenCalledExactlyOnceWith(
        "update-abort-connector-resume-refused",
      );
    });

    it("waits for Go to hold that the desktop is open before it asks", async () => {
      const h = await admitted(done);
      const result = await h.acquire();
      if (!result.ok) throw new Error(result.code);
      vi.spyOn(h.admission, "told").mockResolvedValueOnce(false);
      const asked: boolean[] = [];
      const told = vi.mocked(h.admission.told);
      h.connection.resume.mockImplementation(async () => {
        asked.push(told.mock.calls.length > 1);
        return { status: "done", answer: { outcome: "started" } };
      });
      await result.release();
      expect(asked).toEqual([true]);
    });

    it("says nothing where the connector did not run before", async () => {
      const h = await admitted(done, {
        status: "done",
        answer: { outcome: "skipped" },
      });
      const result = await h.acquire();
      if (!result.ok) throw new Error(result.code);
      await result.release();
      expect(h.ports.stage).not.toHaveBeenCalled();
    });

    it.each([
      { status: "refused", code: "CONNECTOR_STOP_UNCONFIRMED" },
      { status: "unknown" },
      { status: "done", answer: {} },
    ])("holds the update back after a stop answered %j", async (stopped) => {
      const h = await admitted(stopped);
      expect(await h.acquire()).toEqual({
        ok: false,
        code: "UPDATE_WORK_DRAIN_UNCONFIRMED",
      });
      expect(h.connection.stop).toHaveBeenCalledOnce();
      expect(h.connection.resume).not.toHaveBeenCalled();
      expect(h.transition.current()).toBeNull();
      expect(h.admission.installedUpdateAdmission).toBe(false);
    });

    it("starts nothing again once the app quits", async () => {
      const h = await admitted(done);
      const result = await h.acquire();
      if (!result.ok) throw new Error(result.code);
      h.admission.beginQuit();
      await result.release();
      expect(h.connection.resume).not.toHaveBeenCalled();
    });

    it("goes on at Quit while the desktop's own Codex check hangs", async () => {
      const running = new Set<Readonly<{ close: () => Promise<void> }>>();
      const deadlineAt = Date.now() + 60_000;
      const h = await admitted(done, undefined, { deadlineAt }, () =>
        askedCheckRunning(running),
      );
      const probe = vi.fn(() => new Promise<never>(() => undefined));
      const prove = vi.fn();
      startCodexRecheck(
        {
          documents: () => ({
            unproven: {
              executablePath: "/scripted/codex",
              executableSha256: "a".repeat(64),
            },
            prove,
          }),
          admission: h.admission,
          probe,
          scratchRoot: () => "/scripted/scratch",
          buildId: "c".repeat(64),
        },
        running,
      );
      await vi.waitFor(() => expect(probe).toHaveBeenCalledOnce());
      h.admission.beginQuit();
      const admissions: unknown[] = [];
      h.updater.applyOnNormalQuit.mockImplementation(async () => {
        const result = await h.acquire();
        admissions.push(result.ok ? "admitted" : result.code);
        if (result.ok) await result.release();
        return { status: "skipped", code: "UPDATE_NOT_INSTALLED" };
      });
      await h.host.quitPreparation.prepare({
        deadlineAt,
        canStartEffect: () => true,
      });
      expect(admissions).toEqual(["admitted"]);
      // Still running: Quit's own drain gives it up after the update.
      expect(running.size).toBe(1);
      expect(prove).not.toHaveBeenCalled();
    });

    it("passes the deadline of the Quit it is prepared in", async () => {
      const deadlineAt = Date.now() + 60_000;
      const h = await admitted(done, undefined, { deadlineAt });
      h.admission.beginQuit();
      h.updater.applyOnNormalQuit.mockImplementation(async () => {
        const result = await h.acquire();
        if (!result.ok) throw new Error(result.code);
        await result.release();
        return { status: "skipped", code: "UPDATE_NOT_INSTALLED" };
      });
      await h.host.quitPreparation.prepare({
        deadlineAt,
        canStartEffect: () => true,
      });
      expect(h.connection.stop).toHaveBeenCalledExactlyOnceWith(
        "update",
        deadlineAt,
      );
      expect(h.connection.resume).not.toHaveBeenCalled();
    });
  });
});
