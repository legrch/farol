import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { ActivityNavigation } from "./ActivityNavigation";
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
it("navigates from a row and reports a filter change", () => {
  const navigate = vi.fn();
  const onFilter = vi.fn();
  const snapshot = {
    destination: { area: "activity" },
  } as unknown as WindowSnapshot;
  const facade = { navigate } as unknown as RendererFacade;
  const host = document.createElement("div");
  const root = createRoot(host);
  act(() =>
    root.render(
      <ActivityNavigation
        items={[row({})]}
        snapshot={snapshot}
        facade={facade}
        filter="all"
        onFilter={onFilter}
      />,
    ),
  );
  act(() => host.querySelector<HTMLButtonElement>(".activity-row")?.click());
  expect(navigate).toHaveBeenCalledWith({
    area: "activity",
    activityId: "e1",
  });
  const select = host.querySelector("select")!;
  act(() => {
    select.value = "attention";
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
  expect(onFilter).toHaveBeenCalledWith("attention");
  act(() => root.unmount());
});
