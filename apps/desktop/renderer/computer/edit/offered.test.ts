import { expect, it } from "vitest";
import type { Intent } from "../../contract/intent";
import { acknowledgeable, observable, stateLabel } from "./offered";

type State = Intent["state"] | undefined;

const held = (
  status: "current" | "stale",
  observation: State,
  acknowledgement: State,
) => ({
  status,
  intents: Object.fromEntries(
    (
      [
        ["observe:one", observation],
        ["ack:one", acknowledgement],
      ] as const
    ).flatMap(([id, state]) =>
      state ? [[id, { id, state, code: null }]] : [],
    ),
  ),
});

it.each([
  ["current", undefined, undefined, true, true],
  ["stale", undefined, undefined, false, false],
  ["current", "pending", undefined, false, false],
  ["current", "unknown", undefined, false, true],
  ["current", "refused", undefined, true, true],
  ["current", undefined, "pending", false, false],
  ["current", undefined, "unknown", true, false],
  ["current", "applied", "applied", true, true],
] as const)(
  "over a %s window, observation %s and acknowledgement %s",
  (status, observation, acknowledgement, observe, record) => {
    const window = held(status, observation, acknowledgement);
    expect(observable(window, "one")).toBe(observe);
    expect(acknowledgeable(window, "one")).toBe(record);
  },
);

it.each([
  [undefined, "Not observed in this window"],
  ["unknown", "Outcome unknown"],
  ["pending", "Checking…"],
  ["refused", "Refused"],
  ["applied", "Confirmed"],
] as const)("names a %s result", (state, label) => {
  expect(stateLabel(state && { id: "one", state, code: null })).toBe(label);
});
