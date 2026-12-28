import { expect, it, vi } from "vitest";
import type { ChatHistoryContext } from "../../../../src/pkg/ipc/history";
import { initial } from "../snapshot";
import { createSession } from "./session";
import { createStore } from "./store";

const context: ChatHistoryContext = {
  profileId: "farol",
  backendGeneration: "gen-1",
} as ChatHistoryContext;

function owner() {
  const store = createStore(
    { ...initial, status: "current" },
    { consequences: [], published: () => {} },
  );
  const missed = vi.fn();
  const signin = { invalidate: vi.fn(), scheduleReads: vi.fn() };
  const session = createSession({ ...store, missed, signin });
  return { store, missed, signin, session };
}

it("opens a read only where the bridge and a context are there", () => {
  const { session } = owner();
  expect(session.reads(() => true).open()).toBeNull();
  session.adoptHistoryContext(context);
  expect(session.reads(() => undefined).open()).toBeNull();
  expect(session.reads(() => true).open()?.context).toEqual(context);
});

it("supersedes an open read when the window went stale", () => {
  const { store, missed, session } = owner();
  session.adoptHistoryContext(context);
  const read = session.reads(() => true).open();
  expect(read?.superseded()).toBe(false);
  session.stale();
  store.patch({ status: "current" });
  expect(read?.superseded()).toBe(true);
  expect(session.staleRevision()).toBe(1);
  expect(missed).toHaveBeenCalledTimes(1);
});

it("adopts another context once, and reads sign-in again for it", () => {
  const { store, signin, session } = owner();
  session.adoptHistoryContext(context);
  session.adoptHistoryContext({ ...context });
  expect(store.snapshot().chatHistoryEpoch).toBe(1);
  expect(signin.invalidate).toHaveBeenCalledTimes(1);
  expect(signin.scheduleReads).toHaveBeenCalledTimes(1);
});
