import { EventEmitter } from "node:events";
import { afterEach, expect, it, vi } from "vitest";
import { ConnectionStatusTracker } from "../../apps/desktop/connector/status.ts";
import {
  connectorHealth,
  connectorWatch,
} from "../../apps/desktop/connector/supervisor.ts";
import { AuthorityTransitionReservation } from "../../apps/desktop/host/transition.ts";
import { channels } from "../../src/pkg/ipc/channels.ts";
import { connectorHost } from "../support/connector-host.ts";
import verdicts from "../fixtures/connector-verdict-cases.json" with { type: "json" };

// Go's answer to one transport sample: whether the endpoint answered and how Go
// judged it. Go alone judges; its rows are connector-verdict-cases.json.
const judged = (verdict, healthy = verdict === "healthy") => ({
  healthy,
  verdict,
});

// Run the actual event/timer join and watcher with controlled health/clock ports.
// This is not OS sleep, network loss, native process closure or provider evidence.
const nativeObservation = "farol-e2e-observe-connection";
afterEach(() => {
  vi.restoreAllMocks();
  process.removeAllListeners(nativeObservation);
});

async function until(predicate) {
  for (let n = 0; n < 50; n += 1) {
    if (predicate()) return;
    await Promise.resolve();
  }
  throw Error("CONTROLLED_EVENT_DID_NOT_REACH_BOUNDARY");
}

function fixture({ e2e = false, statusKind = "running" } = {}) {
  const power = new EventEmitter();
  const timeouts = [];
  const intervals = [];
  const owner = {};
  const core = { backendAvailable: true };
  const original = Object.freeze({
    owner,
    core,
    key: "original-runtime",
    revision: 10,
    runtimeGeneration: "original-health",
    computerGeneration: 7,
    connector: {
      observeTransport: vi.fn(async () => judged("healthy")),
    },
  });
  const statusCapture = Object.freeze({ kind: statusKind, original });
  let eligible = true;
  const context = {
    operationsStore: () => ({ record() {} }),
    process,
    isolatedE2EHome: e2e ? "/private/tmp/owned-native-test-home" : undefined,
    captureConnectionStatus: vi.fn(() => (eligible ? statusCapture : null)),
    connectionStatusCurrent: vi.fn(
      (value) => value === statusCapture && eligible,
    ),
    connectorConnection: {
      sample: vi.fn(async () => undefined),
      suspend: vi.fn(),
      resume: vi.fn(),
    },
    currentConnectionStatus: vi.fn(),
    connectorTaskAdmission: false,
    quitInProgress: false,
    installedUpdateAdmission: false,
    configuration: owner,
    desktopGoCore: core,
    secureMcpConnectorRuntime: original.connector,
    captureConnectorTransport: vi.fn(() => (eligible ? original : null)),
    connectorTransportCurrent: vi.fn(
      (selected, _revision, _stopped, admitted = false) =>
        eligible &&
        selected === original &&
        context.connectorTaskAdmission === admitted,
    ),
    authorityTransitions: new AuthorityTransitionReservation(),
    recordConnectorRuntime: vi.fn(async () => null),
    recoverConnectorTransport: vi.fn(async () => ({ ok: true })),
    reportConnectorTransport: vi.fn(),
    window: {
      destroyed: false,
      isDestroyed() {
        return this.destroyed;
      },
      webContents: { send: vi.fn() },
    },
    // The real channel name: the watch publishes on the product channel.
    channels,
    powerMonitor: power,
    setInterval: vi.fn((callback, milliseconds) => {
      const timer = { callback, milliseconds, unref: vi.fn() };
      intervals.push(timer);
      return timer;
    }),
    setTimeout: vi.fn((callback, milliseconds) => {
      timeouts.push({ callback, milliseconds });
    }),
    console: { warn: vi.fn() },
  };
  vi.spyOn(globalThis, "setInterval").mockImplementation(context.setInterval);
  vi.spyOn(globalThis, "setTimeout").mockImplementation(context.setTimeout);
  vi.spyOn(console, "warn").mockImplementation(context.console.warn);
  const watch = connectorWatch(connectorHost(context), context, context);
  const actual = {
    start: watch.startConnectorTransportWatch,
    watch: () => watch.connectorTransportWatch.current,
  };
  actual.start();
  return {
    actual,
    context,
    original,
    power,
    intervals,
    timeouts,
    revoke: () => {
      eligible = false;
    },
    tick: () => intervals[0].callback(),
    finish: () => actual.watch().check(),
  };
}

