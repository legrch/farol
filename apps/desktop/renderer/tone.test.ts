import { describe, expect, it } from "vitest";
import {
  connectionFacts,
  connectionState,
  connectionTone,
  connectionWords,
  type ConnectionFacts,
  type ConnectionState,
} from "./tone";

const running: ConnectionFacts = {
  runtime: "running",
  held: true,
  current: true,
  looking: false,
  transport: "recent_transport",
};

describe("the one reading of the connection", () => {
  it.each<[string, Partial<ConnectionFacts>, ConnectionState]>([
    ["a recent poll", {}, "connected"],
    ["no poll yet", { transport: "unobserved" }, "connected"],
    ["no observation at all", { transport: null }, "connected"],
    ["a health check", { transport: "checking" }, "connected"],
    ["reconnecting", { transport: "reconnecting" }, "needs-attention"],
    ["an unreached server", { transport: "unavailable" }, "needs-attention"],
    ["a refused key", { transport: "action_required" }, "needs-attention"],
    ["a stopped transport", { transport: "stopped" }, "needs-attention"],
    [
      "a live runtime that is not this one's",
      { current: false, held: false },
      "none",
    ],
    ["a saved runtime nothing runs", { runtime: "stopped" }, "not-connected"],
    [
      "the same over a failed transport",
      { runtime: "stopped", transport: "stopped" },
      "not-connected",
    ],
    ["the launch before Go", { runtime: "restoring" }, "connecting-again"],
    [
      "Go giving it back over anything",
      {
        runtime: "resuming",
        held: false,
        current: false,
        transport: "stopped",
      },
      "connecting-again",
    ],
    [
      "a first start that has not reported",
      { runtime: "restoring", held: false, current: false },
      "none",
    ],
    [
      "a check with nothing running",
      { runtime: "stopped", held: false, current: false, looking: true },
      "checking",
    ],
    [
      "nothing saved, nothing running",
      { runtime: "stopped", held: false, current: false, transport: null },
      "none",
    ],
  ])("reads %s", (_, over, state) => {
    expect(connectionState({ ...running, ...over })).toBe(state);
  });

  it.each<[ConnectionState, string, string]>([
    ["connected", "calm", "Connected"],
    ["connecting-again", "checking", "Connecting again…"],
    ["checking", "checking", "Checking connection…"],
    ["not-connected", "attention", "Not connected"],
    ["needs-attention", "attention", "Connection needs attention"],
    ["none", "attention", "Not connected"],
  ])("says %s as %s: %s", (state, tone, words) => {
    expect(connectionTone(state)).toBe(tone);
    expect(connectionWords[state]).toBe(words);
  });
});

describe("connectionFacts", () => {
  const inputs = {
    runtime: "stopped",
    saved: "ready",
    current: false,
    limited: false,
    checking: true,
    transport: null,
  } as const;

  it.each<[string, object, boolean, boolean]>([
    ["a check does not bring a stopped connection back", {}, true, false],
    ["nothing is held", { saved: undefined }, false, true],
    ["a saved connection on its way", { runtime: "restoring" }, true, true],
    ["a limited session checks nothing", { limited: true }, false, false],
    ["an unreachable one is held", { saved: "unreachable" }, true, false],
  ])("%s", (_, over, held, looking) => {
    expect(connectionFacts({ ...inputs, ...over })).toMatchObject({
      held,
      looking,
    });
  });
});
