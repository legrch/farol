import type { WebContents } from "electron";
import { expect, it, vi } from "vitest";
import { monotonicNow } from "../clock";
import type { LiveRoute } from "../surface/live";
import type { ChatGptRouteSurface } from "../surface/surface";
import { boundOpenSteps, runScripts } from "./watch";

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

function page() {
  const executeJavaScript = vi.fn(async () => "answer");
  const webContents = {
    executeJavaScript,
    getURL: () => HOME,
    isDestroyed: () => false,
  } as unknown as WebContents;
  const surface = {
    webContents,
    isDestroyed: () => false,
    hide: () => {},
    destroy: vi.fn(),
  } as unknown as ChatGptRouteSurface;
  return { surface, webContents, executeJavaScript };
}

it("hands a script to the page only for the observation under way", async () => {
  const { surface, webContents, executeJavaScript } = page();
  let generation = 1;
  const run = runScripts(
    liveRoute({ surface: () => surface }),
    () => generation,
  );
  const deadline = monotonicNow() + 1_000;
  await expect(run(webContents, "script", true, deadline, 1)).resolves.toBe(
    "answer",
  );
  generation = 2;
  await expect(run(webContents, "script", true, deadline, 1)).rejects.toThrow();
  expect(executeJavaScript).toHaveBeenCalledOnce();
});

it("ends a step of an opening at its deadline", async () => {
  const { surface } = page();
  const awaitStep = boundOpenSteps(
    liveRoute({ surface: () => surface }),
    () => {},
  );
  const soon = () => monotonicNow() + 20;
  await expect(awaitStep(surface, Promise.resolve(1), soon())).resolves.toBe(1);
  await expect(
    awaitStep(surface, new Promise(() => {}), soon()),
  ).rejects.toThrow();
});
