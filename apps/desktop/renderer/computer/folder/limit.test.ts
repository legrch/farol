import { expect, it } from "vitest";
import { folderLimitNotice, folderLimitRefusal } from "./limit";

const set = {
  identified: 32,
  exclusions: 32,
  folderLimit: 32,
  exclusionLimit: 32,
  addLimit: 40,
  commandChoices: [],
  commandsReady: false,
};

it("uses the saved list ceiling from the refusal", () => {
  const full = {
    id: "add",
    state: "refused",
    code: "WORKSPACE_LIMIT_REACHED",
  } as const;
  expect(folderLimitRefusal({ ...full, addLimit: set.addLimit })).toBe(
    "Farol can hold 40 folders. Remove one first.",
  );
  expect(folderLimitRefusal(full)).toBe(
    "The folder list is full. Remove one first.",
  );
  expect(
    folderLimitRefusal({ ...full, code: "WORKSPACE_NOT_FOUND" }),
  ).toBeNull();
  expect(folderLimitRefusal(null)).toBeNull();
});

it("uses the identified count and names the folder excess first", () => {
  expect(folderLimitNotice(undefined)).toBeNull();
  expect(folderLimitNotice(set)).toBeNull();
  expect(
    folderLimitNotice({ ...set, identified: 33, exclusions: 33 }),
  ).toContain("Remove one first.");
  expect(folderLimitNotice({ ...set, folderLimit: 29 })).toContain(
    "Remove 3 first.",
  );
});

it("uses the total exclusion limit from the same publication", () => {
  expect(folderLimitNotice({ ...set, exclusions: 33 })).toContain(
    "32 excluded paths in all",
  );
  expect(folderLimitNotice({ ...set, exclusionLimit: 24 })).toContain(
    "24 excluded paths in all",
  );
});
