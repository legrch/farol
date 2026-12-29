import { EventEmitter } from "node:events";
import { expect, it } from "vitest";
import { createUpdateClosing, type ClosingPorts } from "./closing";
import type { LiveRoute } from "../surface/live";

const HOME = "https://chatgpt.com/";
const liveRoute = (over: object = {}, options: object = {}) =>
  ({
    options: {
      homeUrl: HOME,
      initialUrl: HOME,
      e2eOrigin: null,
      parent: () => null,
      ...options,
    },
    surface: () => null,
    owns: () => true,
    loaded: () => true,
    loadFailed: () => false,
    awaitingCommit: () => false,
    documentGeneration: () => 1,
    physicalGeneration: () => 1,
    disposing: () => false,
    ...over,
  }) as unknown as LiveRoute;

it("remembers the conversation before it closes the window for an update", async () => {
  const steps: string[] = [];
  let destroyed = false;
  let reserved = false;
  const webContents = Object.assign(new EventEmitter(), {
    isDestroyed: () => destroyed,
  });
  const surface = {
    webContents,
    isDestroyed: () => destroyed,
    destroy: () => {
      steps.push("destroy");
      destroyed = true;
      webContents.emit("destroyed");
    },
  };
  const closing = createUpdateClosing({
    live: liveRoute({ surface: () => surface }),
    popups: () => [],
    reserved: () => reserved,
    setReserved: (value) => (reserved = value),
    opening: () => false,
    taskInFlight: () => false,
    signInMode: () => false,
    hasOpenSurface: () => !destroyed,
    setDisposing: (value) => steps.push(`disposing:${value}`),
    stopActivity: () => steps.push("stop"),
    keepConversation: () => steps.push("keep"),
    forget: () => steps.push("forget"),
  } as ClosingPorts);
  await closing.close();
  expect(reserved).toBe(true);
  expect(steps).toEqual([
    "stop",
    "keep",
    "disposing:true",
    "destroy",
    "forget",
    "disposing:false",
  ]);
});
