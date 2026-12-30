import { describe, expect, it } from "vitest";
import { HOME } from "../../../../tests/fixtures/route";
import { createRouteReset } from "./reset";

describe("resetting the route", () => {
  it("forgets the conversation in order and tells the owner", () => {
    const log: string[] = [];
    const livePopup = {
      isDestroyed: () => false,
      destroy: () => log.push("destroy live popup"),
    };
    const deadPopup = {
      isDestroyed: () => true,
      destroy: () => log.push("destroy dead popup"),
    };
    const window = {
      isDestroyed: () => false,
      destroy: () => log.push("destroy window"),
    };
    const reset = createRouteReset(HOME, {
      setEntryUrl: (url) => log.push(`entry ${url}`),
      setDisposing: (value) => log.push(`disposing ${value}`),
      stopActivity: () => log.push("stop activity"),
      popups: () => [livePopup, deadPopup],
      forgetPopups: () => log.push("forget popups"),
      surface: () => window,
      release: () => log.push("release"),
      changed: () => (url) => log.push(`changed ${String(url)}`),
    });
    reset();
    expect(log).toEqual([
      `entry ${HOME}`,
      "disposing true",
      "stop activity",
      "destroy live popup",
      "forget popups",
      "destroy window",
      "release",
      "disposing false",
      "changed null",
    ]);
  });

  it("copes with no window and no listener, and leaves a destroyed window", () => {
    const log: string[] = [];
    const base = {
      setEntryUrl: () => undefined,
      setDisposing: () => undefined,
      stopActivity: () => undefined,
      popups: () => [],
      forgetPopups: () => undefined,
      release: () => log.push("release"),
      changed: () => undefined,
    };
    createRouteReset(HOME, { ...base, surface: () => null })();
    createRouteReset(HOME, {
      ...base,
      surface: () => ({
        isDestroyed: () => true,
        destroy: () => log.push("destroy"),
      }),
    })();
    expect(log).toEqual(["release", "release"]);
  });
});
