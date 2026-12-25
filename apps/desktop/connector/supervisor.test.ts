import { EventEmitter } from "node:events";
import { afterEach, describe, expect, it, vi } from "vitest";
import { channels } from "../../../src/pkg/ipc/channels";
import type { ComputerConnectorReport } from "../bridge/wire";
import {
  connectorSupervisor,
  type ConnectorSupervisorPorts,
} from "./supervisor";
import { connectionRuntime } from "./projection";

// The supervisor over a fixture that stands in for main-process state: a ready
// Settings snapshot, a running helper and an admitted Go binding of one build.
// Every port reads the fixture when it is called, so a test changes one field
// and the next predicate sees it. No process, tunnel, timer or provider runs.
function fixture() {
  const binding = Object.freeze({
    buildId: "build",
    profileId: "profile",
    backendGeneration: "backend",
    runtimeId: "runtime",
    connectorGeneration: "9",
  });
  const runtime = {
    state: "ready",
    buildId: "build",
    runtimeGeneration: "tunnel",
    computerGeneration: 7,
    connectorGeneration: 9,
  };
  const settings = {
    revision: 10,
    computer: { generation: 7, pendingEdit: null },
    setup: {
      computer: { outcomeUnknown: false },
      connect: { outcomeUnknown: false },
    },
    connectors: {
      secureMcp: { generation: 9, credential: "stored", runtime },
    },
  };
  const observed = { state: "recent_transport" };
  const connector = {
    isRunning: () => true,
    hasUnresolvedEffect: () => false,
    getTunnelObservation: () => null,
    checkHealth: vi.fn(async () => true),
    observeHealth: vi.fn(async () => ({
      runtimeGeneration: "tunnel",
      expectedInstanceId: "instance",
      snapshot: { polls: "1" },
    })),
  };
  let changed: (() => void) | undefined;
  let report: ((report: ComputerConnectorReport) => void) | undefined;
  const connection = {
    seen: undefined as { starting?: boolean; running?: boolean } | undefined,
    follow: vi.fn(
      (
        onChange: () => void,
        onReport: (report: ComputerConnectorReport) => void,
      ) => {
        changed = onChange;
        report = onReport;
      },
    ),
    unfollow: vi.fn(async () => {}),
    resume: vi.fn(async () => ({ status: "done" })),
    signal: vi.fn(async () => ({ status: "done" })),
  };
  const ends = new Set<() => void>();
  const core = {
    backendAvailable: true,
    connection,
    onEnded: (listener: () => void) => {
      ends.add(listener);
      return () => void ends.delete(listener);
    },
    currentComputerConnectorBinding: (): typeof binding | undefined => binding,
    computerConnectorOwnerStoppedBinding: (): typeof binding | undefined =>
      undefined,
    observeComputerConnectorHealth: vi.fn(async () => observed),
    observeComputerConnectorOwnerStoppedHealth: vi.fn(async () => ({
      binding,
      expectedInstanceId: "runtime",
      state: "stopped",
      reason: "owner_stopped",
      localReady: false,
      observedAtMillis: String(Date.now()),
      validUntilMillis: String(Date.now() + 45_000),
    })),
  };
  const sent: unknown[][] = [];
  const state = {
    configuration: { snapshot: () => ({ status: "ready", settings }) } as
      object | null,
    window: {
      destroyed: false,
      isDestroyed() {
        return this.destroyed;
      },
      webContents: { send: (...values: unknown[]) => sent.push(values) },
    },
    quitInProgress: false,
    connectorTaskAdmission: false,
    connectorTaskAdmissionPurpose: null as "manual-diagnostic" | null,
    workspaceMutation: false,
    power: new EventEmitter(),
  };
  const ports = {
    configuration: () => state.configuration,
    secureMcpConnectorRuntime: () => connector,
    desktopGoCore: () => core,
    window: () => state.window,
    quitInProgress: () => state.quitInProgress,
    installedUpdateAdmission: () => false,
    connectorTaskAdmission: () => state.connectorTaskAdmission,
    connectorTaskAdmissionPurpose: () => state.connectorTaskAdmissionPurpose,
    workspaceMutationAdmission: () => state.workspaceMutation,
    operationsStore: () => ({ record() {} }),
    buildId: "build",
    isolatedE2EHome: undefined,
    powerMonitor: () => state.power,
  };
  // The doubles carry only the members the supervisor reads.
  const supervisor = connectorSupervisor(
    ports as unknown as ConnectorSupervisorPorts,
  );
  return {
    supervisor,
    state,
    settings,
    runtime,
    connector,
    core,
    connection,
    sent,
    binding,
    changed: () => changed!(),
    end: () => ends.forEach((listener) => listener()),
    report: (value: ComputerConnectorReport) => report!(value),
  };
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("connection admission", () => {
  it("counts a connector admission but not a manual diagnostic", () => {
    const f = fixture();
    expect(f.supervisor.connectionAdmissionInProgress()).toBe(false);
    f.state.connectorTaskAdmission = true;
    expect(f.supervisor.connectionAdmissionInProgress()).toBe(true);
    expect(f.supervisor.captureConnectionStatus()).toBeNull();
    f.state.connectorTaskAdmissionPurpose = "manual-diagnostic";
    expect(f.supervisor.connectionAdmissionInProgress()).toBe(false);
    expect(f.supervisor.captureConnectionStatus()?.kind).toBe("running");
  });

  it("counts a start Go shows, of a core that still answers", () => {
    const f = fixture();
    f.connection.seen = { starting: true };
    expect(f.supervisor.connectionAdmissionInProgress()).toBe(true);
    f.core.backendAvailable = false;
    expect(f.supervisor.connectionAdmissionInProgress()).toBe(false);
  });
});

describe("captures", () => {
  it("captures the running connector for health", () => {
    const f = fixture();
    const health = f.supervisor.captureConnectorHealth();
    expect(health).toMatchObject({
      runtimeGeneration: "tunnel",
      computerGeneration: 7,
      connectorGeneration: 9,
    });
    expect(f.supervisor.connectorHealthCurrent(health!)).toBe(true);
  });

  it("withdraws it when the build, generation or owner moved", () => {
    const f = fixture();
    const health = f.supervisor.captureConnectorHealth()!;
    f.runtime.runtimeGeneration = "successor";
    expect(f.supervisor.connectorHealthCurrent(health)).toBe(false);
    f.runtime.buildId = "other-build";
    expect(f.supervisor.captureConnectorHealth()).toBeNull();
    f.runtime.buildId = "build";
    f.state.quitInProgress = true;
    expect(f.supervisor.captureConnectorHealth()).toBeNull();
    f.state.quitInProgress = false;
    f.state.configuration = null;
    expect(f.supervisor.captureConnectionStatus()).toBeNull();
  });
});

// What Go shows once the owner's Stop closed the last session: no current
// binding, the stopped one, no helper and no recorded runtime.
function stoppedByOwner() {
  const f = fixture();
  f.core.currentComputerConnectorBinding = () => undefined;
  f.core.computerConnectorOwnerStoppedBinding = () => f.binding;
  f.connector.isRunning = () => false;
  (f.settings.connectors.secureMcp as { runtime: unknown }).runtime = null;
  return f;
}

describe("the owner's Stop", () => {
  it("is shown in the words of Go's stopped observation", async () => {
    const f = stoppedByOwner();
    await f.supervisor.connectorConnection.sample();
    expect(
      f.core.observeComputerConnectorOwnerStoppedHealth,
    ).toHaveBeenCalledWith(f.binding);
    expect(f.core.observeComputerConnectorHealth).not.toHaveBeenCalled();
    expect(f.supervisor.currentConnectionStatus()).toMatchObject({
      state: "stopped",
      label: "Stopped by owner",
      attention: false,
      detail:
        "Connector stopped by owner. Polling history is not included in this stopped observation.",
      delivery:
        "Response upload history is not included in this stopped observation. External attachment has not been confirmed.",
    });
  });

  it("is withdrawn with the session Go shows", async () => {
    const f = stoppedByOwner();
    await f.supervisor.connectorConnection.sample();
    expect(f.supervisor.currentConnectionStatus().state).toBe("stopped");
    f.core.computerConnectorOwnerStoppedBinding = () => undefined;
    expect(f.supervisor.currentConnectionStatus().state).toBe("unobserved");
  });

  it.each<[string, (f: ReturnType<typeof fixture>) => void]>([
    ["a workspace change", (f) => (f.state.workspaceMutation = true)],
    ["a connector command", (f) => (f.state.connectorTaskAdmission = true)],
    ["a quit", (f) => (f.state.quitInProgress = true)],
    ["a new key", (f) => (f.settings.connectors.secureMcp.generation = 10)],
    [
      "an unsettled Computer change",
      (f) => (f.settings.setup.computer.outcomeUnknown = true),
    ],
    ["a running helper", (f) => (f.connector.isRunning = () => true)],
    [
      "an unresolved effect",
      (f) => (f.connector.hasUnresolvedEffect = () => true),
    ],
    ["settings that are gone", (f) => (f.state.configuration = null)],
  ])("is not shown over %s", (_name, moved) => {
    const f = stoppedByOwner();
    expect(f.supervisor.captureConnectionStatus()?.kind).toBe("owner-stopped");
    moved(f);
    expect(f.supervisor.captureConnectionStatus()).toBeNull();
  });
});

describe("connection status", () => {
  it("observes health through the helper and the original Go owner", async () => {
    const f = fixture();
    await f.supervisor.connectorConnection.sample();
    expect(f.connector.observeHealth).toHaveBeenCalledTimes(1);
    expect(f.core.observeComputerConnectorHealth).toHaveBeenCalledWith(
      "instance",
      { polls: "1" },
    );
  });

  it("does not ask Go about a helper sample of another runtime generation", async () => {
    const f = fixture();
    f.connector.observeHealth.mockResolvedValue({
      runtimeGeneration: "successor",
      expectedInstanceId: "instance",
      snapshot: { polls: "1" },
    });
    await f.supervisor.connectorConnection.sample();
    expect(f.core.observeComputerConnectorHealth).not.toHaveBeenCalled();
  });

  it("publishes one revisioned view per change to a live window", () => {
    const f = fixture();
    const first = f.supervisor.currentConnectionStatus();
    expect(first.revision).toBe(1);
    expect(f.sent).toEqual([[channels.connectionStatus, first]]);
    expect(f.supervisor.currentConnectionStatus()).toBe(first);
    expect(f.sent).toHaveLength(1);
  });

  it("retains the view without sending to a destroyed window", () => {
    const f = fixture();
    f.state.window.destroyed = true;
    expect(f.supervisor.currentConnectionStatus().revision).toBe(1);
    expect(f.sent).toHaveLength(0);
  });
});

describe("what Go shows", () => {
  it("is followed once, told to the window and closed by Quit", () => {
    const f = fixture();
    f.supervisor.followConnection();
    f.supervisor.followConnection();
    expect(f.connection.follow).toHaveBeenCalledOnce();
    f.changed();
    expect(f.sent[0]).toEqual([channels.configurationChanged]);
    f.supervisor.connectorTransportWatch.current!.close();
    expect(f.connection.resume).toHaveBeenCalledExactlyOnceWith({
      kind: "close",
    });
  });

  it("is told of a core that died, which then runs nothing", () => {
    const f = fixture();
    f.connection.seen = { running: true };
    f.supervisor.followConnection();
    const core = f.core as unknown as Parameters<typeof connectionRuntime>[0];
    expect(connectionRuntime(core, false)).toBe("running");
    f.core.backendAvailable = false;
    f.end();
    expect(f.sent).toContainEqual([channels.configurationChanged]);
    expect(connectionRuntime(core, false)).toBe("stopped");
  });

  it("is followed on the successor of a lost core, and there alone", () => {
    const f = fixture();
    f.supervisor.followConnection();
    const old = f.core.connection;
    const next = {
      ...old,
      follow: vi.fn(),
      unfollow: vi.fn(async () => {}),
      resume: vi.fn(async () => ({ status: "done" })),
      signal: vi.fn(async () => ({ status: "done" })),
    };
    f.core.connection = next;
    f.supervisor.followConnection();
    f.supervisor.followConnection();
    expect(next.follow).toHaveBeenCalledOnce();
    expect(old.unfollow).toHaveBeenCalledOnce();
    expect(next.unfollow).not.toHaveBeenCalled();
    f.state.power.emit("suspend");
    expect(next.signal.mock.calls).toEqual([["sleep"]]);
    expect(old.signal).not.toHaveBeenCalled();
    f.supervisor.connectorTransportWatch.current!.close();
    expect(next.resume).toHaveBeenCalledExactlyOnceWith({ kind: "close" });
    expect(old.resume).not.toHaveBeenCalled();
  });

  // The status watch starts only once the launch resume is answered, which may
  // take minutes.
  it("tells Go of a sleep while the launch resume is still under way", () => {
    const f = fixture();
    f.supervisor.followConnection();
    f.state.power.emit("suspend");
    f.state.power.emit("resume");
    expect(f.connection.signal.mock.calls).toEqual([["sleep"], ["wake"]]);
  });

  it("shows the status over a window that lost its page", () => {
    const f = fixture();
    f.supervisor.followConnection();
    const send = vi.spyOn(f.state.window.webContents, "send");
    send.mockImplementation(() => {
      throw new Error("Render frame was disposed");
    });
    expect(() => f.changed()).not.toThrow();
    // The change and the status were both offered to it.
    expect(send.mock.calls.map(([channel]) => channel)).toEqual([
      channels.configurationChanged,
      channels.connectionStatus,
    ]);
  });

  it("is not followed during Quit, and tells no window then", () => {
    const f = fixture();
    f.supervisor.followConnection();
    f.state.quitInProgress = true;
    f.changed();
    expect(f.sent).toHaveLength(0);
    const quitting = fixture();
    quitting.state.quitInProgress = true;
    quitting.supervisor.followConnection();
    expect(quitting.connection.follow).not.toHaveBeenCalled();
    expect(quitting.supervisor.connectorTransportWatch.current).toBeNull();
  });

  it("writes each recovery Go reports as the content-free diagnostic", () => {
    const f = fixture();
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    f.supervisor.followConnection();
    f.report({
      sequence: "1",
      binding: f.binding,
      computerGeneration: "7",
      connectorGeneration: "9",
      code: "recovered_attachment_check_needed",
      disposition: "settled",
    });
    expect(warn).toHaveBeenCalledOnce();
    const [line] = warn.mock.calls[0]!;
    expect(line).toMatch(/^FAROL_CONNECTOR_TRANSPORT:\{/u);
    expect(JSON.parse(String(line).slice(line.indexOf("{")))).toMatchObject({
      code: "recovered_attachment_check_needed",
      runtimeId: "runtime",
      recoveryDisposition: "settled",
      computerGeneration: 7,
      connectorGeneration: 9,
      buildId: "build",
    });
  });
});

describe("status watch", () => {
  it("starts once with a 30 s sample and a 1 s projection", () => {
    const f = fixture();
    const timers: { milliseconds: number; unref: () => void }[] = [];
    vi.spyOn(globalThis, "setInterval").mockImplementation(((
      _callback: () => void,
      milliseconds: number,
    ) => {
      const timer = { milliseconds, unref: vi.fn() };
      timers.push(timer);
      return timer;
    }) as unknown as typeof setInterval);
    f.supervisor.startConnectorTransportWatch();
    f.supervisor.startConnectorTransportWatch();
    expect(timers.map((timer) => timer.milliseconds)).toEqual([30_000, 1000]);
    for (const timer of timers) expect(timer.unref).toHaveBeenCalledTimes(1);
    expect(f.supervisor.connectorTransportTimer.current).toBe(timers[0]);
    expect(f.supervisor.connectorStatusTimer.current).toBe(timers[1]);
  });

  it("does not start during Quit", () => {
    const f = fixture();
    f.state.quitInProgress = true;
    const interval = vi.spyOn(globalThis, "setInterval");
    f.supervisor.startConnectorTransportWatch();
    expect(interval).not.toHaveBeenCalled();
    expect(f.state.power.listenerCount("resume")).toBe(0);
  });
});
