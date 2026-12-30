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

  it("reads a pending settings update once and accepts only the Add revision", async () => {
    for (const newer of [false, true]) {
      const w = folderWindow();
      const before = w.port.snapshot();
      let saved = before.configuration;
      w.answers[ADD] = () => {
        w.apply({ kind: ADD, selectionId: pickId, access: "read" });
        saved = w.port.snapshot().configuration;
        w.move({ configuration: before.configuration });
        return { state: "applied", code: null };
      };
      let reads = 0;
      await chooseFolder({
        ...w.port,
        refresh: async () => {
          reads++;
          w.move({ configuration: saved, evidence: null });
          if (newer)
            w.save((next) => {
              next.setup.hosts.visited = true;
            });
        },
      });
      expect(reads).toBe(1);
      expect(w.sent).toEqual(
        newer ? [PICK, ADD] : [PICK, ADD, "computer.guide-folder"],
      );
    }
  });

  it("checks a picked folder that was already approved", async () => {
    const w = folderWindow();
    const { workspaceId } = w.saved().computer.workspaces[0]!;
    const { computer } = w.saved();
    // The engine ends the connection, saves nothing over it and names the folder.
    w.answers[ADD] = () => {
      w.apply({ kind: "connector.stop" });
      w.move({
        evidence: {
          revision: w.saved().revision,
          value: {
            kind: "computer.workspace-selection",
            revision: w.saved().revision,
            workspaceId,
          },
        },
      });
      return { state: "applied", code: null };
    };
    await chooseFolder(w.port);
    expect(w.sent).toEqual([PICK, ADD, "computer.guide-folder"]);
    expect(w.commands.at(-1)).toMatchObject({
      workspaceId,
      generation: computer.generation,
      previousRuntime: "b".repeat(64),
    });
  });

  it("stops at the picker when the displayed connection went away", async () => {
    const w = folderWindow();
    w.answers[PICK] = () => {
      w.apply({ kind: "connector.stop" });
      w.apply({ kind: PICK });
      return { state: "applied", code: null };
    };
    await chooseFolder(w.port);
    expect(w.sent).toEqual([PICK]);
  });

  it("allows unrelated setup progress during the pick", async () => {
    const w = folderWindow();
    w.answers[PICK] = () => {
      w.save((next) => {
        next.setup.hosts.visited = true;
      });
      w.apply({ kind: PICK });
      return { state: "applied", code: null };
    };
    await chooseFolder(w.port);
    expect(w.sent).toEqual([PICK, ADD, "computer.guide-folder"]);
  });

  it.each(["policy", "tunnel", "grants", "generation", "extra folder"])(
    "does not inherit commands or resume over another change to %s during Add",
    async (change) => {
      const w = folderWindow();
      w.answers[ADD] = () => {
        w.apply({ kind: ADD, selectionId: pickId, access: "read" });
        w.save((next) => {
          if (change === "policy")
            next.computer.filePolicy = "approved-roots-v1";
          if (change === "tunnel")
            next.connectors.secureMcp.tunnelId = "different";
          if (change === "grants")
            next.computer.workspaces[0]!.gitHistoryApproved = true;
          if (change === "generation") next.computer.generation++;
          if (change === "extra folder")
            next.computer.workspaces.push({
              ...next.computer.workspaces[0]!,
              workspaceId: pickId,
              root: "/tmp/extra",
            });
        });
        w.move({
          evidence: {
            revision: w.saved().revision,
            value: {
              kind: "computer.workspace-selection",
              revision: w.saved().revision,
              workspaceId: secondFolderId,
            },
          },
        });
        return { state: "applied", code: null };
      };
      await chooseFolder(w.port);
      expect(w.sent).toEqual([PICK, ADD]);
    },
  );

  it("declines the picker from a stale row", async () => {
    const w = folderWindow();
    const rendered = w.port.snapshot();
    w.save((next) => {
      next.computer.commands = "workspace";
    });
    await chooseFolder({ ...w.port, rendered });
    expect(w.sent).toEqual([]);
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
    [
      "the command policy changed",
      (w) =>
        w.save((next) => {
          next.computer.commands = "workspace";
        }),
    ],
    [
      "the tunnel changed",
      (w) =>
        w.save((next) => {
          next.connectors.secureMcp.generation++;
        }),
    ],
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
              revision: w.saved().revision,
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
