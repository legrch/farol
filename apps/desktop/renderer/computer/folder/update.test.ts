import { describe, expect, it } from "vitest";
import { folderWindow } from "../../../../../tests/fixtures/folders";
import { fixtureWorkspaceId } from "../../../../../tests/fixtures/guided-onboarding";
import { disconnectFolders, flowResumes, folderSetup } from "./flow";
import { removeFolder } from "./remove";
import { guideFolder, updateFolder } from "./update";

const GUIDE = "computer.guide-folder";

describe("updating a folder", () => {
  it("binds one operation to the displayed settings, excluding revision", async () => {
    const w = folderWindow();
    const settings = w.saved();
    settings.computer.commandGeneration = 7;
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
      previousCommands: settings.computer.commands,
      commandGeneration: 7,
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

  it("binds the guide to the app Go selected", () => {
    const w = folderWindow();
    const snapshot = w.port.snapshot();
    const configuration = snapshot.configuration;
    if (configuration?.status !== "ready" || !configuration.assessment)
      throw new Error("Missing assessment");
    const shown = {
      ...snapshot,
      configuration: {
        ...configuration,
        assessment: { ...configuration.assessment, selectedApp: "Chosen" },
      },
    };
    expect(guideFolder(shown, fixtureWorkspaceId)?.selectedApp).toBe("Chosen");
    expect(
      guideFolder(
        {
          ...snapshot,
          configuration: { ...configuration, assessment: undefined },
        },
        fixtureWorkspaceId,
      ),
    ).toBeNull();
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

  it("keeps all three withdrawals open while the original guide owns the window", async () => {
    const w = folderWindow();
    let finish!: () => void;
    const waiting = new Promise<void>((done) => {
      finish = done;
    });
    const first = updateFolder(
      {
        ...w.port,
        runClassified: async (command) => {
          const reply = await w.port.runClassified(command);
          await waiting;
          return reply;
        },
      },
      fixtureWorkspaceId,
    );
    await updateFolder(w.port, fixtureWorkspaceId, { access: "write" });
    await updateFolder(w.port, fixtureWorkspaceId, { access: "read" });
    await updateFolder(w.port, fixtureWorkspaceId, { commands: "none" });
    await removeFolder(w.port, fixtureWorkspaceId);
    expect(w.flow.busy).toBe(true);
    expect(flowResumes(w.facade)).toBe(true);
    expect(w.sent).toEqual([GUIDE, GUIDE, GUIDE, "computer.remove-workspace"]);
    finish();
    await first;
    expect(w.flow.busy).toBe(false);
  });

  it.each(["before", "after"] as const)(
    "remembers a lost guide across remount and honors Disconnect %s its read",
    async (when) => {
      const w = folderWindow();
      w.answers[GUIDE] = () => {
        w.apply({ kind: "connector.stop" });
        return null;
      };
      await updateFolder(w.port, fixtureWorkspaceId);
      const command = w.commands[0];
      if (command?.kind !== GUIDE) throw Error("Missing guide");
      const id = "settings:computer.guide-folder:" + fixtureWorkspaceId;
      const lost = {
        id,
        state: "unknown",
        code: null,
        guideOperationId: command.operationId,
      };
      w.move({ intents: { [id]: lost }, destination: { area: "chat" } });
      const remounted = folderSetup(w.facade);
      expect(remounted.unconfirmed).toBe(true);
      expect(flowResumes(w.facade)).toBe(true);
      if (when === "before") disconnectFolders(remounted);
      const observed = {
        ...lost,
        savedValueRead: true,
        guide: {
          operationId: command.operationId,
          state: "failed",
          step: "verify",
          leftStopped: true,
          reconnected: false,
        },
      };
      w.move({ intents: { [id]: observed } });
      expect(remounted.unconfirmed).toBe(false);
      expect(remounted.stopped).toBe(when === "after");
      expect(flowResumes(w.facade)).toBe(false);
      disconnectFolders(remounted);
      w.move({ intents: { [id]: observed } });
      expect(remounted.stopped).toBe(false);
      expect(w.sent).toEqual([GUIDE]);
    },
  );

  it("preserves the original answer when Go was busy with it", async () => {
    const w = folderWindow();
    w.answers[GUIDE] = () => {
      w.apply({ kind: "connector.stop" });
      return { state: "refused", code: null, leftStopped: true };
    };
    const first = updateFolder(w.port, fixtureWorkspaceId);
    await updateFolder(
      {
        ...w.port,
        runClassified: async (command) => {
          const reply = await w.port.runClassified(command);
          if (reply.state !== "attempted" || !reply.result?.guide)
            throw Error("Missing guide");
          return {
            ...reply,
            result: {
              ...reply.result,
              guide: {
                ...reply.result.guide,
                state: "busy",
                leftStopped: false,
              },
            },
          };
        },
      },
      fixtureWorkspaceId,
      { access: "read" },
    );
    await first;
    expect(w.flow.stopped).toBe(true);
  });

  it("clears an unknown command write only on its own saved observation", async () => {
    const w = folderWindow();
    const id = "settings:computer.guide-folder:" + fixtureWorkspaceId;
    const unknown = (operationId: string) =>
      ({
        id,
        state: "unknown",
        code: null,
        guideOperationId: operationId,
        guide: {
          operationId,
          state: "unknown",
          step: "commands",
          leftStopped: false,
          reconnected: false,
        },
      }) as const;
    await updateFolder(
      {
        ...w.port,
        runClassified: async (command) => {
          if (command.kind !== GUIDE) throw Error("Missing guide");
          return { state: "attempted", result: unknown(command.operationId) };
        },
      },
      fixtureWorkspaceId,
      { commands: "full" },
    );
    const operationId = w.flow.unconfirmedCommands;
    expect(operationId).toBeTruthy();
    if (!operationId) throw Error("Missing grant");
    const observe = (op: string) =>
      w.move({
        intents: {
          [id]: { ...unknown(op), savedValueRead: true },
        },
      });
    observe("other");
    expect(w.flow.unconfirmedCommands).toBe(operationId);
    observe(operationId);
    expect(w.flow.unconfirmedCommands).toBeUndefined();
    expect(w.flow.unconfirmed).toBe(false);
  });

  it.each([
    ["full", "verify", false],
    ["full", "check", false],
    ["full", "start", false],
    ["full", "commands", true],
    ["workspace", "verify", true],
  ] as const)(
    "after %s, an unknown %s leaves the command access unconfirmed: %s",
    async (commands, step, unconfirmed) => {
      const w = folderWindow();
      await updateFolder(
        {
          ...w.port,
          runClassified: async (command) => {
            if (command.kind !== GUIDE) throw Error("Missing guide");
            const { operationId } = command;
            return {
              state: "attempted",
              result: {
                id: "settings:computer.guide-folder:" + fixtureWorkspaceId,
                state: "unknown",
                code: unconfirmed ? null : "SETTINGS_SAVED_NOT_RESTORED",
                guideOperationId: operationId,
                guide: {
                  operationId,
                  state: "unknown",
                  step,
                  leftStopped: true,
                  reconnected: false,
                },
              },
            };
          },
        },
        fixtureWorkspaceId,
        { commands },
      );
      expect(Boolean(w.flow.unconfirmedCommands)).toBe(unconfirmed);
      expect(Boolean(w.flow.unconfirmed)).toBe(unconfirmed);
    },
  );

  it("settles both lost operations while only the latest can name the stop", async () => {
    const w = folderWindow();
    w.answers[GUIDE] = () => null;
    await updateFolder(w.port, fixtureWorkspaceId);
    await updateFolder(w.port, fixtureWorkspaceId, { access: "read" });
    w.apply({ kind: "connector.stop" });
    const observe = (index: number, leftStopped: boolean) => {
      const command = w.commands[index];
      if (command?.kind !== GUIDE) throw Error("Missing guide");
      const operationId = command.operationId;
      w.move({
        intents: {
          [operationId]: {
            id: operationId,
            state: "unknown",
            code: null,
            guideOperationId: operationId,
            savedValueRead: true,
            guide: {
              operationId,
              state: "failed",
              step: "verify",
              leftStopped,
              reconnected: false,
            },
          },
        },
      });
    };
    observe(1, true);
    expect(w.flow.unconfirmed).toBe(true);
    observe(0, false);
    expect(w.flow.unconfirmed).toBe(false);
    expect(w.flow.stopped).toBe(true);
  });
});
