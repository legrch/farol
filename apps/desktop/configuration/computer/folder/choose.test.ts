import { describe, expect, it } from "vitest";
import {
  fixture,
  done,
  workspaceId,
  operationId,
  type Reply,
} from "../../../../../tests/support/folder";

describe("choosing a folder", () => {
  it("drops the old pick before the picker and passes Go what was chosen", async () => {
    const f = fixture({
      pick: done({ selectionId: operationId, displayPath: "/work" }),
    });
    f.state.selected = {
      root: "/work",
      label: "work",
      rootIdentity: { device: "1", inode: "2" },
    };
    await expect(
      f.run({ kind: "computer.choose-workspace" }),
    ).resolves.toMatchObject({
      ok: true,
      evidence: {
        kind: "computer.workspace-pick",
        selectionId: operationId,
        displayPath: "/work",
      },
    });
    expect(f.asked).toEqual([
      { name: "discard", body: {} },
      {
        name: "pick",
        body: {
          picked: {
            answer: "chosen",
            root: "/work",
            label: "work",
            identity: { device: "1", inode: "2" },
          },
        },
      },
    ]);
  });

  it("adds by the pick Go keeps, or by a folder chosen at the add", async () => {
    const f = fixture({ change: done({ workspaceId, revision: "7" }) });
    await f.run({
      kind: "computer.add-workspace",
      selectionId: operationId,
      access: "write",
    });
    expect(f.selectedWorkspace).not.toHaveBeenCalled();
    await f.run({ kind: "computer.add-workspace" });
    expect(f.asked.map((call) => call.body)).toEqual([
      { add: { selectionId: operationId, access: "write" } },
      { add: { picked: { answer: "cancelled" } } },
    ]);
  });
});

describe("a folder command saved over access that is held", () => {
  const caveat = "SETTINGS_SAVED_ACCESS_HELD";
  const held: Reply = {
    status: "done",
    code: caveat,
    answer: { status: "done", code: caveat, workspaceId, revision: "7" },
  };

  it.each([undefined, "0", "9007199254740992"])(
    "does not infer an approval revision from settings for %s",
    async (revision) => {
      const f = fixture({ change: done({ workspaceId, revision }) });
      await expect(
        f.run({ kind: "computer.add-workspace", selectionId: operationId }),
      ).resolves.toMatchObject({ ok: false, error: "SETTINGS_WRITE_FAILED" });
      expect(f.asked).toHaveLength(1);
    },
  );

  it("shows a saved selection with its caveat", async () => {
    const f = fixture({ change: held });
    await expect(
      f.run({ kind: "computer.add-workspace", selectionId: operationId }),
    ).resolves.toMatchObject({
      ok: true,
      caveat,
      evidence: {
        kind: "computer.workspace-selection",
        workspaceId,
        revision: 7,
      },
    });
  });
});
