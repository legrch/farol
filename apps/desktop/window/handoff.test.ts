import { describe, expect, it } from "vitest";
import { fakeHandoff, handoffTask } from "../../../tests/fixtures/handoff-port";
import { noHandoff, runHandoffCommand } from "./handoff";

const workspaceId = "22222222-2222-4222-8222-222222222222";
const task = handoffTask(1);
const commands = [
  { kind: "read" },
  { kind: "allow", workspaceId },
  { kind: "revoke" },
  { kind: "stop", taskId: task.taskId, dispatchId: task.dispatchId },
] as const;

describe("a coding-task command in the main process", () => {
  it("answers every command as unavailable in a shipped app", async () => {
    for (const command of commands)
      await expect(
        runHandoffCommand(noHandoff, () => true, command),
      ).resolves.toEqual({ ok: false, code: "HANDOFF_UNAVAILABLE" });
  });

  it("makes each change once and answers what is true after it", async () => {
    const { port } = fakeHandoff({ tasks: [task] });
    const send = (command: unknown) =>
      runHandoffCommand(
        () => port,
        () => true,
        command,
      );
    await expect(send(commands[1])).resolves.toMatchObject({
      ok: true,
      view: { allowed: { workspaceId } },
    });
    await expect(send(commands[2])).resolves.toMatchObject({
      ok: true,
      view: { allowed: null },
    });
    await expect(send(commands[3])).resolves.toMatchObject({
      ok: true,
      view: { tasks: [{ pending: "cancel" }] },
    });
    expect(port.allow.mock.calls).toEqual([[workspaceId]]);
    expect(port.revoke).toHaveBeenCalledTimes(1);
    expect(port.stop.mock.calls).toEqual([[task.taskId, task.dispatchId]]);
    await send(commands[0]);
    expect(port.view).toHaveBeenCalledTimes(4);
  });

  it("turns off, stops and reads while admission is closed, and allows nothing", async () => {
    const { port } = fakeHandoff();
    const send = (command: unknown) =>
      runHandoffCommand(
        () => port,
        () => false,
        command,
      );
    await expect(send(commands[1])).resolves.toEqual({
      ok: false,
      code: "HANDOFF_REFUSED",
    });
    expect(port.allow).not.toHaveBeenCalled();
    for (const command of [commands[0], commands[2], commands[3]])
      await expect(send(command)).resolves.toMatchObject({ ok: true });
  });

  it("says why nothing was changed, and never sends a lost change again", async () => {
    const { port } = fakeHandoff();
    const send = (command: unknown) =>
      runHandoffCommand(
        () => port,
        () => true,
        command,
      );
    port.allow.mockResolvedValueOnce("HANDOFF_FOLDER_REFUSED");
    await expect(send(commands[1])).resolves.toEqual({
      ok: false,
      code: "HANDOFF_FOLDER_REFUSED",
    });
    port.stop.mockRejectedValueOnce(new Error("lost"));
    await expect(send(commands[3])).resolves.toEqual({
      ok: false,
      code: "HANDOFF_OUTCOME_UNKNOWN",
    });
    expect(port.stop).toHaveBeenCalledTimes(1);
    port.view.mockRejectedValueOnce(new Error("lost"));
    await expect(send(commands[0])).resolves.toEqual({
      ok: false,
      code: "HANDOFF_UNREAD",
    });
  });

  it("reaches no port with a command it does not know", async () => {
    const { port } = fakeHandoff();
    await expect(
      runHandoffCommand(
        () => port,
        () => true,
        { kind: "create" },
      ),
    ).resolves.toEqual({ ok: false, code: "HANDOFF_UNAVAILABLE" });
    for (const method of Object.values(port))
      expect(method).not.toHaveBeenCalled();
  });
});
