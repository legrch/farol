import { published } from "../../../../../tests/fixtures/steps";
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { settings as emptySettings } from "../../../../../tests/renderer/fixture";
import { WorkspaceEditResults } from "./WorkspaceEditResults";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

const operationId = "44444444-4444-4444-8444-444444444444";
const hosts: { unmount(): void; host: HTMLElement }[] = [];
afterEach(() => {
  for (const m of hosts.splice(0)) {
    act(() => m.unmount());
    m.host.remove();
  }
});
const intent = (id: string, state: Intent["state"], code: string | null) =>
  ({ id, state, code }) as Intent;
function render(
  options: {
    pendingEdit?: boolean;
    backend?: "legacy" | "go";
    folderRemoved?: boolean;
    delivery?: boolean;
    intents?: object;
  } = {},
) {
  const settings = emptySettings();
  if (!options.folderRemoved)
    settings.computer.workspaces = [
      {
        workspaceId: "kept",
        root: "/fixture/project",
        label: "Project",
        access: "read",
        excludedPaths: [],
      },
    ];
  if (options.pendingEdit)
    settings.computer.pendingEdit = {
      operationId,
      workspaceId: "kept",
      relativePath: "notes.md",
      computerGeneration: 1,
      submittedAt: "2026-09-18T09:00:00.000Z",
      ...(options.backend === "go"
        ? {
            backend: "go-owner-v2" as const,
            profileId: "33333333-3333-4333-8333-333333333333",
            beforeSha256: "a".repeat(64),
          }
        : {}),
    };
  const snapshot = {
    status: "current",
    intents: options.intents ?? {},
    workspaceEditDelivery: options.delivery ? operationId : null,
    configuration: published(settings),
  } as unknown as WindowSnapshot;
  const facade = {
    getSnapshot: () => snapshot,
    observeWorkspaceEdit: vi.fn(),
    acknowledgeWorkspaceEdit: vi.fn(),
  } as unknown as RendererFacade;
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  hosts.push({ unmount: () => root.unmount(), host });
  act(() =>
    root.render(
      createElement(WorkspaceEditResults, { snapshot, facade, settings }),
    ),
  );
  const button = (label: string) =>
    [...host.querySelectorAll("button")].find((b) => b.textContent === label);
  return { host, facade, button };
}

describe("WorkspaceEditResults", () => {
  it("says why an edit that would lose metadata was refused", () => {
    const id = `observe:${operationId}`;
    const r = render({
      delivery: true,
      intents: {
        [id]: intent(id, "refused", "WORKSPACE_METADATA_NOT_KEPT"),
      },
    });
    expect(r.host.textContent).toContain("Edit not applied");
  });
  it("says that an observation found the settings unusable", () => {
    const id = `observe:${operationId}`;
    const r = render({
      delivery: true,
      intents: { [id]: intent(id, "refused", "SETTINGS_UNAVAILABLE") },
    });
    expect(r.host.textContent).toContain(
      "Farol could not use its settings just now. Try again",
    );
  });
  it("renders nothing without an operation", () => {
    expect(render().host.textContent).toBe("");
  });
  it.each(["legacy", "go"] as const)(
    "shows and observes a saved %s edit",
    (backend) => {
      const r = render({ pendingEdit: true, backend });
      expect(r.host.textContent).toContain(operationId);
      act(() => r.button("Observe existing edit")!.click());
      expect(r.facade.observeWorkspaceEdit).toHaveBeenCalledExactlyOnceWith(
        operationId,
      );
    },
  );
  it("asks to observe an edit whose folder was removed, and claims nothing of it", () => {
    const r = render({ pendingEdit: true, folderRemoved: true });
    expect(r.host.textContent).toContain(
      "The folder of this edit was removed. Observe the edit to see what Farol recorded.",
    );
    expect(r.host.textContent).not.toContain("never knew");
    expect(r.host.textContent).not.toContain("without repeating the edit");
    expect(r.button("Observe existing edit")!.disabled).toBe(false);
  });
  it("records delivery and explains an unknown acknowledgement", () => {
    const r = render({
      delivery: true,
      intents: {
        [`ack:${operationId}`]: intent(`ack:${operationId}`, "unknown", "LOST"),
      },
    });
    expect(r.host.textContent).toContain(
      "Result acknowledgement: Outcome unknown. LOST Do not repeat acknowledgement; delivery is unconfirmed.",
    );
    expect(r.button("Record result delivery")!.disabled).toBe(true);
  });
});

// What the window holds by the time of the click, and what the buttons were
// drawn from, are asked apart.
describe("WorkspaceEditResults at the click", () => {
  const observe = `observe:${operationId}`;
  const ack = `ack:${operationId}`;
  type Latest = {
    -readonly [Key in keyof WindowSnapshot]: WindowSnapshot[Key];
  };
  function clicked(label: string, change: (latest: Latest) => void) {
    const r = render({ pendingEdit: true, delivery: true });
    const latest = { ...r.facade.getSnapshot() } as Latest;
    change(latest);
    r.facade.getSnapshot = () => latest;
    act(() => r.button(label)!.click());
    return r.facade;
  }
  const holds = (id: string, state: Intent["state"]) => (latest: Latest) => {
    latest.intents = { [id]: intent(id, state, null) };
  };

  it.each([
    ["a stale window", (latest: Latest) => void (latest.status = "stale")],
    [
      "settings that are not ready",
      (latest: Latest) => void (latest.configuration = null),
    ],
    [
      "another edit",
      (latest: Latest) =>
        void (latest.configuration = published(emptySettings())),
    ],
    ["a pending observation", holds(observe, "pending")],
    ["an unknown observation", holds(observe, "unknown")],
    ["a pending acknowledgement", holds(ack, "pending")],
  ])("observes nothing over %s", (_name, change) => {
    const facade = clicked("Observe existing edit", change);
    expect(facade.observeWorkspaceEdit).not.toHaveBeenCalled();
  });

  it("observes over an unknown acknowledgement", () => {
    const facade = clicked("Observe existing edit", holds(ack, "unknown"));
    expect(facade.observeWorkspaceEdit).toHaveBeenCalledOnce();
  });

  it.each([
    ["a stale window", (latest: Latest) => void (latest.status = "stale")],
    [
      "another delivery",
      (latest: Latest) => void (latest.workspaceEditDelivery = null),
    ],
    ["a pending observation", holds(observe, "pending")],
    ["a pending acknowledgement", holds(ack, "pending")],
    ["an unknown acknowledgement", holds(ack, "unknown")],
  ])("records nothing over %s", (_name, change) => {
    const facade = clicked("Record result delivery", change);
    expect(facade.acknowledgeWorkspaceEdit).not.toHaveBeenCalled();
  });

  it("records delivery over an unknown observation", () => {
    const facade = clicked("Record result delivery", holds(observe, "unknown"));
    expect(facade.acknowledgeWorkspaceEdit).toHaveBeenCalledExactlyOnceWith(
      operationId,
    );
  });

  it.each([
    ["pending", "Checking…"],
    ["unknown", "Outcome unknown"],
    ["refused", "Refused"],
    ["applied", "Confirmed"],
  ] as const)("labels a %s observation", (state, label) => {
    const r = render({
      delivery: true,
      intents: { [observe]: intent(observe, state, null) },
    });
    expect(r.host.textContent).toContain(`Observation: ${label}.`);
  });
});
