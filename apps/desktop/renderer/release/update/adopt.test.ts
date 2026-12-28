import { expect, it, vi } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { initial } from "../../snapshot";
import { createUpdateView } from "./adopt";

function owner(phase: string) {
  let state = { ...initial, update: { phase } } as WindowSnapshot;
  const released = vi.fn();
  const view = createUpdateView({
    snapshot: () => state,
    patch: (change) => (state = { ...state, ...change }),
    released,
  });
  return { view, released, update: () => state.update };
}

it("fences older replies with an observation it cannot read", () => {
  const { view, released, update } = owner("idle");
  view.adopt("nothing");
  expect(update()).toEqual({
    phase: "unavailable",
    code: "UPDATE_STATE_INVALID",
  });
  view.unread();
  expect(update()).toMatchObject({ code: "UPDATE_STATUS_UNAVAILABLE" });
  expect(view.revision()).toBe(2);
  expect(released).not.toHaveBeenCalled();
});

it("releases an applying update only for a valid view", () => {
  const { view, released, update } = owner("applying");
  view.adopt("nothing");
  view.unread();
  expect(update().phase).toBe("applying");
  view.adopt({ phase: "idle", checkedAt: null });
  expect(update().phase).toBe("idle");
  expect(released).toHaveBeenCalledTimes(1);
});
