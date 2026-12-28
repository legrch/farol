import { describe, expect, it, vi } from "vitest";
import type { Destination } from "../contract/destination";
import type { WindowSnapshot } from "../contract/snapshot";
import { initial } from "../window/snapshot";
import { createStore } from "../window/store";
import {
  closedOverlayPatch,
  closedOverStoppedEngine,
  createLayout,
  layoutArguments,
} from "./layout";

const snap = (patch: Partial<WindowSnapshot> = {}): WindowSnapshot => ({
  ...initial,
  ...patch,
});
const dest = (patch: Partial<Destination>): Destination => ({
  ...initial.destination,
  ...patch,
});

describe("overlay closing", () => {
  it("closes the overlay and demotes only an overlay sidebar", () => {
    expect(closedOverlayPatch(snap({ sidebar: "overlay" }))).toEqual({
      overlay: "none",
      sidebar: "rail",
    });
    expect(closedOverlayPatch(snap({ sidebar: "full" }))).toEqual({
      overlay: "none",
      sidebar: "full",
    });
  });
});

describe("layoutArguments", () => {
  it("maps areas to host sections and overlays to host overlays", () => {
    const args = (patch: Partial<WindowSnapshot>, compact = false) =>
      layoutArguments(snap(patch), compact);
    expect(args({ destination: dest({ area: "chatgpt" }) })[0]).toBe("browser");
    expect(args({ destination: dest({ area: "setup" }) })[0]).toBe("settings");
    expect(args({ destination: dest({ area: "settings" }) })[0]).toBe(
      "settings",
    );
    expect(args({ destination: dest({ area: "home" }) })[0]).toBe("activity");
    expect(args({ overlay: "search" })[5]).toBe("quick-switcher");
    expect(args({ overlay: "update-recovery" })[5]).toBe("task-menu");
    expect(args({ overlay: "none" })[5]).toBe("none");
  });
  it("hides the ChatGPT page only of an engine that keeps stopping", () => {
    const hidden = (engine: "restarting" | "stopped") =>
      layoutArguments(
        snap({
          destination: dest({ area: "chatgpt" }),
          buildId: "b",
          status: "stale",
          engine,
        }),
        false,
      )[2];
    expect(hidden("restarting")).toBe(false);
    expect(hidden("stopped")).toBe(true);
  });
  it("forces a rail on a compact viewport and never sets feedback", () => {
    const wide = layoutArguments(snap({ sidebar: "full" }), false);
    const compact = layoutArguments(snap({ sidebar: "full" }), true);
    expect(wide[4]).toBe("full");
    expect(compact[4]).toBe("rail");
    expect(wide[3]).toBe(false);
  });
  it("reports setup-open only while the window is not current", () => {
    expect(layoutArguments(snap({ status: "current" }), false)[2]).toBe(false);
    expect(
      layoutArguments(
        snap({ status: "stale", destination: dest({ area: "home" }) }),
        false,
      )[2],
    ).toBe(true);
  });
});

describe("the presentation sent to the host", () => {
  function owner() {
    const store = createStore(initial, {
      consequences: [closedOverStoppedEngine],
      published: () => {},
    });
    const api = { layout: vi.fn() };
    const layout = createLayout({ ...store, api, compact: () => false });
    return { store, api, layout };
  }
  it("waits while an update is applied, and is sent once after it", () => {
    const { store, api, layout } = owner();
    store.patch({ update: { phase: "applying" } as never });
    layout.present();
    layout.overlay("search");
    layout.toggleSidebar();
    expect(api.layout).not.toHaveBeenCalled();
    expect(layout.revision()).toBe(0);
    store.patch({ update: initial.update });
    layout.presentHeld();
    layout.presentHeld();
    expect(api.layout).toHaveBeenCalledTimes(1);
  });
  it("counts every move of what lies over the window", () => {
    const { store, layout } = owner();
    layout.overlay("search");
    layout.overlay("nothing-known" as never);
    layout.dismissOverlay();
    layout.toggleSidebar();
    expect(layout.revision()).toBe(3);
    expect(store.snapshot().overlay).toBe("none");
  });
  it("keeps the sidebar a menu asked for over the saved one", () => {
    const { store, layout } = owner();
    layout.startSidebar("rail");
    expect(store.snapshot().sidebar).toBe("rail");
    layout.showSidebar();
    layout.startSidebar("rail");
    expect(store.snapshot().sidebar).toBe("full");
  });
  it("closes a sheet over an engine that was given up on", () => {
    const { store, layout } = owner();
    layout.overlay("search");
    store.patch({ engine: "stopped" });
    expect(store.snapshot().overlay).toBe("none");
  });
});
