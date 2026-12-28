import { expect, it } from "vitest";
import type { ApprovedProductWorkspace } from "../../../../../src/pkg/product-settings/contract";
import { guidedSettingsFixture } from "../../../../../tests/fixtures/guided-onboarding";
import { folderLimitNotice, folderLimitRefusal } from "./limit";

const folder = guidedSettingsFixture().computer.workspaces[0]!;
const folders = (
  count: number,
  change: Partial<ApprovedProductWorkspace> = {},
) => Array.from({ length: count }, () => ({ ...folder, ...change }));

it("tells the refusal of a full list, and no other", () => {
  expect(folderLimitRefusal("WORKSPACE_LIMIT_REACHED")).toBe(
    "Farol can hold 32 folders. Remove one first.",
  );
  expect(folderLimitRefusal("WORKSPACE_NOT_FOUND")).toBeNull();
  expect(folderLimitRefusal(null)).toBeNull();
});

it("says how many folders are over, and counts none without an identity", () => {
  expect(folderLimitNotice(folders(32))).toBeNull();
  expect(folderLimitNotice(folders(33))).toContain("Remove one first.");
  expect(folderLimitNotice(folders(35))).toContain("Remove 3 first.");
  const { rootIdentity: _, ...unbound } = folder;
  expect(folderLimitNotice([...folders(32), unbound])).toBeNull();
});

it("counts the excluded paths of all folders together", () => {
  const excluded = (count: number) => ({
    excludedPaths: Array.from({ length: count }, (_, index) => `p${index}`),
  });
  expect(folderLimitNotice(folders(2, excluded(16)))).toBeNull();
  expect(folderLimitNotice(folders(3, excluded(16)))).toContain(
    "32 excluded paths in all",
  );
});
