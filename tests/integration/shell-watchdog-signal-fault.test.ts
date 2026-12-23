import { EventEmitter } from "node:events";
import vm from "node:vm";
import { describe, expect, it, vi } from "vitest";

import { SHELL_WATCHDOG_SOURCE } from "../../src/modules/computer/infra/native/watchdog";

// Trusted watchdog bytes in a VM with synthetic child/IPC/timers/signals only.
// Native child creation and process.kill are never used by this fixture.
function watchdogFixture(refuse: (signal: string) => boolean = () => false) {
  const child = Object.assign(new EventEmitter(), {
    pid: 4243,
    stdout: new EventEmitter(),
    stderr: new EventEmitter(),
    stdin: Object.assign(new EventEmitter(), { end: vi.fn() }),
  });
  const timers = new Map<number, { callback: () => void; delay: number }>();
  let nextTimer = 0;
  const messages: unknown[] = [];
  const signals: string[] = [];
  const processFixture = Object.assign(new EventEmitter(), {
    pid: 4242,
    connected: true,
    exitCode: 0,
    exit: vi.fn(),
    send(value: unknown, callback?: () => void): boolean {
      messages.push(value);
      callback?.();
      return true;
    },
    kill(pid: number, signal: string) {
      expect(pid).toBe(-4242);
      signals.push(signal);
      if (refuse(signal))
        throw Object.assign(new Error("synthetic signal refusal"), {
          code: "EPERM",
        });
    },
  });
  const launch = vi.fn(() => child);
  vm.runInNewContext(SHELL_WATCHDOG_SOURCE, {
    process: processFixture,
    require(name: string) {
      if (name !== "node:child_process") throw Error("NO_OTHER_VM_MODULE");
      return { spawn: launch };
    },
    Date: { now: () => 1000 },
    setTimeout(callback: () => void, delay: number) {
      const id = ++nextTimer;
      timers.set(id, { callback, delay });
      return id;
    },
    clearTimeout(id: number) {
      timers.delete(id);
    },
  });
  const start = () =>
    processFixture.emit("message", {
      type: "start",
      executable: "/fixture/executable",
      args: [],
      cwd: "/fixture/workspace",
      environment: {},
      authorityDeadlineAt: 100_000,
      commandDeadlineAt: 100_000,
      stdin: "",
    });
  const tick = (maximumDelay: number) => {
    const ready = [...timers].filter(
      ([, timer]) => timer.delay <= maximumDelay,
    );
    for (const [id, timer] of ready) {
      if (!timers.delete(id)) continue;
      timer.callback();
    }
  };
  return {
    child,
    timers,
    messages,
    signals,
    processFixture,
    launch,
    start,
    tick,
  };
}

