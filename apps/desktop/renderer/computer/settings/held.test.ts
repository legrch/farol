import { expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { changeHeld, heldSaid, savedCaveat } from "./held";

const snapshot = (configuration: object | null) =>
  ({ configuration }) as unknown as WindowSnapshot;
const held = (accessHeld?: string, accessStays?: object) =>
  snapshot({ status: "ready", accessHeld, accessStays });

it("says what a saved change left open only in the state that belongs to it", () => {
  const id = "settings:computer.update-access:one";
  const said = (state: "applied" | "unknown", code: string) =>
    savedCaveat({ id, state, code });
  expect(said("applied", "CONNECTOR_STOP_UNCONFIRMED")).toContain("Saved.");
  expect(said("unknown", "CONNECTOR_STOP_UNCONFIRMED")).toBeNull();
  expect(said("unknown", "SETTINGS_SAVED_ACCESS_UNPROVEN")).toContain("Saved,");
  expect(said("applied", "SETTINGS_SAVED_ACCESS_UNPROVEN")).toBeNull();
  expect(savedCaveat(null)).toBeNull();
});

it("calls a change held only where Go withholds access for it", () => {
  expect(changeHeld(held("SETTINGS_CHANGE_NOT_SAVED"))).toBe(true);
  expect(changeHeld(held("SETTINGS_SAVED_ACCESS_HELD"))).toBe(false);
  expect(changeHeld(snapshot(null))).toBe(false);
});

it("names what stays allowed where Farol knows it", () => {
  const code = "SETTINGS_CHANGE_NOT_SAVED";
  expect(heldSaid(held())).toBeNull();
  expect(heldSaid(held("SETTINGS_SAVED_ACCESS_HELD"))).toContain("Saved.");
  expect(heldSaid(held(code))).toContain("Look at the folders");
  expect(
    heldSaid(held(code, { allowed: "folder", folder: "Notes" })),
  ).toContain("The folder Notes is still allowed.");
  expect(
    heldSaid(held(code, { allowed: "writing", folder: "Notes" })),
  ).toContain("Writing in the folder Notes is still allowed.");
});
