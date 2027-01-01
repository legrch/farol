import { describe, expect, it, vi } from "vitest";
import { createUpdateChannel } from "./channel";

const idle =
  '{"schema":"farol.desktop-update/1","state":"idle","version":""}\n';
const ready =
  '{"schema":"farol.desktop-update/1","state":"ready","version":"1.0.1"}\n';
const bytes = (text: string) => new TextEncoder().encode(text);

describe("launcher updates", () => {
  it("waits for a whole status before sending an order", () => {
    const send = vi.fn(() => true);
    const channel = createUpdateChannel(send);
    channel.receive(bytes(idle.slice(0, -1)));
    expect(channel.status()).toBeNull();
    channel.restarting(true);
    expect(channel.shouldRestart()).toBe(false);
    expect(channel.check()).toBe(false);
    expect(send).not.toHaveBeenCalled();
    channel.receive(bytes("\n"));
    expect(channel.check()).toBe(true);
    expect(send).toHaveBeenCalledExactlyOnceWith(
      '{"schema":"farol.desktop-update/1","order":"check"}\n',
    );
    expect(channel.status()).toEqual({ state: "idle", version: "" });
  });

  it("publishes complete lines in order and lets a cancelled Quit clear the wish", () => {
    const channel = createUpdateChannel(() => true);
    const changed = vi.fn();
    const stop = channel.subscribe(changed);
    for (const byte of bytes(idle + ready))
      channel.receive(Uint8Array.of(byte));
    expect(changed.mock.calls).toEqual([
      [{ state: "idle", version: "" }],
      [{ state: "ready", version: "1.0.1" }],
    ]);
    expect(channel.shouldRestart()).toBe(false);
    channel.restarting(true);
    expect(channel.shouldRestart()).toBe(true);
    channel.restarting(false);
    expect(channel.shouldRestart()).toBe(false);
    stop();
    channel.receive(bytes(idle));
    channel.restarting(true);
    expect(channel.shouldRestart()).toBe(false);
    expect(changed).toHaveBeenCalledTimes(2);
  });

  it.each([
    ["idle", true],
    ["current", true],
    ["failed", true],
    ["checking", false],
    ["ready", false],
    ["blocked", false],
  ])("sends an order while %s: %s", (state, sent) => {
    const send = vi.fn(() => true);
    const channel = createUpdateChannel(send);
    channel.receive(
      bytes(state === "ready" ? ready : idle.replace("idle", state)),
    );
    expect(channel.check()).toBe(sent);
    expect(send).toHaveBeenCalledTimes(sent ? 1 : 0);
  });

  it("drops malformed lines and recovers at the next newline", () => {
    const channel = createUpdateChannel(() => false);
    for (const bad of [
      "bytes\n",
      idle.replace("/1", "/2"),
      idle.replace("idle", "unknown"),
      idle.replace("idle", "ready"),
      ready.replace("ready", "failed"),
      ready.replace("1.0.1", "1.01.0"),
      ready.replace("1.0.1", "1.0"),
      ready.replace("1.0.1", "18446744073709551616.0.1"),
      ready.replace("1.0.1", "1.0.1-dev"),
      idle.replace("}", ',"extra":1}'),
      idle.replace("}", ',"version":""}'),
      idle.replace("\n", "\r\n"),
      "x".repeat(256) + ready,
      "x".repeat(1024) + "\n",
    ]) {
      channel.receive(bytes(bad));
      expect(channel.status()).toBeNull();
    }
    for (const state of ["idle", "checking", "current", "failed", "blocked"]) {
      channel.receive(bytes(idle.replace("idle", state)));
      expect(channel.status()).toEqual({ state, version: "" });
    }
    channel.receive(bytes(ready));
    expect(channel.status()).toEqual({ state: "ready", version: "1.0.1" });
    expect(channel.check()).toBe(false);
  });
});
