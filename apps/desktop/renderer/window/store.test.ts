import { expect, it, vi } from "vitest";
import type { Change } from "../kit/change";
import { initial } from "../snapshot";
import { createStore } from "./store";

it("asks each consequence in order and publishes their sum once", () => {
  const told: string[] = [];
  const store = createStore(initial, {
    consequences: [
      (_state, change) => ({ ...change, sidebar: "rail" }),
      (state, change) => {
        told.push(`${state.sidebar}>${change.sidebar}`);
        return change;
      },
    ],
    published: () => told.push("published"),
  });
  store.subscribe(() => told.push(`listener:${store.snapshot().back}`));
  store.patch({ back: true });
  expect(told).toEqual(["full>rail", "listener:true", "published"]);
  expect(Object.isFrozen(store.snapshot())).toBe(true);
});

it("publishes nothing for a change that changes nothing", () => {
  const published = vi.fn<(change: Change) => void>();
  const store = createStore(initial, { consequences: [], published });
  const listener = vi.fn();
  store.subscribe(listener);
  const before = store.snapshot();
  store.patch({ overlay: before.overlay });
  expect(store.snapshot()).toBe(before);
  expect(listener).not.toHaveBeenCalled();
  expect(published).not.toHaveBeenCalled();
});

it("tells nobody after the window is gone", () => {
  const store = createStore(initial, {
    consequences: [],
    published: () => {},
  });
  const listener = vi.fn();
  store.subscribe(listener);
  store.dispose();
  store.patch({ back: true });
  expect(store.snapshot().back).toBe(false);
  store.leave({ forward: true });
  expect(store.snapshot().forward).toBe(true);
  expect(listener).not.toHaveBeenCalled();
  expect(store.subscribe(listener)()).toBeUndefined();
});
