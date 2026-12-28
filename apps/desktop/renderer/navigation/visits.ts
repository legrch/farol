// The owner of the window's visits: where it goes, back and forward, and what a
// chat that is gone leaves of them.
import type { Destination } from "../contract/destination";
import type { WindowSnapshot } from "../contract/snapshot";
import type { Change, Consequence } from "../kit/change";
import type { SignIn } from "../chat/session/observation";
import type { Browser } from "./browser";
import { validNavigation } from "./destinations";
import {
  canGoBack,
  canGoForward,
  currentDestination,
  initialHistory,
  reduceHistory,
  resolveDestination,
  type History,
} from "./history";
import { closedOverlayPatch, type Layout } from "./layout";

/**
 * The chat to show instead of the shown one, which these tasks no longer hold:
 * the first of them, as main selects. Null while the shown one stays, as a chat
 * the owner closed here does: its page says how the close ended.
 */
export function selectionAfter(
  state: WindowSnapshot,
  tasks: WindowSnapshot["tasks"],
): string | null {
  const shown = state.destination.taskId;
  const holds = (list: WindowSnapshot["tasks"]) =>
    list.tasks.some((task) => task.taskId === shown);
  const close = state.intents[`close:${shown}`];
  if (close && close.state !== "refused") return null;
  return holds(state.tasks) && !holds(tasks) ? mainSelects(tasks) : null;
}

/** The chat main selects in place of one these tasks do not hold. */
function mainSelects(tasks: WindowSnapshot["tasks"]): string {
  return tasks.tasks[0]?.taskId ?? "";
}

/**
 * History travel that lands on a chat the tasks no longer hold, shown as the one
 * main selects and kept so in that entry.
 */
export function withoutGoneTask(
  history: History,
  tasks: WindowSnapshot["tasks"],
): History {
  const destination = currentDestination(history);
  const { taskId } = destination;
  if (taskId === "" || tasks.tasks.some((task) => task.taskId === taskId))
    return history;
  return reduceHistory(history, {
    kind: "replace",
    destination: { ...destination, taskId: mainSelects(tasks) },
  });
}

/** The window state published when navigation pushes a new destination. */
export function navigatePatch(
  state: WindowSnapshot,
  next: Destination,
  history: History,
): Partial<WindowSnapshot> {
  return {
    setupReturn:
      next.area === "setup" &&
      state.destination.area !== "setup" &&
      !state.destination.connectionCheckReturn
        ? state.destination
        : (state.setupReturn ?? null),
    destination: next,
    back: canGoBack(history),
    forward: canGoForward(history),
    ...closedOverlayPatch(state),
  };
}

/** The window state published when history travel lands on an entry. */
export function travelPatch(
  state: WindowSnapshot,
  history: History,
): Partial<WindowSnapshot> {
  return {
    destination: currentDestination(history),
    back: canGoBack(history),
    forward: canGoForward(history),
    ...closedOverlayPatch(state),
  };
}

export type VisitPorts = Readonly<{
  snapshot: () => WindowSnapshot;
  patch: (change: Change) => void;
  disposed: () => boolean;
  /** Whether the window knows yet which tasks there are. */
  tasksKnown: () => boolean;
  layout: Pick<Layout, "move" | "present">;
  browser: Pick<Browser, "travel" | "presentOnNavigation">;
  signin: Pick<SignIn, "onEntry" | "reobserveAfterNavigation">;
}>;

export type Visits = Readonly<{
  navigate: (destination: Partial<Destination>) => void;
  travel: (direction: -1 | 1) => void;
  /** How often the window went somewhere: what fences an answer to a visit. */
  revision: () => number;
  /** Whether the owner chose a task, or left one, since the window opened. */
  taskChosen: () => boolean;
  /** Fills the visits of the start with the task main had selected. */
  restoreTask: (taskId: string) => void;
  /** Puts another destination in the place of the shown one; no visit is added. */
  replace: (destination: Destination) => void;
  /** The host asked for what is shown already: it is told so once. */
  confirm: () => void;
  /** The window leaves a chat that a change of the tasks has taken away. */
  leaveGoneChat: Consequence;
}>;

export function createVisits(ports: VisitPorts): Visits {
  let visits = initialHistory;
  let revision = 0;
  let taskSelections = 0;
  const held = () =>
    ports.disposed() || ports.snapshot().update.phase === "applying";

  function step(direction: -1 | 1): void {
    if (held()) return;
    const wasSignIn = ports.signin.onEntry();
    let traveled = reduceHistory(visits, { kind: "travel", direction });
    if (traveled === visits) return;
    // An earlier entry may name a chat that is gone since.
    if (ports.tasksKnown())
      traveled = withoutGoneTask(traveled, ports.snapshot().tasks);
    ports.layout.move();
    const destination = currentDestination(traveled);
    if (destination.taskId !== ports.snapshot().destination.taskId)
      taskSelections++;
    visits = traveled;
    revision++;
    ports.patch(travelPatch(ports.snapshot(), traveled));
    ports.layout.present();
    ports.browser.presentOnNavigation();
    ports.signin.reobserveAfterNavigation(wasSignIn);
  }

  return {
    navigate(destination) {
      if (held()) return;
      if (!validNavigation(destination)) return;
      if (destination.taskId !== undefined) taskSelections++;
      ports.layout.move();
      const wasSignIn = ports.signin.onEntry();
      const state = ports.snapshot();
      const next = resolveDestination(state.destination, destination);
      if (JSON.stringify(next) === JSON.stringify(state.destination)) {
        if (state.overlay === "search" || state.sidebar === "overlay") {
          ports.patch(closedOverlayPatch(state));
          ports.layout.present();
        }
        ports.browser.presentOnNavigation();
        return;
      }
      visits = reduceHistory(visits, { kind: "push", destination: next });
      revision++;
      ports.patch(navigatePatch(state, next, visits));
      ports.layout.present();
      ports.browser.presentOnNavigation();
      ports.signin.reobserveAfterNavigation(wasSignIn);
    },
    travel(direction) {
      if (held()) return;
      if (!ports.browser.travel(direction, () => step(direction)))
        step(direction);
    },
    revision: () => revision,
    taskChosen: () => taskSelections > 0,
    restoreTask(taskId) {
      visits = reduceHistory(visits, { kind: "adopt-task", taskId });
      ports.patch({ destination: currentDestination(visits) });
    },
    replace(destination) {
      visits = reduceHistory(visits, { kind: "replace", destination });
      ports.patch({ destination });
    },
    confirm() {
      revision++;
      ports.layout.present();
    },
    // main has left a chat that is gone, and so does the window: the shown
    // history entry takes the new chat, so no entry is added.
    leaveGoneChat(state, change) {
      const taskId = change.tasks ? selectionAfter(state, change.tasks) : null;
      if (taskId === null) return change;
      const destination = { ...state.destination, taskId };
      visits = reduceHistory(visits, { kind: "replace", destination });
      return { ...change, destination };
    },
  };
}

/** Whether a published change has to reach the host's layout too. */
export function movesLayout(change: Change): boolean {
  // Only a chat that is gone moves the window in a change of the tasks.
  return (
    change.status !== undefined ||
    (change.tasks !== undefined && change.destination !== undefined)
  );
}
