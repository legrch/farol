import { expect, it } from "vitest";
import type { Intent } from "../../../../../src/ui/renderer/contract";
import { everyStepRefusal } from "./refusals";

const refused = (id: string, code: string): Intent => ({
  id,
  state: "refused",
  code,
});

it("tells an unfinished change by the command it refused", () => {
  const said = (id: string) =>
    everyStepRefusal(refused(id, "AUTHORITY_STOP_UNFINISHED"));
  expect(said("settings:connector.stop:")).toContain("Not disconnected");
  expect(said("settings:connector.save-and-connect:op")).toContain(
    "enter the key again",
  );
  expect(said("settings:connector.start:")).toContain("connect again");
  expect(said("settings:computer.update-access:one")).toBeNull();
});

it("tells the connection of the held change, and the change itself to make it again", () => {
  const code = "SETTINGS_CHANGE_NOT_SAVED";
  expect(
    everyStepRefusal(refused("settings:connector.start:", code)),
  ).toContain("Farol stopped serving your files");
  const change = refused("settings:computer.update-access:one", code);
  expect(everyStepRefusal(change)).toBe(
    "This change was not saved. Make it again.",
  );
  expect(everyStepRefusal({ ...change, state: "unknown" })).toBeNull();
});
