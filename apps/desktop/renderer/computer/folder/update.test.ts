import { describe, expect, it } from "vitest";
import { folderWindow } from "../../../../../tests/fixtures/folders";
import { fixtureWorkspaceId } from "../../../../../tests/fixtures/guided-onboarding";
import { STOP_INTENT } from "../../../../../src/ui/renderer/command-eligibility";
import { updateFolder } from "./update";

const VERIFY = "computer.verify-workspace";
const refused = () => ({ state: "refused" as const, code: null });

describe("updating a folder", () => {
  it("checks the folder around a stop of the connection", async () => {
    const w = folderWindow();
    await updateFolder(w.port, fixtureWorkspaceId);
    expect(w.sent).toEqual(["connector.stop", VERIFY, "connector.start"]);
    expect(w.flow).toMatchObject({ busy: false, stopped: false });
  });

  it("sends a grant only where nothing runs or is unconfirmed", async () => {
    const w = folderWindow();
    w.flow.busy = true;
    await updateFolder(w.port, fixtureWorkspaceId, { access: "read" });
    expect(w.sent).toEqual([]);
    w.flow.busy = false;
    w.answers["connector.stop"] = () => null;
    await updateFolder(w.port, fixtureWorkspaceId);
    w.sent.length = 0;
    await updateFolder(w.port, fixtureWorkspaceId, { access: "write" });
    await updateFolder(w.port, fixtureWorkspaceId, { commands: "workspace" });
    expect(w.sent).toEqual([]);
  });

  it("takes access away even where the check cannot run", async () => {
    const w = folderWindow();
    w.answers["connector.stop"] = () => null;
    await updateFolder(w.port, fixtureWorkspaceId);
    w.sent.length = 0;
    await updateFolder(w.port, fixtureWorkspaceId, { access: "read" });
    await updateFolder(w.port, fixtureWorkspaceId, { commands: "none" });
    expect(w.sent).toEqual([
      "computer.update-access",
      "computer.update-commands",
    ]);
  });

  it("takes access away once where the check asks for it", async () => {
    const w = folderWindow();
    w.save((next) => {
      next.computer.workspaces[0]!.access = "write";
    });
    await updateFolder(w.port, fixtureWorkspaceId, { access: "read" });
    expect(w.sent.filter((kind) => kind === "computer.update-access")).toEqual([
      "computer.update-access",
    ]);
  });

  it("notes a connection left stopped, unless he stopped it himself", async () => {
    const w = folderWindow();
    w.answers[VERIFY] = refused;
    await updateFolder(w.port, fixtureWorkspaceId);
    expect(w.flow.stopped).toBe(true);

    const his = folderWindow();
    his.answers[VERIFY] = () => {
      his.move({ intents: { [STOP_INTENT]: { state: "applied" } } });
      return refused();
    };
    await updateFolder(his.port, fixtureWorkspaceId);
    expect(his.flow.stopped).toBe(false);
  });

  it("keeps owing a connection that an earlier check left stopped", async () => {
    const w = folderWindow();
    w.answers[VERIFY] = refused;
    await updateFolder(w.port, fixtureWorkspaceId);
    delete w.answers[VERIFY];
    await updateFolder(w.port, fixtureWorkspaceId);
    expect(w.sent.at(-1)).toBe(VERIFY);
    expect(w.flow.stopped).toBe(true);
  });
});
