import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { FullCheckMenu } from "./menu";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("runs from its first button and opens the earlier results", () => {
  const facade = { overlay: vi.fn() } as unknown as RendererFacade;
  const run = vi.fn();
  const first = { current: null as HTMLButtonElement | null };
  const host = document.createElement("div");
  const root = createRoot(host);
  const render = (status: string) =>
    act(() =>
      root.render(
        <FullCheckMenu
          snapshot={{ status } as unknown as WindowSnapshot}
          facade={facade}
          intent={undefined}
          run={run}
          first={first}
        />,
      ),
    );
  render("stale");
  expect(first.current!.disabled).toBe(true);
  render("current");
  act(() => first.current!.click());
  expect(run).toHaveBeenCalledOnce();
  act(() => host.querySelectorAll("button")[1]!.click());
  expect(facade.overlay).toHaveBeenCalledWith("deep-test");
  act(() => root.unmount());
});
