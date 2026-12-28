import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { FarolWork } from "./work";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("lists the tasks with an agent on the ChatGPT page only", () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const facade = { getSnapshot: vi.fn() } as unknown as RendererFacade;
  const render = (area: string, tasks: object[]) =>
    act(() =>
      root.render(
        <FarolWork
          snapshot={
            {
              destination: { area, taskId: "t" },
              tasks: { tasks },
            } as unknown as WindowSnapshot
          }
          facade={facade}
        />,
      ),
    );
  const work = {
    taskId: "t",
    label: "Work",
    agent: { phase: "waiting_parent" },
  };
  render("home", [work]);
  expect(host.innerHTML).toBe("");
  render("chatgpt", [{ taskId: "o", label: "Other" }]);
  expect(host.innerHTML).toBe("");
  render("chatgpt", [work, { taskId: "o", label: "Other" }]);
  const buttons = host.querySelectorAll('[aria-label="Farol work"] button');
  expect(buttons).toHaveLength(1);
  expect(buttons[0]!.getAttribute("aria-current")).toBe("page");
  expect(buttons[0]!.querySelector("small")!.textContent).toBe(
    "waiting parent",
  );
  act(() => root.unmount());
});
