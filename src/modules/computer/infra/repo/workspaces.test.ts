import { expect, it } from "vitest";
import type { ApprovedProductWorkspace } from "../../../../pkg/product-settings/contract";
import { identityBoundWorkspaces } from "./workspaces";

it("leaves a workspace without a verified folder identity out", () => {
  const rootIdentity = { device: "1", inode: "2" };
  const bound = { workspaceId: "bound", rootIdentity };
  expect(
    identityBoundWorkspaces([
      { workspaceId: "old" },
      bound,
    ] as unknown as ApprovedProductWorkspace[]),
  ).toEqual([bound]);
});
