// What one window knows of its test message, for every control that shows it.
import { useSyncExternalStore } from "react";
import type { RendererFacade } from "../../contract/facade";
import { connectionOf, idle, pingOwner } from "./ping";
import { pingText } from "./words";

export function useConnectionTest(facade: RendererFacade) {
  const active = pingOwner(facade);
  const state = useSyncExternalStore(
    (listener) => {
      active.listeners.add(listener);
      return () => active.listeners.delete(listener);
    },
    () => active.state,
    () => idle,
  );
  // Keep refused/done/unknown copy until the next Ping. Clearing it while
  // Connected hid the only explanation when Send was refused in one second.
  // Only a success is withdrawn, once the connection it reached is gone.
  const outdated =
    state.phase === "done" &&
    state.connection !== connectionOf(facade.getSnapshot());
  return {
    state,
    busy: state.phase === "sending",
    message: outdated ? "" : pingText(state),
  };
}
