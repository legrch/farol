import { expect, it, vi } from "vitest";
import { deferred } from "../../../../tests/renderer/fixture";
import type { Intent } from "../contract/intent";
import { initial } from "./snapshot";
import { createDispatch } from "./dispatch";
import { createStore } from "./store";

const answer = (id: string, state: Intent["state"]): Intent => ({
  id,
  state,
  code: null,
});
function owner() {
  const store = createStore(
    { ...initial, status: "current" },
    { consequences: [], published: () => {} },
  );
  const settled = vi.fn();
  return { store, settled, dispatch: createDispatch({ ...store, settled }) };
}

it("latches before anyone is told, and sends an intention once", async () => {
  const { store, dispatch } = owner();
  const run = vi.fn(async () => answer("k", "unknown"));
  let nested: Promise<Intent> | undefined;
  store.subscribe(() => {
    nested ??= dispatch.send("k", { a: 1 }, run);
  });
  const first = dispatch.send("k", { a: 1 }, run);
  expect(store.snapshot().intents.k?.state).toBe("pending");
  expect((await first).state).toBe("unknown");
  expect(await nested).toBe(await first);
  expect(await dispatch.send("k", { a: 1 }, run)).toBe(await first);
  expect((await dispatch.send("k", { a: 2 }, run)).code).toBe(
    "INTENTION_PAYLOAD_CONFLICT",
  );
  expect(run).toHaveBeenCalledTimes(1);
  dispatch.release("k");
  await dispatch.send("k", { a: 2 }, run);
  expect(run).toHaveBeenCalledTimes(2);
});

it("keeps a lost reply after dispatch unknown without sending again", async () => {
  const { dispatch } = owner();
  const run = vi.fn(async () => {
    throw new Error("reply lost");
  });
  const result = await dispatch.send("k", {}, run);
  expect(result).toEqual({
    id: "k",
    state: "unknown",
    code: "COMMAND_OUTCOME_UNKNOWN",
  });
  expect(await dispatch.send("k", {}, run)).toBe(result);
  expect(run).toHaveBeenCalledTimes(1);
});

it("holds a setup operation under another label too", async () => {
  const { dispatch } = owner();
  const run = vi.fn(async () => answer("one", "applied"));
  const manner = { operationId: "op" };
  const first = await dispatch.send("one", {}, run, manner);
  expect(await dispatch.send("two", {}, run, manner)).toBe(first);
  expect(run).toHaveBeenCalledTimes(1);
});

it("publishes the result, then follows it, then answers", async () => {
  const { store, settled, dispatch } = owner();
  const told: string[] = [];
  settled.mockImplementation(() =>
    told.push(`settled:${store.snapshot().intents.k?.state}`),
  );
  await dispatch
    .send("k", {}, async () => answer("k", "applied"))
    .then(() => told.push("answered"));
  expect(told).toEqual(["settled:applied", "answered"]);
});

it("waits for the Stop that was sent over a pending start", async () => {
  const { dispatch } = owner();
  const start = "settings:connector.start:";
  const reply = deferred<Intent>();
  const stop = deferred<Intent>();
  const run = vi.fn(() => reply.promise);
  const sent = dispatch.send(start, {}, run);
  await vi.waitFor(() => expect(run).toHaveBeenCalledOnce());
  dispatch.stopOver([start], stop.promise);
  reply.resolve(answer(start, "refused"));
  stop.resolve(answer("stop", "applied"));
  expect((await sent).cancelled).toBe(true);
});

it("never sends a pending key after Disconnect completed during fingerprinting", async () => {
  const { dispatch, store } = owner();
  const slow = deferred<ArrayBuffer>();
  const digest = vi
    .spyOn(crypto.subtle, "digest")
    .mockReturnValueOnce(slow.promise);
  try {
    const start = "settings:connector.save-and-connect:op";
    const writeKey = vi.fn();
    const connect = vi.fn(async () => {
      writeKey();
      return answer(start, "applied");
    });
    const pending = dispatch.send(
      start,
      { kind: "connector.save-and-connect", runtimeKey: "fixture" },
      connect,
      { operationId: "op" },
    );
    const stop = "settings:connector.stop:";
    const halt = dispatch.send(stop, {}, async () => answer(stop, "applied"));
    dispatch.stopOver([start], halt);
    expect((await halt).state).toBe("applied");
    expect(store.snapshot().intents[stop]?.state).toBe("applied");
    slow.resolve(new ArrayBuffer(32));
    expect(await pending).toMatchObject({ state: "refused", cancelled: true });
    expect(connect).not.toHaveBeenCalled();
    expect(writeKey).not.toHaveBeenCalled();
  } finally {
    digest.mockRestore();
  }
});
