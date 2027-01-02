import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { AccountControls } from "./AccountControls";
import type { Preview } from "./SelectedFile";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

it("offers no Send where the model route has none", async () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const preview = {
    account: { state: "approved" },
    sendAvailable: false,
  } as unknown as Preview;
  const pressed = vi.fn();
  await act(async () =>
    root.render(
      <AccountControls
        preview={preview}
        submission={undefined}
        paused={false}
        inspectAttempted={false}
        approveAttempted={false}
        onOpen={pressed}
        onInspect={pressed}
        onApprove={pressed}
        onSend={pressed}
      />,
    ),
  );
  expect(host.querySelectorAll("button")).toHaveLength(1);
  expect(host.textContent).toContain(
    "Sending from this preview is unavailable",
  );
  await act(async () => root.unmount());
});
