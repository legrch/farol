import { EventEmitter } from "node:events";
import { beforeAll, expect, it, vi } from "vitest";
import { channels } from "./ipc/channels";
import type { PreloadApi } from "./renderer/contract/preload";

const events = Object.assign(new EventEmitter(), { invoke: vi.fn() });
const exposeInMainWorld = vi.fn<(name: string, api: PreloadApi) => void>();
vi.doMock("electron", () => ({
  contextBridge: { exposeInMainWorld },
  ipcRenderer: events,
}));

let name: string;
let api: PreloadApi;
beforeAll(async () => {
  await import("./preload");
  [name, api] = exposeInMainWorld.mock.calls[0]!;
});

it("delivers a configuration notification without its payload and detaches the listener", async () => {
  expect(name).toBe("farol");
  const listener = vi.fn();
  const unsubscribe = api.onConfigurationChanged(listener);
  events.emit(channels.configurationChanged, {}, { settings: "untrusted" });
  expect(listener).toHaveBeenCalledExactlyOnceWith();
  unsubscribe();
  expect(events.listenerCount(channels.configurationChanged)).toBe(0);
});

it("passes only update data through the bridge and detaches the listener", async () => {
  const listener = vi.fn();
  const unsubscribe = api.onUpdateState!(listener);
  const state = { state: "idle", version: "" };
  events.emit(channels.updateState, {}, state);
  expect(listener).toHaveBeenCalledExactlyOnceWith(state);
  unsubscribe();
  expect(events.listenerCount(channels.updateState)).toBe(0);
  await api.update!("check");
  expect(events.invoke).toHaveBeenCalledExactlyOnceWith(
    channels.update,
    "check",
  );
});

it("copies without arguments and forwards only the observed state until unsubscribe", async () => {
  events.invoke.mockResolvedValueOnce(false);
  await expect(api.copyClaudeSetup!()).resolves.toBe(false);
  expect(events.invoke).toHaveBeenLastCalledWith(channels.copyClaudeSetup);
  const listener = vi.fn();
  const close = api.onClaudeState!(listener);
  events.emit(channels.claudeState, {}, "ready");
  close();
  events.emit(channels.claudeState, {}, "off");
  expect(listener).toHaveBeenCalledExactlyOnceWith("ready");
});
