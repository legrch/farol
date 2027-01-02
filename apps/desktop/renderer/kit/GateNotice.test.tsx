import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import type { RendererFacade } from "../contract/facade";
import { GateNotice } from "./GateNotice";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

const facade = {} as RendererFacade;
function show(node: ReactNode) {
  const host = document.createElement("div");
  const root = createRoot(host);
  act(() => root.render(node));
  return {
    role: () => host.firstElementChild?.getAttribute("role"),
    update: (next: ReactNode) => act(() => root.render(next)),
    leave: () => act(() => root.unmount()),
  };
}
const notice = (failures: string[], unseen = false) => (
  <GateNotice
    facade={facade}
    failures={failures}
    unseen={unseen}
    className="notice"
  >
    Not done.
  </GateNotice>
);

it("alerts of a failure once, for as long as it is in front of the owner", () => {
  const hidden = show(notice(["first"], true));
  expect(hidden.role()).toBe("status");
  const seen = show(notice(["first"]));
  expect(seen.role()).toBe("alert");
  seen.update(notice(["first"]));
  expect(seen.role()).toBe("alert");
  seen.leave();
  const again = show(notice(["first"]));
  expect(again.role()).toBe("status");
  again.update(notice(["first", "second"]));
  expect(again.role()).toBe("alert");
});