it("wires one resume observer and an unrefed bounded timer without an eager restart", async () => {
  const f = fixture();
  f.actual.start();
  expect(f.intervals).toHaveLength(2);
  expect(f.intervals[1].milliseconds).toBe(1000);
  expect(f.intervals[1].unref).toHaveBeenCalledTimes(1);
  expect(f.context.connectorConnection.sample).toHaveBeenCalledTimes(1);
  expect(f.intervals[0].milliseconds).toBe(30_000);
  expect(f.intervals[0].unref).toHaveBeenCalledTimes(1);
  expect(f.power.listenerCount("resume")).toBe(1);
  expect(f.power.listenerCount("suspend")).toBe(1);
  expect(f.original.connector.observeTransport).not.toHaveBeenCalled();
  f.power.emit("resume");
  await f.finish();
  expect(f.original.connector.observeTransport).toHaveBeenCalledExactlyOnceWith(
    f.original.runtimeGeneration,
  );
  expect(f.context.connectorConnection.resume).toHaveBeenCalledTimes(1);
  expect(f.context.connectorConnection.sample).toHaveBeenCalledTimes(2);
  expect(f.context.recoverConnectorTransport).not.toHaveBeenCalled();
  expect(f.context.window.webContents.send).not.toHaveBeenCalled();
});

it("keeps temporary offline/online recovery at safe observations with the actual backoff", async () => {
  const f = fixture();
  f.original.connector.observeTransport
    .mockResolvedValueOnce(judged("unreachable"))
    .mockResolvedValueOnce(judged("unreachable"));
  f.power.emit("resume");
  const pending = f.finish();
  await until(() => f.timeouts.length === 1);
  expect(f.timeouts[0].milliseconds).toBe(1_000);
  f.timeouts[0].callback();
  await until(() => f.timeouts.length === 2);
  expect(f.timeouts[1].milliseconds).toBe(5_000);
  f.timeouts[1].callback();
  await pending;
  expect(f.original.connector.observeTransport).toHaveBeenCalledTimes(3);
  expect(f.context.recoverConnectorTransport).not.toHaveBeenCalled();
  expect(f.context.recordConnectorRuntime).not.toHaveBeenCalled();
});

it("passes over a sample that was never taken: no record and no recovery", async () => {
  const f = fixture();
  f.original.connector.observeTransport.mockResolvedValueOnce(null);
  f.power.emit("resume");
  await f.finish();
  expect(f.original.connector.observeTransport).toHaveBeenCalledTimes(1);
  expect(f.context.recordConnectorRuntime).not.toHaveBeenCalled();
  expect(f.context.recoverConnectorTransport).not.toHaveBeenCalled();
  f.original.connector.observeTransport.mockResolvedValue(judged("exited"));
  f.tick();
  await f.finish();
  expect(f.context.recoverConnectorTransport).toHaveBeenCalledTimes(1);
});

it("coalesces resume and timer events while observing the same original health request", async () => {
  const f = fixture();
  const health = Promise.withResolvers();
  f.original.connector.observeTransport.mockReturnValueOnce(health.promise);
  f.power.emit("resume");
  const pending = f.finish();
  f.tick();
  f.power.emit("resume");
  await until(
    () => f.original.connector.observeTransport.mock.calls.length === 1,
  );
  health.resolve(judged("exited"));
  await pending;
  expect(f.original.connector.observeTransport).toHaveBeenCalledTimes(1);
  expect(f.context.recoverConnectorTransport).toHaveBeenCalledTimes(1);
  expect(f.context.reportConnectorTransport).toHaveBeenCalledExactlyOnceWith(
    f.original,
    "recovered_attachment_check_needed",
  );
  expect(f.context.window.webContents.send).toHaveBeenCalledExactlyOnceWith(
    f.context.channels.configurationChanged,
  );
});

