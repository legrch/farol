import { act, createElement, useLayoutEffect } from "react";
import { createRoot } from "react-dom/client";
import { onTestFinished } from "vitest";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

/** Expose only committed renders of a chat hook. */
export async function mountChatHook<Value>(useValue: () => Value) {
  let current!: Value;
  function Screen() {
    const value = useValue();
    useLayoutEffect(() => {
      current = value;
    });
    return null;
  }
  const root = createRoot(document.createElement("div"));
  onTestFinished(async () => {
    await act(async () => root.unmount());
  });
  const render = async () => {
    await act(async () => root.render(createElement(Screen)));
  };
  await render();
  return {
    render,
    get current() {
      return current;
    },
  };
}
