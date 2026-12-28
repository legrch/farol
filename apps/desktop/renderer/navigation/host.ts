// What the host asks of the window: a section, a step of the history, a sheet or
// a fresh read. Each event counts once, and none older than the last does.
import { ShellActionSchema } from "../../../../src/pkg/ipc/shell";
import type { PreloadApi } from "../contract/preload";
import type { WindowSnapshot } from "../contract/snapshot";
import type { Change } from "../kit/change";
import type { SignIn } from "../chat/session/observation";
import { sectionDestination, type SectionNavigationAction } from "./history";
import { closedOverlayPatch, type Layout } from "./layout";
import type { Visits } from "./visits";

export type HostPorts = Readonly<{
  api: Pick<PreloadApi, "openUpdates">;
  snapshot: () => WindowSnapshot;
  patch: (change: Change) => void;
  disposed: () => boolean;
  booting: () => boolean;
  /** Whether the window knows yet which tasks there are. */
  tasksKnown: () => boolean;
  visits: Pick<Visits, "navigate" | "travel" | "confirm">;
  layout: Pick<
    Layout,
    | "revision"
    | "present"
    | "toggleSidebar"
    | "showSidebar"
    | "overlay"
    | "dismissOverlay"
  >;
  signin: Pick<SignIn, "invalidate" | "observe">;
  /** The Updates surface opened. */
  updatesOpened: () => void;
  refresh: () => void;
}>;

export type Host = Readonly<{
  act: (value: unknown) => void;
  openUpdates: () => void;
  /** Whether a section was asked for while the window starts. */
  sectionWaits: () => boolean;
  /** Whether that section still counts and names a task there is. */
  waitingSectionSelects: () => boolean;
  /** The window has started: goes to that section, or presents what it shows. */
  settleSection: () => void;
  forgetSection: () => void;
}>;

/** The events remembered, so that a repeated one does nothing. */
const seenLimit = 256;

export function createHost(ports: HostPorts): Host {
  const seen = new Set<string>();
  let sequence = 0;
  let authWindowGeneration = -1;
  let waiting: Readonly<{
    action: SectionNavigationAction;
    revision: number;
  }> | null = null;
  const hasTask = (taskId: string) =>
    ports.snapshot().tasks.tasks.some((task) => task.taskId === taskId);

  function goToSection(action: SectionNavigationAction): boolean {
    const { status, update, destination: previous } = ports.snapshot();
    if (
      ports.disposed() ||
      status !== "current" ||
      !ports.tasksKnown() ||
      update.phase === "applying"
    )
      return false;
    if (action.taskId !== "" && !hasTask(action.taskId)) return false;
    ports.patch(closedOverlayPatch(ports.snapshot()));
    ports.visits.navigate(sectionDestination(action));
    // The same destination still needs one host acknowledgement after closing
    // an overlay; navigate does not add history or publish in that case.
    if (ports.snapshot().destination === previous) ports.visits.confirm();
    return true;
  }

  function openUpdates(): void {
    if (ports.disposed() || ports.snapshot().update.phase === "applying")
      return;
    ports.api.openUpdates();
  }

  return {
    openUpdates,
    sectionWaits: () => waiting !== null,
    waitingSectionSelects: () =>
      waiting !== null &&
      waiting.revision === ports.layout.revision() &&
      hasTask(waiting.action.taskId),
    settleSection() {
      const pending = waiting;
      waiting = null;
      if (
        !pending ||
        pending.revision !== ports.layout.revision() ||
        !goToSection(pending.action)
      )
        ports.layout.present();
    },
    forgetSection() {
      waiting = null;
    },
    act(value) {
      const parsed = ShellActionSchema.safeParse(value);
      if (!parsed.success || seen.has(parsed.data.eventId)) return;
      if (seen.size >= seenLimit) seen.delete(seen.values().next().value!);
      seen.add(parsed.data.eventId);
      const action = parsed.data;
      switch (action.action) {
        case "navigate-section":
          if (action.sequence <= sequence) return;
          sequence = action.sequence;
          if (ports.booting())
            waiting = { action, revision: ports.layout.revision() };
          else goToSection(action);
          return;
        case "history-back":
        case "history-forward":
          if (!ports.booting() && ports.snapshot().overlay === "none")
            ports.visits.travel(action.action === "history-back" ? -1 : 1);
          return;
        case "toggle-sidebar":
          return ports.layout.toggleSidebar();
        case "show-sidebar":
          return ports.layout.showSidebar();
        case "open-quick-switcher":
          return ports.layout.overlay("search");
        case "close-overlay":
          return ports.layout.dismissOverlay();
        case "open-updates":
          openUpdates();
          ports.updatesOpened();
          return;
      }
      if (
        action.source === "auth-window-closed" &&
        (action.action === "sign-in-returned" ||
          action.action === "open-settings") &&
        action.authWindowGeneration !== null
      ) {
        if (action.authWindowGeneration <= authWindowGeneration) return;
        authWindowGeneration = action.authWindowGeneration;
        ports.signin.invalidate();
        ports.signin.observe();
      }
      if (action.source === "settings-command")
        ports.visits.navigate({ area: "settings", page: "general" });
      ports.refresh();
    },
  };
}
