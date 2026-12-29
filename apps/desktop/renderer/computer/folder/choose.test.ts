import { describe, expect, it } from "vitest";
import {
  folderWindow,
  pickId,
  secondFolderId,
} from "../../../../../tests/fixtures/folders";
import { chooseFolder } from "./choose";

const PICK = "computer.choose-workspace";
const ADD = "computer.add-workspace";

/** A window whose picker answers after `moved` has changed something else. */
function picking(moved: (w: ReturnType<typeof folderWindow>) => void) {
  const w = folderWindow();
  w.answers[PICK] = () => {
    w.apply({ kind: PICK });
    moved(w);
    return { state: "applied", code: null };
  };
  return w;
}

describe("choosing a folder", () => {
  it("guides the picked folder with the saved scope after Add", async () => {
    const w = folderWindow();
    await chooseFolder(w.port);
    expect(w.sent).toEqual([PICK, ADD, "computer.guide-folder"]);
    expect(w.commands.at(-1)).toMatchObject({
      continues: "addition",
      previousRuntime: "b".repeat(64),
      workspaceId: secondFolderId,
      folderIds: w
        .saved()
        .computer.workspaces.map((item) => item.workspaceId)
        .sort(),
      generation: w.saved().computer.generation,
    });
    expect(w.commands.at(-1)).not.toHaveProperty("commands");
    expect(w.flow).toMatchObject({ busy: false, stopped: false });
  });

  it("uses the connection immediately before Add, even if it stopped during the pick", async () => {
    const w = folderWindow();
    w.answers[PICK] = () => {
      w.apply({ kind: "connector.stop" });
      w.apply({ kind: PICK });
      return { state: "applied", code: null };
    };
    await chooseFolder(w.port);
    expect(w.commands.at(-1)).toMatchObject({ continues: "addition" });
    expect(w.commands.at(-1)).not.toHaveProperty("previousRuntime");
  });

  it("asks nothing while a change runs or one is not confirmed", async () => {
    const w = folderWindow();
    w.flow.busy = true;
    await chooseFolder(w.port);
    w.flow.busy = false;
    w.answers["computer.guide-folder"] = () => null;
    await chooseFolder(w.port);
    expect(w.flow.unconfirmed).toBe(true);
    const sent = w.sent.length;
    await chooseFolder(w.port);
    expect(w.sent).toHaveLength(sent);
  });

  it.each<[string, (w: ReturnType<typeof folderWindow>) => void]>([
    ["he left the page", (w) => w.move({ destination: { area: "chat" } })],
    ["the build changed", (w) => w.move({ buildId: "b".repeat(64) })],
    ["the settings moved on", (w) => w.save(() => {})],
    ["the pick was replaced", (w) => w.move({ evidence: null })],
    [
      "another action ran",
      (w) => w.move({ intents: { "settings:general.update:": {} } }),
    ],
    [
      "the settings are gone",
      (w) => w.move({ configuration: { status: "unavailable" } }),
    ],
  ])("adds nothing where %s during the pick", async (_, moved) => {
    const w = picking(moved);
    await chooseFolder(w.port);
    expect(w.sent).toEqual([PICK]);
    expect(w.flow.busy).toBe(false);
  });

  it("adds nothing where the pick was cancelled or is not new", async () => {
    const w = folderWindow();
    w.answers[PICK] = () => ({ state: "refused", code: null });
    await chooseFolder(w.port);
    w.move({
      evidence: {
        revision: 1,
        value: { kind: "computer.workspace-pick", selectionId: pickId },
      },
    });
    w.answers[PICK] = () => ({ state: "applied", code: null });
    await chooseFolder(w.port);
    expect(w.sent).toEqual([PICK, PICK]);
  });

  it("checks nothing where the folder was not added as asked", async () => {
    const w = folderWindow();
    const said = async (add: () => void, state: "applied" | "unknown") => {
      w.answers[ADD] = () => {
        add();
        return { state, code: null };
      };
      w.sent.length = 0;
      await chooseFolder(w.port);
      expect(w.sent).toEqual([PICK, ADD]);
    };
    await said(() => {}, "applied");
    await said(() => {}, "unknown");
    // A selection of a folder that the settings do not hold.
    await said(
      () =>
        w.move({
          evidence: {
            revision: w.saved().revision,
            value: {
              kind: "computer.workspace-selection",
              workspaceId: pickId,
            },
          },
        }),
      "applied",
    );
    expect(w.flow.busy).toBe(false);
  });

  it("notes a connection that the check left stopped", async () => {
    const w = folderWindow();
    w.answers["computer.guide-folder"] = () => ({
      leftStopped: true,
      state: "refused",
      code: null,
    });
    await chooseFolder(w.port);
    expect(w.sent).toEqual([PICK, ADD, "computer.guide-folder"]);
    expect(w.flow.stopped).toBe(true);
  });
});
