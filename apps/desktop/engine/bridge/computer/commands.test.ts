import { expect, it, vi } from "vitest";
import type { Client } from "../client";
import { CommandBridge } from "./commands";

const context = { profileId: "profile", backendGeneration: "generation" };
const stop = { kind: "stop", commandId: "job" };
const list = {
  commands: [
    { commandId: "job", startedAt: "42", state: "running", canStop: true },
  ],
  more: false,
};

function bridge(change: Record<string, unknown> = {}) {
  const client = {
    verifiedContext: context,
    request: vi.fn(
      async (
        _method: string,
        _body: unknown,
        options: { id: string; operationId?: string },
      ) => ({
        requestId: options.id,
        context,
        status: "ok",
        ...(options.operationId
          ? {
              operationId: options.operationId,
              data: { commandId: "job", ended: true },
            }
          : { data: list }),
        ...change,
      }),
    ),
  };
  return { client, commands: new CommandBridge(client as unknown as Client) };
}

it("sends one call per press with fresh IDs and a fixed deadline", async () => {
  const { client, commands } = bridge();
  expect(await commands.ask({ ...stop, method: "other" })).toBeNull();
  expect(client.request).not.toHaveBeenCalled();
  expect(await commands.ask({ kind: "list" })).toEqual(list);
  expect(client.request).toHaveBeenCalledExactlyOnceWith(
    "computer.owner.list",
    {},
    { id: expect.any(String), timeoutMs: 20000 },
  );
  for (let press = 0; press < 2; press++) {
    expect(await commands.ask(stop)).toEqual({ ended: true });
    expect(client.request).toHaveBeenLastCalledWith(
      "computer.owner.stop",
      { commandId: "job" },
      {
        id: expect.any(String),
        operationId: expect.any(String),
        timeoutMs: 20000,
      },
    );
  }
  expect(client.request).toHaveBeenCalledTimes(3);
  const ids = client.request.mock.calls.flatMap(([, , options]) =>
    [options.id, options.operationId].filter(Boolean),
  );
  expect(new Set(ids).size).toBe(5);
});

it("discards crossed, malformed and lost answers without repeating the stop", async () => {
  for (const change of [
    { requestId: "other" },
    { operationId: "other" },
    { status: "unknown" },
    { context: { ...context, profileId: "next" } },
    { extra: true },
    { data: { commandId: "other", ended: true } },
    { data: { commandId: "job", ended: "yes" } },
    { data: { commandId: "job", ended: true, extra: true } },
  ]) {
    const { client, commands } = bridge(change);
    expect(await commands.ask(stop)).toBeNull();
    expect(client.request).toHaveBeenCalledTimes(1);
  }
  const { client, commands } = bridge();
  client.request.mockRejectedValueOnce(new Error("lost"));
  expect(await commands.ask(stop)).toBeNull();
  expect(client.request).toHaveBeenCalledTimes(1);
});

it("checks both contexts and the full list shape", async () => {
  const { client, commands } = bridge();
  const reading = commands.ask({ kind: "list" });
  client.verifiedContext = { ...context, backendGeneration: "next" };
  expect(await reading).toBeNull();
  expect(
    await bridge({ data: { ...list, extra: true } }).commands.ask({
      kind: "list",
    }),
  ).toBeNull();
});
