import { describe, expect, it, vi } from "vitest";
import type { Destination } from "../contract/destination";
import type { WindowSnapshot } from "../contract/snapshot";
import { initial } from "../window/snapshot";
import { createStore } from "../window/store";
import { initialHistory, reduceHistory } from "./history";
import {
  createVisits,
  movesLayout,
  navigatePatch,
  travelPatch,
  type Visits,
} from "./visits";

const snap = (patch: Partial<WindowSnapshot> = {}): WindowSnapshot => ({
  ...initial,
  ...patch,
});
const dest = (patch: Partial<Destination>): Destination => ({
  ...initial.destination,
  ...patch,
});

describe("history publication", () => {
  const next = dest({ area: "setup" });
  const pushed = reduceHistory(initialHistory, {
    kind: "push",
    destination: next,
  });
  it("remembers where setup was entered from, once", () => {
    const from = dest({ area: "home" });
    const patch = navigatePatch(snap({ destination: from }), next, pushed);
    expect(patch.setupReturn).toBe(from);
    expect(patch.destination).toBe(next);
    expect(patch.back).toBe(true);
    expect(patch.forward).toBe(false);
    expect(patch.overlay).toBe("none");
    const kept = navigatePatch(
      snap({ destination: dest({ area: "setup" }), setupReturn: from }),
      next,
      pushed,
    );
    expect(kept.setupReturn).toBe(from);
  });
  it("publishes travel without touching the setup return", () => {
    const patch = travelPatch(snap({ sidebar: "overlay" }), initialHistory);
    expect(patch).not.toHaveProperty("setupReturn");
    expect(patch.back).toBe(false);
    expect(patch.sidebar).toBe("rail");
  });
});

describe("the owner of the visits", () => {
  const chat = (taskId: string) => ({ taskId }) as never;
  function owner() {
    const store = createStore(initial, {
      consequences: [(state, change) => visits.leaveGoneChat(state, change)],
      published: () => {},
    });
    const layout = { move: vi.fn(), present: vi.fn() };
    const browser = {
      travel: vi.fn(() => false),
      presentOnNavigation: vi.fn(),
    };
    const signin = {
      onEntry: vi.fn(() => false),
      reobserveAfterNavigation: vi.fn(),
    };
    const visits: Visits = createVisits({
      ...store,
      tasksKnown: () => true,
      layout,
      browser,
      signin,
    });
    return { store, visits, layout, browser };
  }
  it("counts a visit and shows it, but not the page that is shown", () => {
    const { store, visits, layout } = owner();
    visits.navigate({ area: "activity" });
    visits.navigate({ area: "activity" });
    expect(visits.revision()).toBe(1);
    expect(layout.move).toHaveBeenCalledTimes(2);
    expect(layout.present).toHaveBeenCalledTimes(1);
    expect(visits.taskChosen()).toBe(false);
    visits.travel(-1);
    expect(store.snapshot().destination.area).toBe("home");
    visits.travel(-1);
    expect(visits.revision()).toBe(2);
  });
  it("leaves the step to the embedded page that takes it", () => {
    const { store, visits, browser } = owner();
    visits.navigate({ area: "activity" });
    browser.travel.mockReturnValue(true);
    visits.travel(-1);
    expect(store.snapshot().destination.area).toBe("activity");
  });
  it("moves with the tasks that take the shown chat away", () => {
    const { store, visits } = owner();
    store.patch({ tasks: { revision: 1, tasks: [chat("a"), chat("b")] } });
    visits.navigate({ area: "chatgpt", taskId: "b" });
    store.patch({ tasks: { revision: 2, tasks: [chat("a")] } });
    expect(store.snapshot().destination.taskId).toBe("a");
    expect(visits.revision()).toBe(1);
  });
  it("tells the host of a new status and of a chat that is gone", () => {
    const tasks = initial.tasks;
    expect(movesLayout({ status: "stale" })).toBe(true);
    expect(movesLayout({ tasks, destination: initial.destination })).toBe(true);
    expect(movesLayout({ tasks })).toBe(false);
    expect(movesLayout({ destination: initial.destination })).toBe(false);
  });
});
