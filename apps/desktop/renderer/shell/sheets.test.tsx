import { act, createRef } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { bootstrap, fixture } from "../../../../tests/renderer/fixture";
import { WindowController } from "../../../../src/ui/renderer/controller";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import { Sheets } from "./sheets";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};

it("opens one sheet, and a new one where another replaces it", async () => {
  const f = fixture();
  vi.mocked(f.api.bootstrap).mockResolvedValue(bootstrap());
  const c = new WindowController(f.api);
  await c.start();
  const host = document.createElement("div");
  const root = createRoot(host);
  const render = (overlay: WindowSnapshot["overlay"]) =>
    act(async () =>
      root.render(
        <Sheets
          snapshot={{ ...c.getSnapshot(), overlay }}
          facade={c}
          fullCheck={{
            intent: undefined,
            run: vi.fn(),
            said: "",
            step: undefined,
          }}
          filter="all"
          onFilter={vi.fn()}
          heading={createRef<HTMLHeadingElement>()}
        />,
      ),
    );
  await render("none");
  expect(host.querySelector("dialog")).toBeNull();
  await render("connection-tests");
  const checks = host.querySelector("dialog")!;
  expect(checks.getAttribute("aria-label")).toBe("Checks");
  await render("deep-test");
  expect(host.querySelectorAll("dialog")).toHaveLength(1);
  expect(host.querySelector("dialog")).not.toBe(checks);
  await act(async () => root.unmount());
  c.dispose();
});
