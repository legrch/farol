import { describe, expect, it } from "vitest";
import type { FolderCommand } from "./commands";
import {
  fixture,
  done,
  workspaceId,
  operationId,
} from "../../../../../tests/support/folder";

describe("one guided folder change", () => {
  const command: Extract<FolderCommand, { kind: "computer.guide-folder" }> = {
    kind: "computer.guide-folder",
    operationId,
    workspaceId,
    generation: 7,
    connectorGeneration: 3,
    folderIds: [workspaceId],
    buildId: "a".repeat(64),
    credential: "missing",
    gitHistoryApproved: false,
  };
  const answer = {
    operationId,
    workspaceId,
    reconnected: false,
    leftStopped: false,
    saved: false,
  };

  it("keeps the operation receipt open on loss until a matching read confirms the save", async () => {
    const f = fixture({
      guide: { status: "unknown", gone: true },
      "guide.observe": done({ ...answer, state: "done" }),
    });
    await expect(
      f.run({
        ...command,
        commands: "workspace",
        previousCommands: "none",
        commandGeneration: 7,
      }),
    ).resolves.toMatchObject({
      ok: false,
      error: "SETTINGS_WRITE_FAILED",
    });
    expect(f.authority.unanswered().body.operations).toMatchObject([
      {
        guide: {
          operationId,
          gitHistoryApproved: false,
          previousCommands: "none",
          commandGeneration: "7",
        },
      },
    ]);
    await f.run({
      kind: "computer.guide-folder",
      observe: true,
      operationId,
      workspaceId,
    });
    expect(f.authority.unanswered().body.operations).toMatchObject([
      { receipt: { guide: { operationId, state: "done" } } },
    ]);
    expect(f.log).toEqual(["guide", "refresh", "guide.observe"]);
  });
  it.each(["running", "unknown", "done"])(
    "only reads a %s guide on refresh",
    async (state) => {
      const f = fixture({ "guide.observe": done({ ...answer, state }) });
      const result = await f.run({
        kind: "computer.guide-folder",
        observe: true,
        operationId,
        workspaceId,
      });
      expect(f.log).toEqual(["guide.observe"]);
      expect(f.asked[0]!.body).toEqual({ operationId });
      expect(f.link.ask.mock.calls[0]![3]).toMatchObject({ effect: false });
      if (state === "running") expect(result.guide).toBeUndefined();
      else expect(result.guide).toMatchObject({ operationId, state });
    },
  );

  it("passes the acknowledged change and its pre-change runtime to the guide", async () => {
    const f = fixture({ guide: done({ ...answer, state: "done" }) });
    const continuation = {
      continues: "removal",
      previousRuntime: "b".repeat(64),
    } as const;
    await f.run({ ...command, ...continuation });
    expect(f.asked[0]!.body).toMatchObject(continuation);
    expect(f.shapes).toEqual([]);
  });

  it("observes an uncertain submission on the same core without submitting twice", async () => {
    const f = fixture({
      guide: { status: "unknown" },
      "guide.observe": [
        done({ ...answer, state: "running" }),
        done({ ...answer, state: "done", reconnected: true }),
      ],
    });
    await expect(f.run(command)).resolves.toMatchObject({
      ok: true,
      guide: { operationId, state: "done", reconnected: true },
    });
    expect(f.log).toEqual([
      "guide",
      "guide.observe",
      "guide.observe",
      "refresh",
    ]);
    expect(f.asked[0]!.body).toMatchObject({
      operationId,
      generation: "7",
      connectorGeneration: "3",
      gitHistoryApproved: false,
    });
    expect(f.shapes).toEqual([]);
    expect(f.link.ask.mock.calls[0]![3]).toMatchObject({
      effect: true,
      operationId,
    });
    expect(f.link.ask.mock.calls[1]![3]).toMatchObject({ effect: false });
    expect(f.asked[1]!.body).toEqual({ operationId });
  });

  it("refreshes after a lost observation and reports uncertainty", async () => {
    const f = fixture({
      guide: done({ ...answer, state: "running" }),
      "guide.observe": { status: "unknown" },
    });
    const lost = await f.run(command);
    expect(lost).toMatchObject({ ok: false, error: "SETTINGS_WRITE_FAILED" });
    expect(lost).not.toHaveProperty("guide");
    expect(f.log).toEqual(["guide", "guide.observe", "refresh"]);
  });

  it("keeps an admission conflict and the engine's stop notice", async () => {
    const code = "AUTHORITY_CHANGE_IN_PROGRESS";
    const f = fixture({
      guide: {
        status: "done",
        code,
        answer: {
          ...answer,
          status: "done",
          state: "busy",
          code,
          leftStopped: true,
        },
      },
    });
    await expect(f.run(command)).resolves.toMatchObject({
      ok: false,
      error: code,
      guide: { operationId, state: "busy", leftStopped: true, code },
    });
    expect(f.log).toEqual(["guide", "refresh"]);
  });

  it("does not observe another operation or a replacement core", async () => {
    for (const guide of [
      done({ ...answer, operationId: "another", state: "done" }),
      { status: "unknown" as const, gone: true as const },
    ]) {
      const f = fixture({ guide });
      const lost = await f.run(command);
      expect(lost).toMatchObject({ ok: false, error: "SETTINGS_WRITE_FAILED" });
      expect(lost).not.toHaveProperty("guide");
      expect(f.log).toEqual(["guide", "refresh"]);
    }
  });
});
