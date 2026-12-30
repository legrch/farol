import { EventEmitter } from "node:events";
import { expect, it, vi } from "vitest";
import { channels } from "./ipc/channels";
import type { PreloadApi } from "./renderer/contract/preload";

const events = new EventEmitter();
const exposeInMainWorld = vi.fn<(name: string, api: PreloadApi) => void>();
vi.doMock("electron", () => ({
  contextBridge: { exposeInMainWorld },
  ipcRenderer: events,
}));

it("delivers a configuration notification without its payload and detaches the listener", async () => {
  await import("./preload");
  const [name, api] = exposeInMainWorld.mock.calls[0]!;
  expect(name).toBe("farol");
  const listener = vi.fn();
  const unsubscribe = api.onConfigurationChanged(listener);
  events.emit(channels.configurationChanged, {}, { settings: "untrusted" });
  expect(listener).toHaveBeenCalledExactlyOnceWith();
  unsubscribe();
  expect(events.listenerCount(channels.configurationChanged)).toBe(0);
});
