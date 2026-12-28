import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { InstalledUpdateView } from "../../../../../src/modules/release/contract/installed";
import { initial } from "../../window/snapshot";
import { projectUpdates } from "./owner";
import { UpdatesWindow } from "./panel";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

it("says the owner is away until a state it understands arrives", async () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const close = vi.fn();
  await act(async () =>
    root.render(
      <UpdatesWindow
        api={{
          state: async () => ({ status: "bogus" }),
          onState: () => () => {},
          intent: vi.fn(),
          close,
        }}
      />,
    ),
  );
  expect(host.querySelector("h1")?.textContent).toBe("Updates unavailable");
  const buttons = [...host.querySelectorAll("button")];
  expect(buttons.map((button) => button.textContent)).toEqual(["Close"]);
  act(() => buttons[0]!.click());
  expect(close).toHaveBeenCalledTimes(1);
  act(() => root.unmount());
});

it("shows release notes as text, never as markup", async () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const projection = projectUpdates({
    ...initial,
    update: {
      phase: "available",
      version: "1.0.0",
      deferred: false,
      notes: "Cleaner Setup. <script>not executable</script>",
    },
  });
  await act(async () =>
    root.render(
      <UpdatesWindow
        api={{
          state: async () => ({
            status: "ready",
            pending: false,
            projection,
          }),
          onState: () => () => {},
          intent: vi.fn(),
          close: vi.fn(),
        }}
      />,
    ),
  );
  expect(host.querySelector(".update-release")?.textContent).toContain(
    "<script>not executable</script>",
  );
  expect(host.querySelector(".update-release script")).toBeNull();
  act(() => root.unmount());
});

const offer = { version: "1.0.0", deferred: false, offer: "offer-a" };
const available: InstalledUpdateView = { phase: "available", ...offer };
const ready: InstalledUpdateView = {
  phase: "ready",
  blockedBy: null,
  ...offer,
};
const idle: InstalledUpdateView = { phase: "idle", checkedAt: null };
const recovery: InstalledUpdateView = {
  phase: "failed",
  code: "UPDATE_HANDOFF_UNKNOWN",
  recoveryRequired: true,
};
type Control = Readonly<{
  update: InstalledUpdateView;
  control: string;
  intent: object;
  automatic?: boolean;
  closes?: boolean;
}>;
it.each<Control>([
  {
    update: available,
    control: "Skip This Version",
    intent: { kind: "skip", offer: "offer-a" },
  },
  {
    update: available,
    control: "Remind Me Later",
    intent: { kind: "later", offer: "offer-a" },
  },
  {
    update: available,
    control: "Download Update",
    intent: { kind: "download", offer: "offer-a" },
  },
  {
    update: ready,
    control: "Remind Me Later",
    intent: { kind: "later", offer: "offer-a" },
  },
  {
    update: ready,
    control: "Install and Relaunch",
    intent: { kind: "restart-confirmed", version: "1.0.0" },
  },
  {
    update: idle,
    control: "Automatically install updates",
    intent: { kind: "automatic", enabled: true },
  },
  {
    update: idle,
    control: "Automatically install updates",
    automatic: true,
    intent: { kind: "automatic", enabled: false },
  },
  { update: idle, control: "Check for Updates", intent: { kind: "check" } },
  {
    update: recovery,
    control: "Review Recovery in Farol",
    intent: { kind: "recovery" },
    closes: true,
  },
])(
  "sends exactly its intent from $control of $update.phase, nothing while pending",
  async ({ update, control, intent, automatic = false, closes = false }) => {
    for (const pending of [false, true]) {
      const host = document.createElement("div");
      const root = createRoot(host);
      const send = vi.fn();
      const close = vi.fn();
      const projection = {
        ...projectUpdates({ ...initial, update }),
        automaticEnabled: automatic,
        allowed: {
          check: true,
          download: true,
          skip: true,
          later: true,
          "restart-confirmed": true,
          automatic: true,
          recovery: true,
        },
      };
      await act(async () =>
        root.render(
          <UpdatesWindow
            api={{
              state: async () => ({ status: "ready", pending, projection }),
              onState: () => () => {},
              intent: send,
              close,
            }}
          />,
        ),
      );
      const found = [
        ...host.querySelectorAll<HTMLElement>("button, input"),
      ].find(
        (element) =>
          (element.getAttribute("aria-label") ?? element.textContent) ===
          control,
      );
      await act(async () => found!.click());
      expect(send.mock.calls).toEqual(pending ? [] : [[intent]]);
      expect(close).toHaveBeenCalledTimes(closes && !pending ? 1 : 0);
      act(() => root.unmount());
    }
  },
);
