import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { RendererFacade } from "../../contract/facade";
import type { Actions } from "../../command/dispatch/actions";
import type { CheckPage } from "./model";
import { TestSection } from "./TestSection";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

type Does = NonNullable<CheckPage["gate"]["action"]>;

it("sends the notice's action where it belongs", () => {
  const facade = { navigate: vi.fn() } as unknown as RendererFacade;
  const actions = {
    refresh: vi.fn(async () => undefined),
    run: vi.fn(async () => null),
  };
  const host = document.createElement("div");
  const root = createRoot(host);
  const click = (does: Partial<Does>) => {
    const page = {
      gate: { failures: [], action: { label: "Act", ...does } },
      earlier: null,
      passed: null,
    } as unknown as CheckPage;
    act(() =>
      root.render(
        <TestSection
          page={page}
          facade={facade}
          actions={actions as unknown as Actions}
          message=""
          action={null}
        />,
      ),
    );
    act(() => host.querySelector("button")!.click());
  };
  click({ kind: "refresh" });
  expect(actions.refresh).toHaveBeenCalledTimes(1);
  click({ kind: "keep" });
  expect(actions.run).toHaveBeenLastCalledWith({
    kind: "computer.keep-settings",
  });
  click({ kind: "chatgpt" });
  expect(facade.navigate).toHaveBeenCalledTimes(1);
  click({});
  expect(actions.run).toHaveBeenLastCalledWith({
    kind: "onboarding.open-help",
    destination: "setup-guide",
  });
  act(() => root.unmount());
});
