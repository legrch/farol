import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { ActivityDetails } from "./ActivityDetails";
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
type Row = WindowSnapshot["activity"][number];
const row = (over: Partial<Row>): Row =>
  ({
    id: "e1",
    label: "Event one",
    kind: "turn.terminal",
    phase: "completed",
    at: Date.UTC(2026, 0, 2, 3, 4, 5),
    taskId: "t1",
    turnId: "u1",
    generation: 1,
    ...over,
  }) as unknown as Row;
it("shows the selected record with its identifiers", () => {
  const selected = row({});
  const snapshot = {
    tasks: { tasks: [selected] },
  } as unknown as WindowSnapshot;
  const facade = { navigate: vi.fn() } as unknown as RendererFacade;
  const host = document.createElement("div");
  const root = createRoot(host);
  act(() =>
    root.render(
      <ActivityDetails
        snapshot={snapshot}
        facade={facade}
        selected={selected}
      />,
    ),
  );
  expect(host.querySelector(".activity-event strong")?.textContent).toBe(
    "Completed event",
  );
  expect(host.textContent).toContain("A completed result was recorded.");
  expect(host.textContent).toContain("Event identity");
  expect(host.textContent).toContain("View chat");
  act(() => root.unmount());
});
