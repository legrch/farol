import { describe, expect, it } from "vitest";
import { folderWindow, pickId } from "../../../../../tests/fixtures/folders";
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
  it("adds the picked folder, checks it and puts the connection back", async () => {
    const w = folderWindow();
    await chooseFolder(w.port);
    expect(w.sent.slice(0, 4)).toEqual([
      PICK,
      ADD,
      "connector.stop",
      "computer.verify-workspace",
    ]);
    expect(w.sent.at(-1)).toBe("connector.start");
    expect(w.flow).toMatchObject({ busy: false, stopped: false });
  });

  it("asks nothing while a change runs or one is not confirmed", async () => {
    const w = folderWindow();
    w.flow.busy = true;
    await chooseFolder(w.port);
    w.flow.busy = false;
    w.answers["connector.stop"] = () => null;
    await chooseFolder(w.port);
    expect(w.flow.access.requiresReadback()).toBe(true);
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
    w.answers["computer.verify-workspace"] = () => ({
      state: "refused",
      code: null,
    });
    await chooseFolder(w.port);
    expect(w.sent).not.toContain("connector.start");
    expect(w.flow.stopped).toBe(true);
  });

  it("notes one that adding the folder itself stopped", async () => {
    const w = folderWindow();
    w.answers[ADD] = () => {
      w.apply({ kind: "connector.stop", resume: true });
      w.apply({ kind: ADD, selectionId: pickId, access: "read" });
      return { state: "applied", code: null };
    };
    w.answers["computer.verify-workspace"] = () => ({
      state: "refused",
      code: null,
    });
    await chooseFolder(w.port);
    expect(w.sent).not.toContain("connector.stop");
    expect(w.flow.stopped).toBe(true);
  });
});
