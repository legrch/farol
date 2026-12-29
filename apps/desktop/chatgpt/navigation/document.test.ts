import { expect, it } from "vitest";
import { RouteDocument, type DocumentPorts } from "./document";
import type { LiveRoute } from "../surface/live";
import type { ChatGptRouteSurface } from "../surface/surface";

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

const surface = { isDestroyed: () => false } as ChatGptRouteSurface;

function shown() {
  const states: string[] = [];
  const document = new RouteDocument({
    live: liveRoute(
      { surface: () => surface },
      { onLoadStateChanged: (state: string) => states.push(state) },
    ),
    opening: () => false,
    wantsReveal: () => true,
  } as unknown as DocumentPorts);
  document.begin();
  return { document, states };
}

it("is lost when its first load fails, and says so", () => {
  const { document, states } = shown();
  document.openFailed(surface);
  expect(document.pageLost()).toBe(true);
  expect(document.replaceable()).toBe(true);
  expect(states).toEqual(["failed"]);
});

it("is never told as loaded while it does not respond", () => {
  const { document, states } = shown();
  document.opened();
  document.setUnresponsive(surface, true);
  document.publish("loaded");
  expect(document.loadState()).toBe("failed");
  document.setUnresponsive(surface, false);
  expect(document.loadState()).toBe("loaded");
  expect(states).toEqual(["failed", "failed", "loaded"]);
});

it("hears nothing from a surface that is not the route's", () => {
  const { document, states } = shown();
  document.opened();
  document.setUnresponsive({} as ChatGptRouteSurface, true);
  expect(document.pageLost()).toBe(false);
  expect(states).toEqual([]);
});
