import { describe, expect, it, vi } from "vitest";
import type { AuthorityReply } from "../bridge/computer/authority";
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
    // Go refused the write, so nothing was saved.
    ["refused", "SETTINGS_WRITE_FAILED", "SETTINGS_CHANGE_NOT_SAVED"],
    // Done under that code saved the folder first, as a check which had its
    // identity saved does: that is known, and the check may be asked again.
    ["done", "SETTINGS_WRITE_FAILED", "SETTINGS_NOT_SAVED_FOLDER_SAVED"],
    ["unknown", "CONNECTOR_STOP_UNCONFIRMED", "CONNECTOR_STOP_UNCONFIRMED"],
    ["unknown", "SETTINGS_WRITE_FAILED", "SETTINGS_WRITE_FAILED"],
    ["unknown", undefined, "SETTINGS_WRITE_FAILED"],
    // Saved, and the earlier access may be served: its own word.
    [
      "unknown",
      "SETTINGS_SAVED_ACCESS_UNPROVEN",
      "SETTINGS_SAVED_ACCESS_UNPROVEN",
    ],
    // Neither saved nor marked: each keeps its own word.
    [
      "refused",
      "SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART",
      "SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART",
    ],
    [
      "unknown",
      "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART",
      "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART",
    ],
    // Withdrawn after its stop was admitted: that is no plain busy.
    ["unknown", "AUTHORITY_CHANGE_IN_PROGRESS", "SETTINGS_WRITE_FAILED"],
    ["unknown", "SETTINGS_UNAVAILABLE", "SETTINGS_WRITE_FAILED"],
  ] as const)("show %s %s as %s", (status, code, shown) => {
    expect(authorityFailure({ status, code })).toBe(shown);
  });

  it.each([
    ["stopped", { stopped: true }, "SETTINGS_NOT_SAVED_CONNECTION_STOPPED"],
    ["recorded", { recorded: true }, "SETTINGS_NOT_SAVED_CONNECTION_STOPPED"],
    ["neither", {}, "SETTINGS_CHANGE_NOT_SAVED"],
  ])("say what a refused write had %s before it", (_, done, shown) => {
    const answer = {
      status: "refused",
      code: "SETTINGS_WRITE_FAILED",
      ...done,
    } as NonNullable<AuthorityReply["answer"]>;
    expect(
      authorityFailure({
        status: "refused",
        code: "SETTINGS_WRITE_FAILED",
        answer,
      }),
    ).toBe(shown);
    // A restart that gives the access back is said before what was stopped.
    expect(
      authorityFailure({
        status: "refused",
        code: "SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART",
        answer,
      }),
    ).toBe("SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART");
    // Any other refusal keeps its own word.
    expect(
      authorityFailure({
        status: "refused",
        code: "WORKSPACE_NOT_FOUND",
        answer,
      }),
    ).toBe("WORKSPACE_NOT_FOUND");
  });

  // A success keeps what was not confirmed or recorded after the write.
  it.each([
    ["CONNECTOR_STOP_UNCONFIRMED", "CONNECTOR_STOP_UNCONFIRMED"],
    ["SETTINGS_SAVED_ACCESS_HELD", "SETTINGS_SAVED_ACCESS_HELD"],
    ["SOMETHING_ELSE", undefined],
    [undefined, undefined],
  ])("show a done %s", async (code, caveat) => {
    const commands = createAuthorityCommands({
      configuration: () =>
        ({
          snapshot: () => ({ status: "error", error: "SETTINGS_CORRUPT" }),
        }) as never,
      configurationFailure: failure,
      authority: {
        change: async (): Promise<AuthorityReply> => ({ status: "done", code }),
      },
    });
    const result = await commands.change(
      { kind: "computer.rename", name: "a" } as AuthorityCommand,
      "rename",
      { name: "a" },
    );
    expect(result.ok && result.caveat).toBe(caveat);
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
