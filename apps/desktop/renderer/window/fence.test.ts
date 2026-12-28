import { describe, expect, it } from "vitest";
import { initial } from "../snapshot";
import type { ChatHistoryContext } from "../../../../src/pkg/ipc/history";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import { readSuperseded, readUnavailable, sameOrBothAbsent } from "./fence";

const context: ChatHistoryContext = {
  profileId: "profile",
  backendGeneration: "gen-1",
};
const other: ChatHistoryContext = { ...context, backendGeneration: "gen-2" };
const snap = (patch: Partial<WindowSnapshot> = {}): WindowSnapshot => ({
  ...initial,
  status: "current",
  buildId: "build",
  chatHistoryContext: context,
  ...patch,
});
const revisions = { stale: 1, history: 3 };

describe("read availability", () => {
  it("needs a live, current window with a transport", () => {
    expect(readUnavailable(false, snap(), true)).toBe(false);
    expect(readUnavailable(true, snap(), true)).toBe(true);
    expect(readUnavailable(false, snap({ status: "stale" }), true)).toBe(true);
    expect(readUnavailable(false, snap(), false)).toBe(true);
  });
});

describe("readSuperseded", () => {
  const base = {
    disposed: false,
    before: snap(),
    now: snap(),
    context,
    captured: revisions,
    current: revisions,
  };
  it("holds while nothing the read was asked against has moved", () => {
    expect(readSuperseded(base)).toBe(false);
  });
  it.each([
    ["disposed", { disposed: true }],
    ["status", { now: snap({ status: "stale" }) }],
    ["stale revision", { current: { ...revisions, stale: 2 } }],
    ["history revision", { current: { ...revisions, history: 4 } }],
    ["build", { now: snap({ buildId: "other" }) }],
    ["context", { now: snap({ chatHistoryContext: other }) }],
    ["lost context", { now: snap({ chatHistoryContext: null }) }],
  ])("is superseded by %s", (_name, patch) => {
    expect(readSuperseded({ ...base, ...patch })).toBe(true);
  });
});

describe("sameOrBothAbsent", () => {
  it("treats two absent contexts as the same, unlike the context test", () => {
    expect(sameOrBothAbsent(null, null)).toBe(true);
    expect(sameOrBothAbsent(context, { ...context })).toBe(true);
    expect(sameOrBothAbsent(context, other)).toBe(false);
    expect(sameOrBothAbsent(context, null)).toBe(false);
  });
});
