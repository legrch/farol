import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { RendererFacade } from "../../contract/facade";
import type { Actions, PageProps } from "../../command/dispatch/actions";
import { SignInStep } from "./signin";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("says nothing of signing in without the engine, and asks for it with one", () => {
  const facade = { getSnapshot: () => ({}) } as unknown as RendererFacade;
  const actions = { allowed: () => true, run: vi.fn(async () => null) };
  const host = document.createElement("div");
  const root = createRoot(host);
  const show = (engine?: "stopped") =>
    act(() =>
      root.render(
        <SignInStep
          {...({
            facade,
            actions: actions as unknown as Actions,
            snapshot: {
              engine,
              status: "current",
              runtime: "ready",
              intents: {},
              configuration: null,
              evidence: null,
              activity: [],
              update: { phase: "idle" },
            },
          } as unknown as PageProps)}
        />,
      ),
    );
  show("stopped");
  expect(host.querySelector("button")).toBeNull();
  show();
  expect(host.textContent).toContain(
    "Sign in to your ChatGPT account, then return here.",
  );
  expect(host.querySelector("button")!.textContent).toBe("Open ChatGPT");
  act(() => host.querySelector("button")!.click());
  expect(actions.run).toHaveBeenCalledTimes(1);
  expect(actions.run.mock.calls[0]).toEqual([
    { kind: "chatgpt.open-browser" },
    undefined,
  ]);
  act(() => root.unmount());
});
