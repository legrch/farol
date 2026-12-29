import { expect, it } from "vitest";
import { initial } from "../../window/snapshot";
import {
  anyStopUnconfirmed,
  FLOW_STOP_INTENT,
  isStop,
  STOP_INTENT,
  unconfirmedStop,
} from "./stop";

const lost = (id: string) => ({ id, state: "unknown", code: null }) as const;

it("knows the owner's Stop and the folder flow's, and no other", () => {
  expect([STOP_INTENT, FLOW_STOP_INTENT].map(isStop)).toEqual([true, true]);
  expect(isStop("settings:connector.start:")).toBe(false);
  expect(isStop(undefined)).toBe(false);
  expect(unconfirmedStop(lost("settings:connector.start:"))).toBe(false);
});

it.each([STOP_INTENT, FLOW_STOP_INTENT])(
  "finds %s unconfirmed in the window",
  (id) => {
    const over = (state: "unknown" | "applied") =>
      anyStopUnconfirmed({
        ...initial,
        intents: { [id]: { ...lost(id), state } },
      });
    expect(over("unknown")).toBe(true);
    expect(over("applied")).toBe(false);
  },
);
