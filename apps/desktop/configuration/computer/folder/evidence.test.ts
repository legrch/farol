import { describe, expect, it } from "vitest";
import type { FolderCommand } from "./commands";
import {
  preview,
  mutation,
  fixture,
  done,
  apply,
  workspaceId,
  operationId,
} from "../../../../../tests/support/folder";

describe("a guarded edit", () => {
  const prepare: FolderCommand = {
    kind: "computer.prepare-workspace-edit",
    workspaceId,
  };

  it("shows the preview Go keeps without opening a picker", async () => {
    const f = fixture({ prepare: done({ preview }) });
    await expect(f.run(prepare)).resolves.toMatchObject({
      evidence: {
        kind: "computer.workspace-edit-preview",
        operationId,
        bytes: 7,
      },
    });
    expect(f.pickedWorkspaceFile).not.toHaveBeenCalled();
    expect(f.state.previewed).toEqual({ operationId });
  });

  it("shows the outcome of an edit, observed and acknowledged by its operation", async () => {
    const f = fixture({
      apply: done({ offered: operationId, mutation }),
      observe: done({
        offered: operationId,
        mutation: { ...mutation, redelivered: true },
      }),
    });
    await expect(f.run(apply)).resolves.toMatchObject({
      offered: operationId,
      evidence: {
        kind: "computer.workspace-mutation",
        bytes: 6,
        beforeSha256: "a".repeat(64),
        afterSha256: "b".repeat(64),
        redelivered: false,
      },
    });
    await expect(
      f.run({ kind: "computer.observe-workspace-edit", operationId }),
    ).resolves.toMatchObject({
      offered: operationId,
      evidence: { redelivered: true },
    });
    await expect(
      f.run({ kind: "computer.ack-workspace-edit", operationId }),
    ).resolves.toMatchObject({ ok: true });
    expect(f.shapes).toEqual([]);
  });
});