it("invalidates a pre-sleep exit result and observes afresh immediately after resume", async () => {
  const f = fixture();
  const health = Promise.withResolvers();
  f.original.connector.observeTransport.mockReturnValueOnce(health.promise);
  f.tick();
  const pending = f.finish();
  await until(
    () => f.original.connector.observeTransport.mock.calls.length === 1,
  );
  f.power.emit("suspend");
  f.power.emit("resume");
  health.resolve(judged("exited"));
  await pending;
  expect(f.context.recoverConnectorTransport).not.toHaveBeenCalled();
  expect(f.original.connector.observeTransport).toHaveBeenCalledTimes(2);
  expect(f.context.recoverConnectorTransport).not.toHaveBeenCalled();
});

it.each(["before-probe", "during-probe"])(
  "withdraws healthy tunnel readiness after backend loss %s without recovery",
  async (phase) => {
    const f = fixture();
    if (phase === "before-probe") f.original.core.backendAvailable = false;
    else
      f.original.connector.observeTransport.mockImplementationOnce(async () => {
        f.original.core.backendAvailable = false;
        return judged("healthy");
      });
    f.power.emit("resume");
    await f.finish();
    f.power.emit("resume");
    f.tick();
    await f.finish();
    expect(f.context.recordConnectorRuntime).toHaveBeenCalledExactlyOnceWith(
      "outcome_unknown",
      f.original.runtimeGeneration,
      f.original.computerGeneration,
    );
    expect(f.context.recoverConnectorTransport).not.toHaveBeenCalled();
    expect(f.original.connector.observeTransport).toHaveBeenCalledTimes(
      phase === "before-probe" ? 0 : 1,
    );
  },
);

it("does not revive withdrawn authority on resume or consume a late pre-withdrawal result", async () => {
  const f = fixture();
  const health = Promise.withResolvers();
  f.original.connector.observeTransport.mockReturnValueOnce(health.promise);
  f.power.emit("resume");
  const pending = f.finish();
  await until(
    () => f.original.connector.observeTransport.mock.calls.length === 1,
  );
  f.revoke();
  health.resolve(judged("exited"));
  await pending;
  f.power.emit("resume");
  f.tick();
  await f.finish();
  expect(f.original.connector.observeTransport).toHaveBeenCalledTimes(1);
  expect(f.context.recoverConnectorTransport).not.toHaveBeenCalled();
  expect(f.context.recordConnectorRuntime).not.toHaveBeenCalled();
});

it.each([
  "transport: unknown, healthy true",
  "transport: exited elsewhere, healthy true",
])(
  "retains %s instead of starting a successor from a healthy endpoint",
  async (name) => {
    const f = fixture();
    const { verdict } = verdicts.cases.find((row) => row.name === name).answer;
    f.original.connector.observeTransport.mockResolvedValue(
      judged(verdict, true),
    );
    f.power.emit("resume");
    await f.finish();
    f.power.emit("resume");
    f.tick();
    await f.finish();
    expect(f.context.recordConnectorRuntime).toHaveBeenCalledExactlyOnceWith(
      "outcome_unknown",
      f.original.runtimeGeneration,
      f.original.computerGeneration,
    );
    expect(f.context.recoverConnectorTransport).not.toHaveBeenCalled();
    expect(f.context.authorityTransitions.current()).toBeNull();
    expect(f.context.connectorTaskAdmission).toBe(false);
    expect(f.original.connector.observeTransport).toHaveBeenCalledTimes(1);
    expect(f.context.window.webContents.send).toHaveBeenCalledExactlyOnceWith(
      f.context.channels.configurationChanged,
    );
  },
);

