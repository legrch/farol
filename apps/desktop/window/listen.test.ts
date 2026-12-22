import { describe, expect, it, vi } from "vitest";
import { followMainWindow, quitOnLastWindow } from "./listen";

function follow(embedded: boolean) {
  const calls: string[] = [];
  const reconcile = () => {};
  const reopen = () => {};
  followMainWindow({
    embedded: () => embedded,
    route: () => ({
      preload: async () => {
        calls.push("preload");
        throw new Error("offline");
      },
    }),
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
  return calls;
}

describe("main window followers", () => {
  it("warms the retained browser only when it is embedded", () => {
    const listeners = [
      "display-added:true",
      "display-removed:true",
      "display-metrics-changed:true",
      "activate:true",
    ];
    expect(follow(false)).toEqual(listeners);
    expect(follow(true)).toEqual(["preload", ...listeners]);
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
