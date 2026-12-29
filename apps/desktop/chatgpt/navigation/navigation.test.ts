import { describe, expect, it, vi } from "vitest";
import type { LiveRoute } from "../surface/live";
import {
  composerHoldsContent,
  navigationHistory,
  retryFailedOpen,
  travelHistory,
} from "./navigation";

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

const opened = async () => ({ status: "opened" as const });

it("travels only where the page has a history", () => {
  const goBack = vi.fn();
  const goForward = vi.fn();
  const webContents = {
    navigationHistory: {
      canGoBack: () => true,
      canGoForward: () => false,
      goBack,
      goForward,
    },
  };
  const live = liveRoute({
    surface: () => ({ isDestroyed: () => false, webContents }),
  });
  expect(navigationHistory(live)).toEqual({ back: true, forward: false });
  expect(travelHistory(live, -1)).toBe(true);
  expect(travelHistory(live, 1)).toBe(false);
  expect(goBack).toHaveBeenCalledOnce();
  expect(goForward).not.toHaveBeenCalled();
  expect(travelHistory(liveRoute(), -1)).toBe(false);
});

it.each([
  [false, async () => "clean"],
  [true, async () => "draft"],
  [true, async () => undefined],
  [true, async () => Promise.reject(new Error("gone"))],
])(
  "counts the composer as held: %s, by the page's word alone",
  async (held, executeJavaScript) => {
    const live = liveRoute({
      surface: () => ({
        isDestroyed: () => false,
        webContents: { executeJavaScript },
      }),
    });
    await expect(composerHoldsContent(live, opened, "Farol")).resolves.toBe(
      held,
    );
  },
);

describe("the owner's retry", () => {
  const retry = (over: object = {}) => {
    const steps: string[] = [];
    const ports = {
      held: () => ({
        updateAdmission: false,
        taskInFlight: false,
        signInMode: false,
      }),
      opening: () => null,
      failedSurface: () => true,
      discard: () => void steps.push("discard"),
      open: () => (steps.push("open"), opened()),
      ...over,
    };
    return { steps, result: retryFailedOpen(ports) };
  };

  it("discards a failed page and opens another", async () => {
    const h = retry();
    await expect(h.result).resolves.toEqual({ status: "opened" });
    expect(h.steps).toEqual(["discard", "open"]);
  });

  it("joins an opening under way and replaces nothing", async () => {
    const h = retry({ opening: opened });
    await expect(h.result).resolves.toEqual({ status: "opened" });
    expect(h.steps).toEqual(["open"]);
  });

  it("does nothing while a task runs", async () => {
    const h = retry({
      held: () => ({
        updateAdmission: false,
        taskInFlight: true,
        signInMode: false,
      }),
    });
    await expect(h.result).resolves.toEqual({ status: "unreachable" });
    expect(h.steps).toEqual([]);
  });
});