describe("watchdog signal refusal without native effects", () => {
  it.each(["cancel", "deadline"])(
    "drains bounded final diagnostics after %s without another stop signal",
    (reason) => {
      const f = watchdogFixture();
      f.start();
      f.child.stdout.emit("data", Buffer.from("A"));
      if (reason === "cancel")
        f.processFixture.emit("message", { type: "stop" });
      else f.tick(100_000);
      f.child.stdout.emit("data", Buffer.from("B"));
      f.child.stderr.emit("data", Buffer.from("E"));
      f.child.emit("close", 7, null);
      const bytes = (stream: string) =>
        f.messages
          .filter((message) => (message as { type: string }).type === stream)
          .map((message) =>
            Buffer.from((message as { data: string }).data, "base64"),
          );
      expect(Buffer.concat(bytes("stdout")).toString()).toBe("AB");
      expect(Buffer.concat(bytes("stderr")).toString()).toBe("E");
      expect(f.messages).not.toContainEqual({ type: "output-limit" });
      expect(f.signals).toEqual(["SIGTERM", "SIGKILL"]);
    },
  );

  it("enforces the output ceiling while draining after cancellation", () => {
    const f = watchdogFixture();
    f.start();
    f.child.stdout.emit("data", Buffer.alloc(4 * 1024 * 1024));
    f.processFixture.emit("message", { type: "stop" });
    f.child.stderr.emit("data", Buffer.from("overflow"));
    f.child.stderr.emit("data", Buffer.from("more overflow"));
    f.child.emit("close", 7, null);
    expect(
      f.messages.filter(
        (message) => (message as { type: string }).type === "output-limit",
      ),
    ).toHaveLength(1);
    expect(f.messages).toContainEqual({
      type: "close",
      code: 7,
      signal: null,
      reason: "output-limit",
    });
    expect(f.signals).toEqual(["SIGTERM", "SIGKILL"]);
  });

  it("stops forwarding tail output when cancellation encounters IPC backpressure", () => {
    const f = watchdogFixture();
    f.start();
    f.processFixture.emit("message", { type: "stop" });
    const send = f.processFixture.send.bind(f.processFixture);
    f.processFixture.send = (value, callback) => {
      send(value, callback);
      return false;
    };
    f.child.stdout.emit("data", Buffer.from("last forwarded"));
    f.child.stderr.emit("data", Buffer.from("must not forward"));
    f.child.emit("close", 7, null);
    expect(
      f.messages.filter(
        (message) => (message as { type: string }).type === "stderr",
      ),
    ).toEqual([]);
    expect(f.messages).toContainEqual({
      type: "close",
      code: 7,
      signal: null,
      reason: "backpressure",
    });
    expect(f.signals).toEqual(["SIGTERM", "SIGKILL"]);
  });

  it("does not escalate or resend after a refused TERM", () => {
    const f = watchdogFixture(() => true);
    f.start();
    f.processFixture.emit("message", { type: "stop" });
    f.tick(100_000);
    f.processFixture.emit("disconnect");
    f.processFixture.emit("message", { type: "stop" });
    f.child.emit("close", 0, null);
    expect(f.signals).toEqual(["SIGTERM"]);
    expect(f.messages).toContainEqual({ type: "signal-refused" });
    expect(f.processFixture.exit).toHaveBeenCalledWith(84);
    expect(f.timers.size).toBe(0);
  });

  it("never repeats a refused escalation from the close callback", () => {
    const f = watchdogFixture((signal) => signal === "SIGKILL");
    f.start();
    f.processFixture.emit("message", { type: "stop" });
    f.tick(1000);
    f.child.emit("close", null, "SIGTERM");
    f.processFixture.emit("disconnect");
    f.tick(100_000);
    expect(f.signals).toEqual(["SIGTERM", "SIGKILL"]);
    expect(
      f.messages.filter(
        (v) => (v as { type: string }).type === "signal-refused",
      ),
    ).toHaveLength(1);
    expect(f.processFixture.exit).toHaveBeenCalledWith(84);
  });

  it("preserves refusal through disconnected IPC and terminal exit", () => {
    const f = watchdogFixture(() => true);
    f.start();
    f.processFixture.connected = false;
    f.processFixture.emit("disconnect");
    f.child.emit("close", 7, null);
    f.tick(100_000);
    expect(f.signals).toEqual(["SIGTERM"]);
    expect(f.processFixture.exit).toHaveBeenCalledWith(84);
  });

  it("does not repeat a successful escalation in a synthetic close interleaving", () => {
    const f = watchdogFixture();
    f.start();
    f.processFixture.emit("message", { type: "stop" });
    f.tick(1000);
    f.child.emit("close", null, "SIGTERM");
    expect(f.signals).toEqual(["SIGTERM", "SIGKILL"]);
    expect(f.messages).not.toContainEqual({ type: "signal-refused" });
  });

  it("does not mistake signalling success for a child exit", () => {
    const f = watchdogFixture();
    f.start();
    f.processFixture.emit("message", { type: "stop" });
    expect(f.signals).toEqual(["SIGTERM"]);
    expect(
      f.messages.some((v) => (v as { type: string }).type === "close"),
    ).toBe(false);
    expect(f.processFixture.exit).not.toHaveBeenCalled();
  });

  it("keeps the owned controller waiting for the real command after refusal", () => {
    const f = watchdogFixture(() => true);
    f.start();
    f.processFixture.emit("message", { type: "stop" });
    f.tick(100_000);
    expect(f.signals).toEqual(["SIGTERM"]);
    expect(f.processFixture.exit).not.toHaveBeenCalled();
    expect(
      f.messages.some((v) => (v as { type: string }).type === "close"),
    ).toBe(false);
    f.child.emit("close", 7, null);
    expect(f.messages).toContainEqual({
      type: "close",
      code: 7,
      signal: null,
      reason: "cancel",
    });
    expect(f.processFixture.exit).toHaveBeenCalledWith(84);
  });

  it("preserves a refused KILL after ordinary command completion", () => {
    const f = watchdogFixture(() => true);
    f.start();
    f.child.emit("close", 7, null);
    f.processFixture.emit("message", { type: "stop" });
    f.tick(100_000);
    expect(f.signals).toEqual(["SIGKILL"]);
    expect(f.processFixture.exit).toHaveBeenCalledWith(84);
  });

  it("retains refusal exit status when the final IPC send throws", () => {
    const f = watchdogFixture(() => true);
    f.start();
    f.processFixture.emit("message", { type: "stop" });
    f.processFixture.send = () => {
      throw Error("synthetic IPC loss");
    };
    expect(() => f.child.emit("close", 0, null)).not.toThrow();
    expect(f.signals).toEqual(["SIGTERM"]);
    expect(f.processFixture.exit).toHaveBeenCalledWith(84);
  });

  it("does not spawn or signal after cancellation before start", () => {
    const f = watchdogFixture();
    f.processFixture.emit("message", { type: "stop" });
    f.start();
    expect(f.launch).not.toHaveBeenCalled();
    expect(f.signals).toEqual([]);
    expect(f.processFixture.exit).toHaveBeenCalledWith(0);
  });

  it("does not lose sticky refusal on an asynchronous IPC error", () => {
    const f = watchdogFixture(() => true);
    f.start();
    f.processFixture.emit("message", { type: "stop" });
    expect(() =>
      f.processFixture.emit("error", Error("synthetic IPC error")),
    ).not.toThrow();
    f.child.emit("close", 0, null);
    expect(f.signals).toEqual(["SIGTERM"]);
    expect(f.processFixture.exit).toHaveBeenCalledWith(84);
  });

  it("does not spawn after an IPC error before command start", () => {
    const f = watchdogFixture();
    expect(() =>
      f.processFixture.emit("error", Error("synthetic IPC error")),
    ).not.toThrow();
    f.start();
    expect(f.launch).not.toHaveBeenCalled();
    expect(f.signals).toEqual([]);
    expect(f.processFixture.exit).toHaveBeenCalledWith(0);
  });
});
