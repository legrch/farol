import { expect, it, vi } from "vitest";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import { initial } from "../snapshot";
import { createStore } from "./store";
import { createWrites } from "./writes";

const id = "settings:connector.stop:";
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
    writes: createWrites({ ...store, release, read }),
  };
}

it("lapses only a check whose answer was lost", () => {
  const { store, release, writes } = owner(true);
  writes.lapse("settings:unknown:");
  expect(release).not.toHaveBeenCalled();
  writes.lapse(id);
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
