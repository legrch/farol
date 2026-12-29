import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { RendererFacade } from "../../contract/facade";
import type { Actions } from "../../command/dispatch/actions";
import type { CheckPage } from "./model";
import { VerifySection } from "./verify";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

type Does = NonNullable<CheckPage["gate"]["action"]>["does"];

it("sends the notice's action where it belongs", () => {
  const facade = { navigate: vi.fn() } as unknown as RendererFacade;
  const actions = {
    refresh: vi.fn(async () => null),
    run: vi.fn(async () => null),
  };
  const onRefresh = vi.fn();
  const host = document.createElement("div");
  const root = createRoot(host);
  const click = (does: Partial<Does>, waiting = false) => {
    const page = {
      confirmation: { waiting },
      gate: {
        failures: [],
        action: { does, label: "Act", disabled: false },
      },
      earlier: null,
      below: { kind: "ready", note: null },
    } as unknown as CheckPage;
    act(() =>
      root.render(
        <VerifySection
          page={page}
          facade={facade}
          actions={actions as unknown as Actions}
          message=""
          told={null}
          probe={null}
          action={null}
          onRefresh={onRefresh}
          onReview={vi.fn()}
          onPrepare={() => false}
        />,
      ),
    );
    act(() => host.querySelector("button")!.click());
  };
  click({ kind: "refresh" }, true);
  expect(onRefresh).toHaveBeenCalledTimes(1);
  expect(actions.refresh).not.toHaveBeenCalled();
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