it("does not notify the renderer when terminal UNKNOWN persistence fails", async () => {
  const f = fixture();
  f.original.connector.observeTransport.mockResolvedValue(
    judged("unknown", true),
  );
  f.context.recordConnectorRuntime.mockResolvedValue({
    ok: false,
    error: "SETTINGS_WRITE_FAILED",
  });
  f.tick();
  await f.finish();
  expect(f.context.recordConnectorRuntime).toHaveBeenCalledOnce();
  expect(f.context.window.webContents.send).not.toHaveBeenCalled();
  expect(f.context.recoverConnectorTransport).not.toHaveBeenCalled();
  expect(f.context.connectorTaskAdmission).toBe(false);
});

it.each(["owner", "connector", "core", "window", "destroyed-window", "quit"])(
  "preserves UNKNOWN recording without notifying after late %s withdrawal",
  async (change) => {
    const f = fixture();
    const recorded = Promise.withResolvers();
    const originalWindow = f.context.window;
    f.original.connector.observeTransport.mockResolvedValue(
      judged("unknown", true),
    );
    f.context.recordConnectorRuntime.mockReturnValue(recorded.promise);
    f.tick();
    const pending = f.finish();
    await until(() => f.context.recordConnectorRuntime.mock.calls.length === 1);
    if (change === "owner") f.context.configuration = {};
    if (change === "connector") f.context.secureMcpConnectorRuntime = {};
    if (change === "core") f.context.desktopGoCore = {};
    if (change === "window")
      f.context.window = {
        isDestroyed: () => false,
        webContents: { send: vi.fn() },
      };
    if (change === "destroyed-window") originalWindow.destroyed = true;
    if (change === "quit") f.context.quitInProgress = true;
    recorded.resolve(null);
    await pending;
    expect(f.context.recordConnectorRuntime).toHaveBeenCalledOnce();
    expect(originalWindow.webContents.send).not.toHaveBeenCalled();
    expect(f.context.window.webContents.send).not.toHaveBeenCalled();
    expect(f.context.recoverConnectorTransport).not.toHaveBeenCalled();
    expect(f.context.connectorTaskAdmission).toBe(false);
    expect(f.context.authorityTransitions.current()).toBeNull();
  },
);

it("does not discard a successful UNKNOWN publication because the saved state closes transport observation", async () => {
  const f = fixture();
  const current = f.context.connectorTransportCurrent.getMockImplementation();
  let persisted = false;
  f.context.connectorTransportCurrent.mockImplementation(
    (...args) => !persisted && current(...args),
  );
  f.original.connector.observeTransport.mockResolvedValue(
    judged("unknown", true),
  );
  f.context.recordConnectorRuntime.mockImplementation(async () => {
    persisted = true;
    return null;
  });
  f.tick();
  await f.finish();
  expect(persisted).toBe(true);
  expect(f.context.window.webContents.send).toHaveBeenCalledExactlyOnceWith(
    f.context.channels.configurationChanged,
  );
  expect(f.context.recoverConnectorTransport).not.toHaveBeenCalled();
});

it("does not admit another observation or recovery from resume after Quit closes the watcher", async () => {
  const f = fixture();
  f.context.quitInProgress = true;
  f.actual.watch().close();
  f.power.emit("resume");
  f.tick();
  await f.finish();
  expect(f.original.connector.observeTransport).not.toHaveBeenCalled();
  expect(f.context.recoverConnectorTransport).not.toHaveBeenCalled();
});

