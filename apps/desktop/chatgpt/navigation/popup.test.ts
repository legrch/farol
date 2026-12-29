import type { BrowserWindow } from "electron";
import { expect, it, vi } from "vitest";
import type { LiveRoute } from "../surface/live";
import { createPopups } from "./popup";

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

const popup = (destroyed = false) => ({
  isDestroyed: () => destroyed,
  hide: vi.fn(),
  show: vi.fn(),
  destroy: vi.fn(),
});

it("shows no popup that is not ready, and leaves a destroyed one alone", () => {
  const waiting = popup();
  const gone = popup(true);
  const windows = new Set([waiting, gone] as unknown as BrowserWindow[]);
  const popups = createPopups(liveRoute(), windows, () => {});
  popups.reconcile();
  expect(waiting.hide).toHaveBeenCalledOnce();
  expect(waiting.show).not.toHaveBeenCalled();
  expect(gone.hide).not.toHaveBeenCalled();
});

it("keeps a destroyed popup in the books until it is told to forget", () => {
  const open = popup();
  const windows = new Set([open] as unknown as BrowserWindow[]);
  const popups = createPopups(liveRoute(), windows, () => {});
  popups.destroy();
  expect(open.destroy).toHaveBeenCalledOnce();
  expect(windows.size).toBe(1);
  popups.forget();
  expect(windows.size).toBe(0);
});
