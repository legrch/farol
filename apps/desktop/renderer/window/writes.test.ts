import { expect, it, vi } from "vitest";
import type { WindowSnapshot } from "../contract/snapshot";
import { initial } from "./snapshot";
import { createStore } from "./store";
import { createWrites } from "./writes";

const id = "settings:computer.rename:";
function owner(settled: boolean) {
  const store = createStore(
    {
      ...initial,
      status: "current",
      configuration: { status: "ready" } as WindowSnapshot["configuration"],
      intents: {
        [id]: {
          id,
          state: "unknown",
          code: "CONFIGURATION_OUTCOME_UNKNOWN",
        },
      },
    },
    { consequences: [], published: () => {} },
  );
  const release = vi.fn();
  const read = vi.fn(async () => ({ status: "adopted", settled }) as never);
  return {
    store,
    release,
    read,
    writes: createWrites({ ...store, release, read, observe: vi.fn() }),
  };
}

it("releases an unconfirmed write after a settled settings read", async () => {
  const { store, release, writes } = owner(true);
  await writes.refresh();
  expect(release.mock.calls).toEqual([[id]]);
  expect(store.snapshot().intents[id]).toMatchObject({
    state: "unknown",
    savedValueRead: true,
  });
});

it("answers no write from a read that others were still under way of", async () => {
  const { store, release, writes } = owner(false);
  await writes.refresh();
  expect(release).not.toHaveBeenCalled();
  expect(store.snapshot().intents[id]?.savedValueRead).toBeUndefined();
});