// Actual main-process capture/current predicates with a supplied Go DTO.
// The retained anchor deliberately stays running after the tunnel terminates.
function passiveHealthFixture() {
  const binding = {
    buildId: "build",
    profileId: "profile",
    backendGeneration: "backend",
    runtimeId: "runtime",
    connectorGeneration: "9",
  };
  const runtime = {
    state: "ready",
    buildId: "build",
    runtimeGeneration: "original-tunnel",
    computerGeneration: 7,
    connectorGeneration: 9,
  };
  const settings = {
    computer: { generation: 7 },
    connectors: { secureMcp: { generation: 9, runtime } },
  };
  let terminal = null;
  const connector = {
    isRunning: () => true,
    hasUnresolvedEffect: () => false,
    getTunnelObservation: () => terminal,
  };
  const context = {
    configuration: { snapshot: () => ({ status: "ready", settings }) },
    secureMcpConnectorRuntime: connector,
    desktopGoCore: {
      backendAvailable: true,
      currentComputerConnectorBinding: () => binding,
    },
    buildIdentity: { buildId: "build" },
    quitInProgress: false,
    installedUpdateAdmission: false,
  };
  const health = connectorHealth(connectorHost(context));
  const api = {
    capture: health.captureConnectorHealth,
    current: health.connectorHealthCurrent,
  };
  const value = {
    binding,
    expectedInstanceId: "instance",
    sampleAtMillis: "200000",
    state: "recent_transport",
    reason: "recent_poll_success",
    observedAtMillis: "200000",
    validUntilMillis: "245000",
    lastPollSuccessMillis: "199000",
    localReady: true,
  };
  return {
    api,
    value,
    terminate(state) {
      terminal = { state, runtimeGeneration: runtime.runtimeGeneration };
    },
  };
}

it.each([
  ["exited", "before capture"],
  ["outcome_unknown", "before capture"],
  ["exited", "during Go reply"],
  ["outcome_unknown", "during Go reply"],
  ["exited", "after publication"],
  ["outcome_unknown", "after publication"],
])(
  "withdraws positive tunnel status on %s %s while its anchor still runs",
  async (state, phase) => {
    const f = passiveHealthFixture();
    const deferred = Promise.withResolvers();
    const observe = vi.fn(() =>
      phase === "during Go reply" ? deferred.promise : Promise.resolve(f.value),
    );
    const tracker = new ConnectionStatusTracker({
      capture: f.api.capture,
      current: f.api.current,
      observe,
      now: () => 200000,
      monotonic: () => 0,
    });
    if (phase === "before capture") {
      f.terminate(state);
      expect(f.api.capture()).toBeNull();
      await tracker.sample();
      expect(observe).not.toHaveBeenCalled();
    } else {
      const original = f.api.capture();
      const pending = tracker.sample();
      if (phase === "after publication") {
        await pending;
        expect(tracker.view().state).toBe("recent_transport");
      }
      f.terminate(state);
      expect(f.api.current(original)).toBe(false);
      deferred.resolve(f.value);
      await pending;
    }
    expect(tracker.view().state).toBe("unobserved");
  },
);

it.each([
  [false, "running"],
  [true, "running"],
  [false, "owner-stopped"],
  [true, "owner-stopped"],
])(
  "native observation completion waits behind earlier reads and fences power interruption=%s, capture=%s",
  async (interrupted, statusKind) => {
    expect(
      fixture().context.process.listenerCount("farol-e2e-observe-connection"),
    ).toBe(0);
    const f = fixture({ e2e: true, statusKind });
    await Promise.resolve();
    const before = f.context.connectorConnection.sample.mock.calls.length;
    const earlier = Promise.withResolvers(),
      fresh = Promise.withResolvers();
    f.context.connectorConnection.sample
      .mockReturnValueOnce(earlier.promise)
      .mockReturnValueOnce(fresh.promise);
    const view = {
      state: statusKind === "owner-stopped" ? "stopped" : "unobserved",
      revision: 17,
    };
    f.context.currentConnectionStatus.mockReturnValue(view);
    let receipt = null;
    expect(
      f.context.process.emit("farol-e2e-observe-connection", (value) => {
        receipt = value;
      }),
    ).toBe(true);
    expect(receipt).toBeNull();
    if (interrupted) f.power.emit("suspend");
    earlier.resolve();
    await until(
      () =>
        f.context.connectorConnection.sample.mock.calls.length === before + 2,
    );
    expect(receipt).toBeNull();
    fresh.resolve();
    await until(() => receipt !== null);
    expect(receipt).toEqual(
      interrupted ? { settled: false } : { settled: true, view },
    );
    expect(f.power.listenerCount("suspend")).toBe(1);
    expect(f.power.listenerCount("resume")).toBe(1);
  },
);
