import { expect, it } from "vitest";
import { folderRefusal } from "./refusals";

const said = (id: string, code: string) =>
  folderRefusal({ id, state: "refused", code });

it("tells a change of the folders, and no command that changes nothing", () => {
  const code = "AUTHORITY_CHANGE_IN_PROGRESS";
  expect(said("settings:computer.remove-workspace:one", code)).toContain(
    "another change in Farol",
  );
  expect(said("settings:computer.update-commands:", code)).toContain(
    "another change in Farol",
  );
  expect(said("settings:computer.verify-workspace:one", code)).toBeNull();
  expect(said("settings:computer.guide-folder:one", code)).toContain(
    "another change",
  );
  expect(said("settings:connector.start:", code)).toBeNull();
  expect(said("settings:computer.remove-workspace:one", "OTHER")).toBeNull();
});

it("tells an unfinished Stop to every command of the authority", () => {
  const code = "AUTHORITY_STOP_UNFINISHED";
  for (const id of [
    "settings:computer.guide-folder:one",
    "settings:host.select-codex:",
  ])
    expect(said(id, code)).toContain("an earlier change did not finish");
  expect(said("settings:connector.stop:", code)).toBeNull();
});
