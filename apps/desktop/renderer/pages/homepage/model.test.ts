import { describe, expect, it } from "vitest";
import {
  cardOf,
  finished,
  view,
} from "../../../../../tests/renderer/home-snapshot";

describe("the card", () => {
  const unfinished = () => {
    const value = finished();
    if (value.configuration?.status !== "ready") throw Error("no settings");
    value.configuration.settings.setup.journey.dismissed = false;
    return value;
  };
  it.each([
    ["a working setup", finished(), "status"],
    ["an unfinished setup", unfinished(), "steps"],
    ["a start", finished({ runtime: "starting" }), "progress"],
    ["a new session", finished({ independentSession: true }), "none"],
    ["a stopped engine", finished({ engine: "stopped" }), "none"],
    [
      "unread settings",
      finished({
        configuration: { status: "error", error: "CONFIG_RENAME_REQUIRED" },
      }),
      "problem",
    ],
  ] as const)("of %s is %s", (_, snapshot, kind) => {
    expect(cardOf(snapshot).kind).toBe(kind);
  });
});

it("names no attention where nothing needs it, and no empty activity", () => {
  expect(view(finished())).toMatchObject({
    held: null,
    limited: false,
    attention: null,
    recent: [],
  });
});
