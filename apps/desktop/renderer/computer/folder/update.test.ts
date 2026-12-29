import { describe, expect, it } from "vitest";
import { folderWindow } from "../../../../../tests/fixtures/folders";
import { fixtureWorkspaceId } from "../../../../../tests/fixtures/guided-onboarding";
import { guideFolder, updateFolder } from "./update";

const GUIDE = "computer.guide-folder";

describe("updating a folder", () => {
  it("binds one operation to the displayed settings, excluding revision", async () => {
    const w = folderWindow();
    const settings = w.saved();
    const connector = settings.connectors.secureMcp;
    const plan = {
      access: "write",
      commands: "workspace",
      filePolicy: "approved-roots-v1",
      gitHistoryApproved: false,
    } as const;
    await updateFolder(w.port, fixtureWorkspaceId, plan);
    expect(w.sent).toEqual([GUIDE]);
    expect(w.commands[0]).toMatchObject({
      kind: GUIDE,
      ...plan,
      operationId: expect.any(String),
      workspaceId: fixtureWorkspaceId,
      folderIds: [fixtureWorkspaceId],
      buildId: w.port.snapshot().buildId,
      generation: settings.computer.generation,
      connectorGeneration: connector.generation,
      tunnelId: connector.tunnelId,
      credential: connector.credential,
      executableSha256: connector.tunnelClient!.executableSha256,
    });
    expect(w.commands[0]).not.toHaveProperty("revision");
    expect(w.commands[0]).not.toHaveProperty("continues");
    expect(w.commands[0]).not.toHaveProperty("previousRuntime");
    expect(w.flow).toMatchObject({ busy: false, stopped: false });
  });

  it("sends no command for an absent folder or unavailable scope", () => {
    const w = folderWindow();
    expect(guideFolder(w.port.snapshot(), "gone")).toBeNull();
    w.move({ configuration: null });
    expect(guideFolder(w.port.snapshot(), fixtureWorkspaceId)).toBeNull();
  });

  it("keeps local admission distinct from a missing result", async () => {
    const w = folderWindow();
    await updateFolder(
      {
        ...w.port,
        runClassified: async () => ({ state: "not-sent" }),
      },
      fixtureWorkspaceId,
    );
    expect(w.flow.unconfirmed).toBeFalsy();
    w.answers[GUIDE] = () => null;
    await updateFolder(w.port, fixtureWorkspaceId);
    await updateFolder(w.port, fixtureWorkspaceId, { access: "write" });
    await updateFolder(w.port, fixtureWorkspaceId, { commands: "workspace" });
    expect(w.sent).toEqual([GUIDE]);
    expect(w.flow.unconfirmed).toBe(true);
    await updateFolder(w.port, fixtureWorkspaceId, { access: "read" });
    await updateFolder(w.port, fixtureWorkspaceId, { commands: "none" });
    expect(w.commands.slice(1)).toMatchObject([
      { kind: GUIDE, access: "read" },
      { kind: GUIDE, commands: "none" },
    ]);
  });

  it("uses the operation's own stopped answer across page changes", async () => {
    const w = folderWindow();
    w.answers[GUIDE] = () => {
      w.apply({ kind: "connector.stop" });
      w.move({ destination: { area: "chat" } });
      return { state: "refused", code: null, leftStopped: true };
    };
    await updateFolder(w.port, fixtureWorkspaceId);
    expect(w.flow.stopped).toBe(true);
    delete w.answers[GUIDE];
    await updateFolder(w.port, fixtureWorkspaceId);
    expect(w.flow.stopped).toBe(false);
    expect(w.sent).toEqual([GUIDE, GUIDE]);
  });

  it("does not mistake another operation's answer for its own", async () => {
    const w = folderWindow();
    w.answers[GUIDE] = () => ({
      state: "refused",
      code: null,
      leftStopped: true,
    });
    const dispatch = w.port.runClassified;
    await updateFolder(
      {
        ...w.port,
        runClassified: async (command) => {
          const response = await dispatch(command);
          if (response.state !== "attempted" || !response.result?.guide)
            throw new Error("Missing operation");
          return {
            ...response,
            result: {
              ...response.result,
              guide: {
                ...response.result.guide,
                operationId: "another",
              },
            },
          };
        },
      },
      fixtureWorkspaceId,
    );
    expect(w.flow.stopped).toBeFalsy();
  });

  it("holds the window until the single command returns", async () => {
    const w = folderWindow();
    const first = updateFolder(w.port, fixtureWorkspaceId);
    await updateFolder(w.port, fixtureWorkspaceId, { access: "read" });
    await first;
    expect(w.sent).toEqual([GUIDE]);
  });
});
