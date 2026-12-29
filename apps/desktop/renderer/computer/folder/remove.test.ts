import { describe, expect, it } from "vitest";
import {
  folderWindow,
  secondFolderId,
} from "../../../../../tests/fixtures/folders";
import {
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../../../../../tests/fixtures/guided-onboarding";
import { removeFolder } from "./remove";

const REMOVE = "computer.remove-workspace";

function twoFolders() {
  const settings = guidedSettingsFixture();
  settings.computer.workspaces.push({
    ...structuredClone(settings.computer.workspaces[0]!),
    workspaceId: secondFolderId,
    root: "/tmp/second",
  });
  return folderWindow(settings);
}

describe("removing a folder", () => {
  it("checks the folders that remain once the removal has ended", async () => {
    const w = twoFolders();
    const held: [boolean, number][] = [];
    w.flow.subscribe(() => held.push([w.flow.busy, w.sent.length]));
    await removeFolder(w.port, secondFolderId);
    expect(w.sent).toEqual([REMOVE, "computer.guide-folder"]);
    expect(w.commands.at(-1)).toMatchObject({
      continues: "removal",
      previousRuntime: "b".repeat(64),
      workspaceId: fixtureWorkspaceId,
      folderIds: [fixtureWorkspaceId],
    });
    expect(held).toEqual([
      [true, 0],
      [false, w.sent.length],
    ]);
  });

  it("continues an offline removal without a runtime", async () => {
    const w = twoFolders();
    w.apply({ kind: "connector.stop" });
    await removeFolder(w.port, secondFolderId);
    expect(w.commands.at(-1)).toMatchObject({ continues: "removal" });
    expect(w.commands.at(-1)).not.toHaveProperty("previousRuntime");
  });

  it("is sent over an unconfirmed change, and checks nothing then", async () => {
    const w = twoFolders();
    w.answers["computer.guide-folder"] = () => null;
    await removeFolder(w.port, secondFolderId);
    expect(w.flow.unconfirmed).toBe(true);
    w.sent.length = 0;
    await removeFolder(w.port, fixtureWorkspaceId);
    expect(w.sent).toEqual([REMOVE]);
  });

  it("withdraws during a change and leaves its busy state alone", async () => {
    const w = twoFolders();
    w.flow.busy = true;
    await removeFolder(w.port, secondFolderId);
    expect(w.sent).toEqual([REMOVE]);
    expect(w.flow.busy).toBe(true);
    w.flow.busy = false;
    w.move({ configuration: { status: "unavailable" } });
    await removeFolder(w.port, secondFolderId);
    expect(w.sent).toEqual([REMOVE]);
  });

  it("withdraws from a stale row without guiding the changed scope", async () => {
    const w = twoFolders();
    const rendered = w.port.snapshot();
    w.save((next) => {
      next.computer.commands = "workspace";
    });
    await removeFolder({ ...w.port, rendered }, secondFolderId);
    expect(w.sent).toEqual([REMOVE]);
  });

  it("has nothing to check once the last folder is gone", async () => {
    const w = folderWindow();
    await removeFolder(w.port, fixtureWorkspaceId);
    expect(w.sent).toEqual([REMOVE]);
  });

  it.each<[string, (w: ReturnType<typeof twoFolders>) => void]>([
    ["he left the page", (w) => w.move({ destination: { area: "chat" } })],
    ["the build changed", (w) => w.move({ buildId: "b".repeat(64) })],
    [
      "the connection changed",
      (w) =>
        w.save((next) => {
          next.connectors.secureMcp.generation++;
        }),
    ],
    [
      "the generation advanced twice",
      (w) =>
        w.save((next) => {
          next.computer.generation++;
        }),
    ],
    [
      "another action ran",
      (w) => w.move({ intents: { "settings:general.update:": {} } }),
    ],
    [
      "the scope changed otherwise",
      (w) =>
        w.save((next) => {
          next.computer.workspaces[0]!.access = "write";
        }),
    ],
  ])("checks nothing where %s", async (_, moved) => {
    const w = twoFolders();
    w.answers[REMOVE] = () => {
      w.apply({ kind: REMOVE, workspaceId: secondFolderId });
      moved(w);
      return { state: "applied", code: null };
    };
    await removeFolder(w.port, secondFolderId);
    expect(w.sent).toEqual([REMOVE]);
    expect(w.flow.busy).toBe(false);
  });

  it("checks nothing after an unknown removal", async () => {
    const w = twoFolders();
    w.answers[REMOVE] = () => {
      w.apply({ kind: REMOVE, workspaceId: secondFolderId });
      return { state: "unknown", code: null };
    };
    await removeFolder(w.port, secondFolderId);
    expect(w.sent).toEqual([REMOVE]);
  });
});
