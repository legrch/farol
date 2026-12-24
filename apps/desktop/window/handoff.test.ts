import fs from "node:fs";
import { describe, expect, it } from "vitest";
import { fakeHandoff, handoffTask } from "../../../tests/fixtures/handoff-port";
import type { Client } from "../bridge/client";
import { BridgeError, RequestNotSentError } from "../bridge/errors";
import {
  knownMethod,
  requiresOperationID,
  validate,
  type Json,
  type Outcome,
} from "../bridge/wire";
import { engineHandoff, noHandoff, runHandoffCommand } from "./handoff";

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

// The methods and shapes are the engine's own: every request is checked against
// the wire, and the rows are the example the Go ingress answers in its test.
describe("the port over the engine's owner methods", () => {
  const rows = (
    JSON.parse(
      fs.readFileSync("api/desktop/v1/fixtures/task-handoff.json", "utf8"),
    ) as { TaskHandoffOwnedList: { rows: { [key: string]: Json }[] } }
  ).TaskHandoffOwnedList.rows;
  const stopped = { taskId: "t-000000000000000000000001", requested: true };
  type Asked = Parameters<Client["request"]>;
  function engine(answer: (method: string) => Partial<Outcome> | Error) {
    const asked: Asked[] = [];
    const request = async (...call: Asked): Promise<Outcome> => {
      const [method, body, options] = call;
      asked.push(call);
      expect(knownMethod(method), method).toBe(true);
      expect(
        validate(
          method === "task.owner.list" ? "Empty" : "TaskHandoffStop",
          body,
        ),
      ).toBe(true);
      expect(Boolean(options?.operationId)).toBe(requiresOperationID(method));
      const answered = answer(method);
      if (answered instanceof Error) throw answered;
      return answered as Outcome;
    };
    const switches = fakeHandoff().port;
    const port = engineHandoff(
      { request },
      {
        allowed: async () => (await switches.view()).allowed,
        allow: switches.allow,
        revoke: switches.revoke,
      },
    );
    const send = (command: unknown) =>
      runHandoffCommand(
        () => port,
        () => true,
        command,
      );
    return { asked, send, port };
  }
  const listing = (method: string) =>
    method === "task.owner.list"
      ? { status: "ok" as const, data: { rows } }
      : { status: "ok" as const, data: stopped };
  const stop = {
    kind: "stop",
    taskId: "t-000000000000000000000001",
    dispatchId: "dispatch-1",
  };

  it("shows the rows as the engine lists them", async () => {
    const { send, asked } = engine(listing);
    await expect(send({ kind: "read" })).resolves.toEqual({
      ok: true,
      view: { allowed: null, tasks: rows },
    });
    expect(asked.map((call) => call[0])).toEqual(["task.owner.list"]);
  });

  it("asks for a stop once, under a new operation each press", async () => {
    const { send, asked } = engine(listing);
    await expect(send(stop)).resolves.toMatchObject({ ok: true });
    await expect(send(stop)).resolves.toMatchObject({ ok: true });
    const stops = asked.filter((call) => call[0] === "task.owner.stop");
    expect(stops).toHaveLength(2);
    expect(stops[0]![1]).toMatchObject({
      taskId: stop.taskId,
      dispatchId: stop.dispatchId,
    });
    expect(stops[0]![2]?.operationId).not.toBe(stops[1]![2]?.operationId);
    expect(stops[0]![2]?.late).toBeTypeOf("function");
  });

  it.each([
    [{ status: "refused" as const }, "HANDOFF_REFUSED"],
    [{ status: "unavailable" as const }, "HANDOFF_CODEX_UNAVAILABLE"],
    [{ status: "unknown" as const }, "HANDOFF_OUTCOME_UNKNOWN"],
    [new BridgeError("unknown", "response_timeout"), "HANDOFF_OUTCOME_UNKNOWN"],
    [new RequestNotSentError(), "HANDOFF_REFUSED"],
  ])("tells a stop answered with %o as %s", async (answered, code) => {
    const { send, asked } = engine((method) =>
      method === "task.owner.stop" ? answered : listing(method),
    );
    await expect(send(stop)).resolves.toEqual({ ok: false, code });
    // Never sent again, whatever became of it.
    expect(asked.filter((call) => call[0] === "task.owner.stop")).toHaveLength(
      1,
    );
  });

  it("does not show a list it cannot read", async () => {
    for (const answered of [
      { status: "unknown" as const },
      { status: "ok" as const, data: { rows: [{ taskId: "other" }] } },
    ]) {
      const { send } = engine(() => answered);
      await expect(send({ kind: "read" })).resolves.toEqual({
        ok: false,
        code: "HANDOFF_UNREAD",
      });
    }
  });
});
