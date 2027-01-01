import { describe, expect, it } from "vitest";
import { ProductConfigurationResultSchema } from "../../../ipc/configuration/contract";
import { configurationEffect } from "../../../ipc/configuration/result";
import type { FolderCommand } from "./commands";
import {
  fixture,
  every,
  workspaceId,
  operationId,
} from "../../../../../tests/support/folder";

describe("a folder command", () => {
  it("reads a write Go refused as not saved", async () => {
    const f = fixture(
      every({ status: "refused", code: "SETTINGS_WRITE_FAILED" }),
    );
    await expect(
      f.run({ kind: "computer.choose-workspace" }),
    ).resolves.toMatchObject({ ok: false, error: "SETTINGS_NOT_SAVED" });
  });

  it("shows Go's code, and a code the window has none for as unavailable", async () => {
    const f = fixture({
      discard: [
        { status: "refused", code: "WORKSPACE_NOT_FOUND" },
        { status: "refused", code: "a_new_code" },
        { status: "unknown", code: "a_new_code" },
      ],
    });
    const choose = () => f.run({ kind: "computer.choose-workspace" });
    await expect(choose()).resolves.toMatchObject({
      error: "WORKSPACE_NOT_FOUND",
    });
    await expect(choose()).resolves.toMatchObject({
      error: "SETTINGS_UNAVAILABLE",
    });
    await expect(choose()).resolves.toMatchObject({
      error: "SETTINGS_UNAVAILABLE",
    });
  });
});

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

  it.each([
    ["access", "SETTINGS_CHANGE_NOT_SAVED"],
    ["commands", "SETTINGS_CHANGE_NOT_SAVED"],
    ["policy", "SETTINGS_CHANGE_NOT_SAVED"],
    ["git", "SETTINGS_CHANGE_NOT_SAVED"],
    ["verify", "SETTINGS_NOT_SAVED_FOLDER_SAVED"],
    ["check", "SETTINGS_NOT_SAVED_FOLDER_SAVED"],
  ])("reports exactly what was saved at %s", async (step, error) => {
    const code = "SETTINGS_WRITE_FAILED";
    const f = fixture({
      guide: {
        status: "done",
        code,
        answer: { ...answer, status: "done", state: "failed", step, code },
      },
    });
    const result = await f.run(command);
    expect(ProductConfigurationResultSchema.parse(result)).toMatchObject({
      ok: false,
      error,
      guide: { operationId, state: "failed", step, code },
    });
  });

  const full = {
    ...command,
    commands: "full" as const,
    previousCommands: "none" as const,
    commandGeneration: 0,
    gitHistoryApproved: undefined,
  };
  it.each([
    ["a refused check", "failed", "check", "PROCESS_UNAVAILABLE", "refused"],
    [
      "a lost verification",
      "unknown",
      "verify",
      "SETTINGS_WRITE_FAILED",
      "unknown",
    ],
    [
      "a changed scope",
      "changed",
      "check",
      "WORKSPACE_ROOT_CHANGED",
      "refused",
    ],
    ["a failed start", "failed", "start", "CONNECTOR_START_FAILED", "refused"],
  ] as const)(
    "never calls a saved Full unchanged after %s",
    async (_name, state, step, code, effect) => {
      const reply = {
        status: "done" as const,
        code,
        answer: { ...answer, status: "done", state, step, code, saved: true },
      };
      const f = fixture({ guide: reply, "guide.observe": reply });
      const told = {
        ok: false,
        error: "SETTINGS_SAVED_NOT_RESTORED",
        guide: { state, step, code },
      };
      const first = ProductConfigurationResultSchema.parse(await f.run(full));
      expect(first).toMatchObject(told);
      expect(configurationEffect(first)).toBe(effect);
      // A fresh window knows only what the observation says.
      const fresh = fixture({ "guide.observe": reply });
      await expect(
        fresh.run({
          kind: "computer.guide-folder",
          observe: true,
          operationId,
          workspaceId,
        }),
      ).resolves.toMatchObject(told);
      expect(f.asked.filter(({ name }) => name === "guide")).toHaveLength(1);
    },
  );

  it("keeps the ordinary reason for a Full that was not written", async () => {
    const code = "SETTINGS_WRITE_FAILED";
    const f = fixture({
      guide: {
        status: "done",
        code,
        answer: {
          ...answer,
          status: "done",
          state: "unknown",
          step: "commands",
          code,
        },
      },
    });
    await expect(f.run(full)).resolves.toMatchObject({ error: code });
  });
});
