// The window's one snapshot: what it is, who is told of a change and what a
// change brings with it. What a consequence means belongs to its entity.
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import type { Change, Consequence } from "../kit/change";
import { immutable } from "../kit/freeze";

export type StorePorts = Readonly<{
  /** Asked in this order, each of what the one before it left. */
  consequences: readonly Consequence[];
  /** The change was published and every listener was told. */
  published: (change: Change) => void;
}>;

export type Store = Readonly<{
  snapshot: () => WindowSnapshot;
  subscribe: (listener: () => void) => () => void;
  /** Publishes a change once, with what it brings; one that changes nothing is no change. */
  patch: (change: Change) => void;
  /** Whether the window was torn down: nothing is published after that. */
  disposed: () => boolean;
  /** Window teardown, in the order the controller asks for it. */
  dispose: () => void;
  /** What a window that was torn down still says; nobody is told. */
  leave: (change: Change) => void;
  forgetListeners: () => void;
}>;

export function createStore(start: WindowSnapshot, ports: StorePorts): Store {
  let state = immutable({ ...start });
  let disposed = false;
  const listeners = new Set<() => void>();
  return {
    snapshot: () => state,
    subscribe(listener) {
      if (disposed) return () => {};
      listeners.add(listener);
      let active = true;
      return () => {
        if (active) {
          active = false;
          listeners.delete(listener);
        }
      };
    },
    patch(change) {
      if (disposed) return;
      for (const consequence of ports.consequences)
        change = consequence(state, change);
      if (
        Object.entries(change).every(
          ([key, item]) => state[key as keyof WindowSnapshot] === item,
        )
      )
        return;
      state = immutable({ ...state, ...change });
      for (const listener of listeners) listener();
      ports.published(change);
    },
    disposed: () => disposed,
    dispose() {
      disposed = true;
    },
    leave(change) {
      state = immutable({ ...state, ...change });
    },
    forgetListeners: () => listeners.clear(),
  };
}
