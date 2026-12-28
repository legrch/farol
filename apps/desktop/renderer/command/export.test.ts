import { expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import { initial } from "../snapshot";
import { fencesNothing, supportExportAllowed } from "./export";

const id = "settings:support.export:";
const known: WindowSnapshot = { ...initial, buildId: "a".repeat(64) };
const of = (state: "pending" | "unknown") =>
  ({ id, state, code: null }) as const;

it("needs only a known build of a compatible window", () => {
  expect(supportExportAllowed(known, [])).toBe(true);
  expect(supportExportAllowed(initial, [])).toBe(false);
  expect(supportExportAllowed({ ...known, status: "incompatible" }, [])).toBe(
    false,
  );
});

it("waits for a pending export, not for an unknown one", () => {
  const over = (state: "pending" | "unknown") => [
    supportExportAllowed({ ...known, intents: { [id]: of(state) } }, []),
    supportExportAllowed(known, [of(state)]),
  ];
  expect(over("pending")).toEqual([false, false]);
  expect(over("unknown")).toEqual([true, true]);
});

it("holds nothing else up", () => {
  expect(fencesNothing(id)).toBe(true);
  expect(fencesNothing("settings:general.update:")).toBe(false);
});
