import { describe, expect, it, vi } from "vitest";
import type { AuthorityReply } from "../bridge/authority";
import {
  authorityFailure,
  changesComputerAuthority,
  createAuthorityCommands,
  type AuthorityCommand,
} from "./authority";

const failure = (error: string) => ({ ok: false, error }) as never;

describe("the owner's commands over the authority", () => {
  it("know the commands that change what the Computer authorizes", () => {
    for (const kind of [
      "computer.rename",
      "computer.add-workspace",
      "computer.verify-workspace",
      "computer.update-commands",
      "host.verify-codex",
      "host.remove-codex",
      "host.clear-codex-tasks",
    ])
      expect(changesComputerAuthority(kind)).toBe(true);
    for (const kind of [
      "computer.choose-workspace",
      "computer.apply-workspace-edit",
      "connector.start",
      "connector.stop",
      "connector.configure",
      "chatgpt.verify",
      "setup.progress",
    ])
      expect(changesComputerAuthority(kind)).toBe(false);
  });

  it.each([
    ["refused", "CONNECTOR_STOP_REQUIRED", "CONNECTOR_STOP_REQUIRED"],
    ["refused", "WORKSPACE_LIMIT_REACHED", "WORKSPACE_LIMIT_REACHED"],
    ["refused", "SETTINGS_REVISION_CONFLICT_X", "SETTINGS_UNAVAILABLE"],
    ["refused", undefined, "SETTINGS_UNAVAILABLE"],
    ["refused", "SETTINGS_WRITE_FAILED", "SETTINGS_CHANGE_NOT_SAVED"],
    ["unknown", "CONNECTOR_STOP_UNCONFIRMED", "CONNECTOR_STOP_UNCONFIRMED"],
    ["unknown", "SETTINGS_WRITE_FAILED", "SETTINGS_WRITE_FAILED"],
    ["unknown", undefined, "SETTINGS_WRITE_FAILED"],
    // Withdrawn after its stop was admitted: that is no plain busy.
    ["unknown", "AUTHORITY_CHANGE_IN_PROGRESS", "SETTINGS_WRITE_FAILED"],
    ["unknown", "SETTINGS_UNAVAILABLE", "SETTINGS_WRITE_FAILED"],
  ] as const)("show %s %s as %s", (status, code, shown) => {
    expect(authorityFailure({ status, code })).toBe(shown);
  });

  it("ask one change of the document as the command's own", async () => {
    const change = vi.fn(async (): Promise<AuthorityReply> => ({
      status: "refused",
      code: "CODEX_HOST_TASK_IN_PROGRESS",
    }));
    const commands = createAuthorityCommands({
      configuration: () => null,
      configurationFailure: failure,
      authority: { change },
    });
    const command = {
      kind: "computer.rename",
      name: "a",
    } as AuthorityCommand;
    await expect(
      commands.change(command, "rename", { name: "a" }, 7),
    ).resolves.toEqual({ ok: false, error: "CODEX_HOST_TASK_IN_PROGRESS" });
    expect(change).toHaveBeenCalledTimes(1);
    expect(change).toHaveBeenCalledWith(command, {
      change: {
        kind: "rename",
        now: expect.any(String),
        input: '{"name":"a"}',
        revision: "7",
      },
    });
  });
});
