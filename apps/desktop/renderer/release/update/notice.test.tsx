import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { acknowledgeUpdateNotice, UpdateNotice } from "./notice";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

const notice = { key: "version:1", seen: false, blockedBy: null };
const ready = {
  phase: "ready",
  version: "1.0.0",
  deferred: false,
  blockedBy: null,
  notice,
};
function fixture(update: object = ready, intents: object = {}) {
  const snapshot = {
    status: "current",
    overlay: "none",
    sidebar: "full",
    intents,
    update,
  } as unknown as WindowSnapshot;
  const send = vi.fn(async () => {});
  const facade = {
    getSnapshot: () => snapshot,
    update: send,
    overlay: vi.fn(),
  } as unknown as RendererFacade;
  return { snapshot, facade, send };
}

it.each([
  [{ ...ready, notice: { ...notice, seen: true } }, {}],
  [{ ...ready, notice: { ...notice, blockedBy: "BUSY" } }, {}],
  [ready, { update: { state: "unknown" } }],
  [ready, { update: { state: "pending" } }],
  [{ ...ready, blockedBy: "UPDATE_DOWNLOAD_STAGE_CHANGED" }, {}],
  [
    { phase: "failed", code: "UPDATE_UNKNOWN", recoveryRequired: true, notice },
    {},
  ],
])("does not acknowledge %o with %o", (update, intents) => {
  const f = fixture(update, intents);
  acknowledgeUpdateNotice(f.facade);
  expect(f.send).not.toHaveBeenCalled();
});

it("acknowledges a settled notice by its key", () => {
  const f = fixture();
  acknowledgeUpdateNotice(f.facade);
  expect(f.send).toHaveBeenCalledExactlyOnceWith("notice-seen", "version:1");
});

it("stays dismissed without acknowledging an unresolved outcome", () => {
  const f = fixture(ready, { "update-notice": { state: "unknown" } });
  const host = document.createElement("div");
  const view = () => {
    const root = createRoot(host);
    act(() =>
      root.render(<UpdateNotice snapshot={f.snapshot} facade={f.facade} />),
    );
    return root;
  };
  const first = view();
  act(() =>
    host
      .querySelector<HTMLButtonElement>('[aria-label="Dismiss update notice"]')!
      .click(),
  );
  expect(host.textContent).toBe("");
  act(() => first.unmount());
  const second = view();
  expect(host.textContent).toBe("");
  expect(f.send).not.toHaveBeenCalled();
  act(() => second.unmount());
});
