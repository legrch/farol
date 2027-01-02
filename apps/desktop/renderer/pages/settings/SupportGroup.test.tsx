import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { Actions } from "../../command/dispatch/actions";
import { SupportGroup } from "./SupportGroup";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("runs the support export command", () => {
  const run = vi.fn(async () => null);
  const actions = { allowed: () => true, run } as unknown as Actions;
  const host = document.createElement("div");
  const root = createRoot(host);
  act(() => root.render(<SupportGroup actions={actions} />));
  act(() => host.querySelector("button")!.click());
  expect(run).toHaveBeenCalledWith({ kind: "support.export" }, undefined);
  act(() => root.unmount());
});
