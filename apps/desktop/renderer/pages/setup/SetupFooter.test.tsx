import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { SetupFooter } from "./SetupFooter";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("offers the way on, or the place of the last step's own button", () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const testActionHost = vi.fn();
  const onNavigate = vi.fn();
  const onAdvance = vi.fn();
  const show = (testAction: boolean) =>
    act(() =>
      root.render(
        <SetupFooter
          footer={{
            previous: "connection",
            testAction,
            dimmed: false,
            describedBy: undefined,
            label: "Start using Farol",
          }}
          testActionHost={testActionHost}
          onNavigate={onNavigate}
          onAdvance={onAdvance}
        />,
      ),
    );
  show(false);
  const [back, on] = host.querySelectorAll("button");
  act(() => back!.click());
  act(() => on!.click());
  expect(onNavigate.mock.calls).toEqual([["connection"]]);
  expect(onAdvance).toHaveBeenCalledTimes(1);
  expect(testActionHost).not.toHaveBeenCalled();
  show(true);
  expect(host.querySelectorAll("button")).toHaveLength(1);
  expect(testActionHost).toHaveBeenLastCalledWith(
    host.querySelector(".setup-test-action-slot"),
  );
  act(() => root.unmount());
});
