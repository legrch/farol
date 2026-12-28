import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { Update } from "./sheet";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

const mounted: { unmount(): void; host: HTMLElement }[] = [];
beforeEach(() => {
  HTMLDialogElement.prototype.showModal = vi.fn();
  HTMLDialogElement.prototype.close = vi.fn();
});
afterEach(() => {
  for (const m of mounted.splice(0)) {
    act(() => m.unmount());
    m.host.remove();
  }
});
function mount(
  update: Record<string, unknown>,
  intents: Record<string, unknown> = {},
) {
  const snapshot = {
    status: "current",
    intents,
    update,
  } as unknown as WindowSnapshot;
  const facade = { overlay: vi.fn() } as unknown as RendererFacade;
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  mounted.push({ unmount: () => root.unmount(), host });
  act(() => root.render(createElement(Update, { snapshot, facade })));
  return { host, facade };
}

describe("Update recovery sheet", () => {
  it("titles the recovery view and explains that none is needed", () => {
    const { host, facade } = mount({
      phase: "idle",
      checkedAt: 1,
      deferred: false,
    });
    expect(host.querySelector("dialog")?.getAttribute("aria-label")).toBe(
      "Update recovery",
    );
    expect(host.querySelector(".update-state")?.textContent).toBe(
      "No interrupted update needs recovery.",
    );
    const done = [...host.querySelectorAll("button")].find(
      (button) => button.textContent === "Done",
    );
    act(() => done?.click());
    expect(facade.overlay).toHaveBeenCalledExactlyOnceWith("none");
  });

  it("reports an unknown update outcome without offering another apply", () => {
    const { host } = mount(
      { phase: "idle", checkedAt: 1, deferred: false },
      { update: { id: "update", state: "unknown", code: null } },
    );
    expect(host.querySelector('[role="alert"]')?.textContent).toContain(
      "Outcome unknown",
    );
  });

  it("cannot be dismissed while the update is applying", () => {
    const { host } = mount({ phase: "applying", version: "1.0.0" });
    expect(host.querySelector('button[aria-label="Close"]')).toBeNull();
    expect(host.querySelectorAll("button")).toHaveLength(0);
  });
});
