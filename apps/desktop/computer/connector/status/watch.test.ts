import { EventEmitter } from "node:events";
import { afterEach, describe, expect, it, vi } from "vitest";
import { channels } from "../../../ipc/channels";
import type { ComputerConnectorReport } from "../../../engine/bridge/wire";
import type { ConnectorSupervisorPorts } from "../host";
import { connectionRuntime } from "./projection";
import { connectorStatus } from "./view";
import { connectorWatch } from "./watch";

function fixture() {
  const binding = Object.freeze({
    buildId: "build",
    profileId: "profile",
    backendGeneration: "backend",
    runtimeId: "runtime",
    connectorGeneration: "9",
  });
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
  };
  const sent: unknown[][] = [];
  const state = {
    window: {
      destroyed: false,
      isDestroyed() {
        return this.destroyed;
      },
      webContents: { send: (...values: unknown[]) => sent.push(values) },
    },
    quitInProgress: false,
    power: new EventEmitter(),
  };
  const ports = {
    desktopGoCore: () => core,
    window: () => state.window,
    quitInProgress: () => state.quitInProgress,
    connectorTaskAdmission: () => false,
    isolatedE2EHome: undefined,
    powerMonitor: () => state.power,
  } as unknown as ConnectorSupervisorPorts;
  const status = connectorStatus(ports, {
    captureConnectorHealth: () => null,
    captureOwnerStopped: () => null,
    connectorHealthCurrent: () => false,
    ownerStoppedCurrent: () => false,
  });
  const watch = connectorWatch(ports, status);
  return {
    watch,
    state,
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

describe("what Go shows", () => {
  it("is followed once, told to the window and closed by Quit", () => {
    const f = fixture();
    f.watch.followConnection();
    f.watch.followConnection();
    expect(f.connection.follow).toHaveBeenCalledOnce();
    f.changed();
    expect(f.sent[0]).toEqual([channels.configurationChanged]);
    f.watch.connectorTransportWatch.current!.close();
    expect(f.connection.resume).toHaveBeenCalledExactlyOnceWith({
      kind: "close",
    });
  });

  it("is told of a core that died, which then runs nothing", () => {
    const f = fixture();
    f.connection.seen = { running: true };
    f.watch.followConnection();
    const core = f.core as unknown as Parameters<typeof connectionRuntime>[0];
    expect(connectionRuntime(core, false)).toBe("running");
    f.core.backendAvailable = false;
    f.end();
    expect(f.sent).toContainEqual([channels.configurationChanged]);
    expect(connectionRuntime(core, false)).toBe("stopped");
  });

  it("is followed on the successor of a lost core, and there alone", () => {
    const f = fixture();
    f.watch.followConnection();
    const old = f.core.connection;
    const next = {
      ...old,
      follow: vi.fn(),
      unfollow: vi.fn(async () => {}),
      resume: vi.fn(async () => ({ status: "done" })),
      signal: vi.fn(async () => ({ status: "done" })),
    };
    f.core.connection = next;
    f.watch.followConnection();
    f.watch.followConnection();
    expect(next.follow).toHaveBeenCalledOnce();
    expect(old.unfollow).toHaveBeenCalledOnce();
    expect(next.unfollow).not.toHaveBeenCalled();
    f.state.power.emit("suspend");
    expect(next.signal.mock.calls).toEqual([["sleep"]]);
    expect(old.signal).not.toHaveBeenCalled();
    f.watch.connectorTransportWatch.current!.close();
    expect(next.resume).toHaveBeenCalledExactlyOnceWith({ kind: "close" });
    expect(old.resume).not.toHaveBeenCalled();
  });

  // The status watch starts only once the launch resume is answered, which may
  // take minutes.
  it("tells Go of a sleep while the launch resume is still under way", () => {
    const f = fixture();
    f.watch.followConnection();
    f.state.power.emit("suspend");
    f.state.power.emit("resume");
    expect(f.connection.signal.mock.calls).toEqual([["sleep"], ["wake"]]);
  });

  it("shows the status over a window that lost its page", () => {
    const f = fixture();
    f.watch.followConnection();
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
    f.watch.followConnection();
    f.state.quitInProgress = true;
    f.changed();
    expect(f.sent).toHaveLength(0);
    const quitting = fixture();
    quitting.state.quitInProgress = true;
    quitting.watch.followConnection();
    expect(quitting.connection.follow).not.toHaveBeenCalled();
    expect(quitting.watch.connectorTransportWatch.current).toBeNull();
  });

  it("writes each recovery Go reports as the content-free diagnostic", () => {
    const f = fixture();
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    f.watch.followConnection();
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
    f.watch.startConnectorTransportWatch();
    f.watch.startConnectorTransportWatch();
    expect(timers.map((timer) => timer.milliseconds)).toEqual([30_000, 1000]);
    for (const timer of timers) expect(timer.unref).toHaveBeenCalledTimes(1);
    expect(f.watch.connectorTransportTimer.current).toBe(timers[0]);
    expect(f.watch.connectorStatusTimer.current).toBe(timers[1]);
  });

  it("does not start during Quit", () => {
    const f = fixture();
    f.state.quitInProgress = true;
    const interval = vi.spyOn(globalThis, "setInterval");
    f.watch.startConnectorTransportWatch();
    expect(interval).not.toHaveBeenCalled();
    expect(f.state.power.listenerCount("resume")).toBe(0);
  });
});
