import { expect, it, vi } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { initial } from "../../snapshot";
import { createRecord } from "./record";

const event = {
  kind: "turn.phase",
  phase: "running",
  ownerId: "o",
  sessionId: "s",
  taskId: "t",
  turnId: "u",
  generation: 2,
  at: 5,
};
function owner(api = {}) {
  const world = { booting: false, room: true, state: initial };
  const ports = {
    buffer: vi.fn(() => world.room),
    missed: vi.fn(),
    stale: vi.fn(),
  };
  const record = createRecord({
    api,
    snapshot: () => world.state,
    patch: (change) => (world.state = { ...world.state, ...change }),
    booting: () => world.booting,
    ...ports,
  });
  return { world, record, ...ports };
}

it("records only the turns the window knows, each with its own number", () => {
  const { world, record } = owner();
  record(event);
  expect(world.state.activity).toEqual([]);
  world.state = {
    ...initial,
    tasks: { revision: 1, tasks: [{ taskId: "t", turnId: "u", label: "L" }] },
  } as unknown as WindowSnapshot;
  record(event);
  record(event);
  expect(world.state.activity.map(({ id }) => id).sort()).toEqual([
    "t:u:2:1",
    "t:u:2:2",
  ]);
});

it("keeps the events of the start, and says when one was lost", () => {
  const { world, record, buffer, missed } = owner();
  world.booting = true;
  record(event);
  expect(buffer).toHaveBeenCalledTimes(1);
  expect(missed).not.toHaveBeenCalled();
  world.room = false;
  record(event);
  expect(missed).toHaveBeenCalledTimes(1);
});

it("leaves the events to the host's log, and calls an unread one stale", () => {
  const logged = owner({ operations: vi.fn() });
  logged.record("nothing");
  expect(logged.stale).not.toHaveBeenCalled();
  const plain = owner();
  plain.record("nothing");
  expect(plain.stale).toHaveBeenCalledTimes(1);
});
