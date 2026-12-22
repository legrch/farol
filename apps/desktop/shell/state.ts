import type { BrowserWindow } from "electron";
import type { surfaceCells } from "../host/state";
import type { MainWindowState } from "../window/main";
import type { TaskSurfaceState } from "../window/surface";
import type { NavigationState } from "./navigation";

// The window and task-surface adapters borrow their owners through one live
// state object. Main keeps every owner (the window, its presentation flag, the
// runtime, the selected task, the browser-home flag, the admission); this
// builds only the accessors. Each read goes to its port when the property is
// read, never when the object is built, and each write goes back to main's
// owner through its setter at the point the adapter assigns it.

export type WindowStatePorts = Readonly<{
  window: () => BrowserWindow | null;
  setWindow: (window: BrowserWindow | null) => void;
  windowPresentationReady: () => boolean;
  setWindowPresentationReady: (ready: boolean) => void;
  runtime: () => MainWindowState["runtime"];
  runtimeState: () => MainWindowState["runtimeState"];
  quitInProgress: () => boolean;
  installedUpdateAdmission: () => boolean;
  selectedTaskId: () => string;
  browserHomeSurfaceOpen: () => boolean;
  setBrowserHomeSurfaceOpen: (open: boolean) => void;
}>;

export type DesktopWindowState = MainWindowState & TaskSurfaceState;

export function desktopWindowState(
  ports: WindowStatePorts,
): DesktopWindowState {
  return {
    get window() {
      return ports.window();
    },
    set window(value) {
      ports.setWindow(value);
    },
    get windowPresentationReady() {
      return ports.windowPresentationReady();
    },
    set windowPresentationReady(value) {
      ports.setWindowPresentationReady(value);
    },
    get runtime() {
      return ports.runtime();
    },
    get runtimeState() {
      return ports.runtimeState();
    },
    get quitInProgress() {
      return ports.quitInProgress();
    },
    get installedUpdateAdmission() {
      return ports.installedUpdateAdmission();
    },
    get selectedTaskId() {
      return ports.selectedTaskId();
    },
    get browserHomeSurfaceOpen() {
      return ports.browserHomeSurfaceOpen();
    },
    set browserHomeSurfaceOpen(value) {
      ports.setBrowserHomeSurfaceOpen(value);
    },
  };
}

/** The navigation adapter's view of the surface cells: every read is late. */
export function navigationState(
  surface: ReturnType<typeof surfaceCells>,
): NavigationState {
  return {
    get section() {
      return surface.section.get();
    },
    set section(value) {
      surface.section.set(value);
    },
    get selectedTaskId() {
      return surface.selectedTaskId.get();
    },
    set selectedTaskId(value) {
      surface.selectedTaskId.set(value);
    },
    get setupOpen() {
      return surface.setupOpen.get();
    },
    set setupOpen(value) {
      surface.setupOpen.set(value);
    },
    get checkFeedbackVisible() {
      return surface.checkFeedbackVisible.get();
    },
    set checkFeedbackVisible(value) {
      surface.checkFeedbackVisible.set(value);
    },
    get sidebarMode() {
      return surface.sidebarMode.get();
    },
    set sidebarMode(value) {
      surface.sidebarMode.set(value);
    },
    get sidebarWidth() {
      return surface.sidebarWidth.get();
    },
    set sidebarWidth(value) {
      surface.sidebarWidth.set(value);
    },
    get shellOverlay() {
      return surface.overlay.get();
    },
    set shellOverlay(value) {
      surface.overlay.set(value);
    },
    get browserHomeSurfaceOpen() {
      return surface.browserHomeOpen.get();
    },
    get navigationShortcuts() {
      return surface.navigationShortcuts.get();
    },
  };
}
