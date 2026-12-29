// What the host lays out for the window: the area, the sidebar and the sheet
// over it. The presentation follows the snapshot.
import { shellGeometry } from "../../ipc/shell/geometry";
import { browserPresentationAllowed } from "../chat/session/browser";
import type { PreloadApi } from "../contract/preload";
import type { WindowSnapshot } from "../contract/snapshot";
import type { Change, Consequence } from "../kit/change";
import { sheets } from "./destinations";

/** The sidebar a closing overlay leaves behind. */
export function closedOverlayPatch(
  state: WindowSnapshot,
): Partial<WindowSnapshot> {
  return {
    overlay: "none",
    sidebar: state.sidebar === "overlay" ? "rail" : state.sidebar,
  };
}

/** The message of an engine that keeps stopping must not lie behind a sheet. */
export const closedOverStoppedEngine: Consequence = (state, change) =>
  change.engine === "stopped" && state.engine !== "stopped"
    ? { ...change, ...closedOverlayPatch(state) }
    : change;

/** The arguments of the host layout call for the current window state. */
export function layoutArguments(
  state: WindowSnapshot,
  compact: boolean,
): Parameters<PreloadApi["layout"]> {
  const sidebar = compact ? "rail" : state.sidebar;
  return [
    state.destination.area === "chatgpt"
      ? "browser"
      : state.destination.area === "settings" ||
          state.destination.area === "setup"
        ? "settings"
        : "activity",
    state.destination.taskId,
    // The message of an engine that keeps stopping must not lie behind a page.
    state.engine === "stopped" ||
      (state.status !== "current" &&
        !(
          state.destination.area === "chatgpt" &&
          browserPresentationAllowed(state)
        )),
    false,
    sidebar,
    state.overlay === "none"
      ? "none"
      : state.overlay === "search"
        ? "quick-switcher"
        : "task-menu",
    // Retain the existing host wire geometry; there is no resizable page list.
    shellGeometry.pageListMin,
  ];
}

type LayoutPorts = Readonly<{
  api: Pick<PreloadApi, "layout">;
  snapshot: () => WindowSnapshot;
  patch: (change: Change) => void;
  disposed: () => boolean;
  compact: () => boolean;
}>;

export type Layout = Readonly<{
  /** Tells the host what is shown now. */
  present: () => void;
  /**
   * How often the owner moved the window or what lies over it: what was asked
   * before the last move is fenced by it.
   */
  revision: () => number;
  move: () => void;
  toggleSidebar: () => void;
  showSidebar: () => void;
  /** The sidebar a started window shows. */
  startSidebar: (saved: WindowSnapshot["sidebar"]) => void;
  overlay: (kind: WindowSnapshot["overlay"]) => void;
  dismissOverlay: () => void;
}>;

export function createLayout(ports: LayoutPorts): Layout {
  let revision = 0;
  // The menu asked for the sidebar: the saved default does not hide it.
  let sidebarAsked = false;

  function present(): void {
    if (ports.disposed()) return;
    ports.api.layout(...layoutArguments(ports.snapshot(), ports.compact()));
  }

  return {
    present,
    revision: () => revision,
    move() {
      revision++;
    },
    toggleSidebar() {
      if (ports.disposed()) return;
      revision++;
      ports.patch({
        sidebar: ports.snapshot().sidebar === "full" ? "rail" : "full",
      });
      present();
    },
    showSidebar() {
      if (ports.disposed()) return;
      sidebarAsked = true;
      ports.patch({ sidebar: "full" });
      present();
    },
    startSidebar(saved) {
      ports.patch({ sidebar: sidebarAsked ? "full" : saved });
    },
    overlay(kind) {
      if (kind !== "none" && !sheets.includes(kind)) return;
      if (ports.disposed()) return;
      revision++;
      ports.patch({ overlay: kind });
      present();
    },
    dismissOverlay() {
      if (ports.disposed()) return;
      revision++;
      ports.patch(closedOverlayPatch(ports.snapshot()));
      present();
    },
  };
}
