import { expect, it, vi } from "vitest";
import { initial } from "../window/snapshot";
import { createStore } from "../window/store";
import { createHost } from "./host";

function owner() {
  const store = createStore(
    { ...initial, status: "current" },
    { consequences: [], published: () => {} },
  );
  const world = { booting: false, revision: 0 };
  const visits = { navigate: vi.fn(), travel: vi.fn(), confirm: vi.fn() };
  const layout = {
    revision: () => world.revision,
    present: vi.fn(),
    toggleSidebar: vi.fn(),
    showSidebar: vi.fn(),
    overlay: vi.fn(),
    dismissOverlay: vi.fn(),
  };
  const signin = { invalidate: vi.fn(), observe: vi.fn() };
  const refresh = vi.fn();
  const host = createHost({
    ...store,
    api: { openUpdates: vi.fn() },
    booting: () => world.booting,
    tasksKnown: () => true,
    visits,
    layout,
    signin,
    updatesOpened: vi.fn(),
    refresh,
  });
  const section = (sequence: number, taskId = "") => ({
    action: "navigate-section",
    section: "activity",
    source: "section-shortcut-command",
    eventId: crypto.randomUUID(),
    sequence,
    taskId,
    authWindowGeneration: null,
  });
  return { world, visits, layout, signin, refresh, host, section };
}

it("takes an event once, and no section older than the last", () => {
  const { visits, host, section } = owner();
  const second = section(2);
  host.act(second);
  host.act(second);
  host.act(section(1));
  host.act("nothing");
  expect(visits.navigate).toHaveBeenCalledTimes(1);
  expect(visits.confirm).toHaveBeenCalledTimes(1);
});

it("keeps the section asked while the window starts, until it is moved", () => {
  const { world, visits, layout, host, section } = owner();
  world.booting = true;
  host.act(section(1));
  expect(host.sectionWaits()).toBe(true);
  expect(visits.navigate).not.toHaveBeenCalled();
  host.settleSection();
  expect(visits.navigate).toHaveBeenCalledTimes(1);
  host.act(section(2));
  world.revision++;
  host.settleSection();
  expect(visits.navigate).toHaveBeenCalledTimes(1);
  expect(layout.present).toHaveBeenCalledTimes(1);
  host.act(section(3, "gone"));
  expect(host.waitingSectionSelects()).toBe(false);
  host.settleSection();
  expect(layout.present).toHaveBeenCalledTimes(2);
});
