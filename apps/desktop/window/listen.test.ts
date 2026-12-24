import { describe, expect, it, vi } from "vitest";
import {
  followMainWindow,
  quitOnLastWindow,
  warmRetainedBrowser,
} from "./listen";

describe("main window followers", () => {
  it("follows the displays and the Dock, and opens nothing", () => {
    const calls: string[] = [];
    const reconcile = () => {};
    const reopen = () => {};
    followMainWindow({
      screen: {
        on: (event: string, listener: () => void) =>
          calls.push(`${event}:${listener === reconcile}`),
      } as never,
      reconcileDisplay: reconcile,
      app: {
        on: (event, listener) => calls.push(`${event}:${listener === reopen}`),
      },
      reopen,
    });
    expect(calls).toEqual([
      "display-added:true",
      "display-removed:true",
      "display-metrics-changed:true",
      "activate:true",
    ]);
  });

  it("warms the retained browser only when it is embedded", () => {
    for (const [embedded, warmed] of [
      [false, 0],
      [true, 1],
    ] as const) {
      const preload = vi.fn(async () => {
        throw new Error("offline");
      });
      warmRetainedBrowser({
        embedded: () => embedded,
        route: () => ({ preload }),
      });
      expect(preload).toHaveBeenCalledTimes(warmed);
    }
  });

  it("quits with the last window except on macOS", () => {
    for (const [platform, quits] of [
      ["darwin", 0],
      ["linux", 1],
    ] as const) {
      let listener = () => {};
      const quit = vi.fn();
      quitOnLastWindow(
        {
          on: (_event, value) => {
            listener = value;
          },
          quit,
        },
        platform,
      );
      listener();
      expect(quit).toHaveBeenCalledTimes(quits);
    }
  });
});
