import { describe, expect, it, vi } from "vitest";
import type { AuthorityReply } from "../../bridge/computer/authority";
import {
  authorityFailure,
  changesComputerAuthority,
  createAuthorityCommands,
  type AuthorityCommand,
  type CodexCommand,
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
      code: "CONNECTOR_STOP_REQUIRED",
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
    ).resolves.toEqual({ ok: false, error: "CONNECTOR_STOP_REQUIRED" });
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

  const snapshot = { status: "error", error: "SETTINGS_CORRUPT" } as const;
  const checking = (reply: AuthorityReply) => {
    const change = vi.fn(async () => reply);
    const commands = createAuthorityCommands({
      configuration: () => ({ snapshot: () => snapshot }) as never,
      configurationFailure: failure,
      authority: { change },
    });
    return { change, commands };
  };
  const command = {
    kind: "host.select-codex",
  } as unknown as CodexCommand;
  const evidence = {
    version: "0.153.4",
    protocol: "codex-app-server/v2",
    executableSha256: "a".repeat(64),
    schemaSha256: "b".repeat(64),
    capabilities: {
      dynamicTools: true,
      correlatedToolCalls: true,
      descendantObservation: true,
      collabObservation: true,
      compaction: true,
    },
  } as const;
  const answer = (codex: object) =>
    ({ codex }) as NonNullable<AuthorityReply["answer"]>;

  it("name a Codex to Go and show what it measured", async () => {
    const h = checking({
      status: "done",
      code: "SETTINGS_SAVED_ACCESS_HELD",
      answer: answer({ evidence }),
    });
    const named = { path: "/fixture/codex" };
    await expect(h.commands.codex(command, named)).resolves.toEqual({
      ok: true,
      snapshot,
      caveat: "SETTINGS_SAVED_ACCESS_HELD",
      evidence: { kind: "host.codex-probe", ...evidence },
    });
    expect(h.change).toHaveBeenCalledExactlyOnceWith(command, { codex: named });
  });

  it("show the failure of a check that was recorded", async () => {
    const code = "CODEX_HOST_INCOMPATIBLE";
    const h = checking({ status: "done", answer: answer({ code }) });
    await expect(h.commands.codex(command, {})).resolves.toEqual({
      ok: false,
      error: code,
    });
  });

  // What became of the settings is said first: the owner has to act on it.
  it.each([
    ["unknown", "SETTINGS_WRITE_FAILED", "SETTINGS_WRITE_FAILED"],
    ["refused", "SETTINGS_WRITE_FAILED", "SETTINGS_CHANGE_NOT_SAVED"],
    ["refused", "CONNECTOR_STOP_REQUIRED", "CONNECTOR_STOP_REQUIRED"],
  ] as const)(
    "show a %s %s before what the check found",
    async (status, code, shown) => {
      for (const found of [{ code: "CODEX_HOST_PROBE_FAILED" }, { evidence }]) {
        const h = checking({ status, code, answer: answer(found) });
        await expect(h.commands.codex(command, {})).resolves.toEqual({
          ok: false,
          error: shown,
        });
      }
    },
  );
});
