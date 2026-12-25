import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import {
  taskOf,
  tasksOf,
  taskSteps,
  type TaskOwner,
  type TaskQuery,
} from "./owner";
import {
  ProductTaskCommandResultSchema,
  type ProductTask,
} from "../../../src/modules/chat/contract/product-task";
import type { RouteBTaskLifecycle } from "../runtime/lifecycle";
import type { RouteCancellation } from "../provider/remote";
import type { RouteTurns } from "./turns";
import type {
  ShellOverlay,
  SurfaceSection,
} from "../../../src/apps/desktop/surface-layout";

// The `task.*` commands the renderer sends: activate, create, rename, pin,
// close and cancel. Main keeps every owner, the surface and the layout; each
// `let` there is a late getter or a setter here, so a change made while a
// command awaits is seen at the next read. The task owner, the route map, the
// gate and the lifecycle are the owners' own objects, shared by reference. A
// task is changed only through its owner, which answers what became of the
// change. The command is parsed by the caller's schema and the result is the
// caller's type: nothing here knows either contract. Whether a command may go
// on, and in which order it is refused, is Go's: this side tells it what only
// the desktop knows. A refusal returns at once and nothing here retries.

export type TaskCommandError =
  | "TASK_COMMAND_INVALID"
  | "TASKS_UNAVAILABLE"
  | "CHATGPT_CONNECTION_NOT_VERIFIED"
  | "TASK_CAPACITY_REACHED"
  | "TASK_ROUTE_UNAVAILABLE"
  | "TASK_NOT_FOUND"
  | "TASK_SURFACE_UNREACHABLE"
  | "TASK_OPERATION_IN_PROGRESS"
  | "TASK_STATE_UNAVAILABLE"
  | "TASK_OUTCOME_UNKNOWN"
  | "TASK_NOT_RUNNING"
  | "TASK_CANCEL_FAILED"
  | "TASK_CANCEL_PAGE_CHANGED"
  | "TASK_CANCEL_NOT_YET_BOUND"
  | "AGENT_ALREADY_RUNNING"
  | "AGENT_ASSIGNMENT_OUTCOME_UNKNOWN";

export type TaskCommand =
  | Readonly<{ kind: "task.create-chatgpt" }>
  | Readonly<{ kind: "task.activate"; taskId: string }>
  | Readonly<{ kind: "task.rename"; taskId: string; label: string }>
  | Readonly<{ kind: "task.pin"; taskId: string; pinned: boolean }>
  | Readonly<{ kind: "task.close"; taskId: string }>
  | Readonly<{ kind: "task.cancel"; taskId: string }>;

export type TaskCommandParse =
  Readonly<{ success: true; data: TaskCommand }> | Readonly<{ success: false }>;

// The codes a command's result may carry, as its contract has them.
const COMMAND_ERRORS: ReadonlySet<string> = new Set(
  ProductTaskCommandResultSchema.options[1].shape.error.options,
);

// What a command does to a route: retitle it and cancel its active turn.
type TaskRoute = Pick<
  ChatGptRoute,
  "setTitle" | "cancelActiveTask" | "holdSend"
>;

// What a Cancel that did not prove the stop answers.
const TURN_CANCEL_FAILURES: Readonly<
  Record<Exclude<RouteCancellation, "cancelled">, TaskCommandError>
> = {
  not_running: "TASK_NOT_RUNNING",
  // The page is not the one this Cancel is bound to: nothing was clicked.
  page_changed: "TASK_CANCEL_PAGE_CHANGED",
  // The turn's own message has not been seen on its conversation yet: nothing
  // was clicked, and the owner can ask again.
  not_yet_bound: "TASK_CANCEL_NOT_YET_BOUND",
  outcome_unknown: "TASK_CANCEL_FAILED",
  unavailable: "TASK_STATE_UNAVAILABLE",
};

export type TaskCommandsPorts<Result> = Readonly<{
  parseCommand: (value: unknown) => TaskCommandParse;
  taskFailure: (error: TaskCommandError) => Result;
  taskSuccess: (taskId: string | null) => Result;
  desktopAdmission: Readonly<{
    closed: () => boolean;
    engineDown: () => boolean;
    // Until its release no slow effect of Go is waited for past its limit.
    hurry: () => () => void;
  }>;
  demoMode: boolean;
  taskMutations: Readonly<{
    tryEnter: () => Readonly<{ release: () => void }> | null;
  }>;
  owner: Pick<
    TaskOwner,
    | "steps"
    | "state"
    | "ref"
    | "read"
    | "admit"
    | "cancel"
    | "cancelled"
    | "observe"
    | "edit"
  >;
  // The owner can save a change.
  writable: () => boolean;
  // The task route's page-turn epoch, read now; null when it has no route.
  turnEpoch: (taskId: string) => number | null;
  // The Route B turns Go decides, which are also what cancels one.
  routeTurns: Pick<RouteTurns, "turn" | "cancel">;
  liveTaskRoutes: Map<string, TaskRoute>;
  selectedTaskId: () => string;
  setSelectedTaskId: (value: string) => void;
  setSection: (value: SurfaceSection) => void;
  setShellOverlay: (value: ShellOverlay) => void;
  setSetupOpen: (value: boolean) => void;
  chatGptRoute: () => unknown;
  routeBTaskLifecycle: Pick<RouteBTaskLifecycle, "close">;
  applyLayout: () => void;
  publishLayout: () => void;
  publishTasksState: () => void;
  openLiveTaskSurface: (taskId: string) => Promise<boolean>;
  chatGptTaskAdmissionReady: () => boolean;
  createLiveChatGptRoute: (taskId: string, label: string) => TaskRoute;
  // Records that what became of an earlier version's Agent is not known.
  recordAgentUnknown: (task: ProductTask) => Promise<void>;
}>;

export function createTaskCommands<Result>(ports: TaskCommandsPorts<Result>) {
  const {
    parseCommand,
    taskFailure,
    taskSuccess,
    desktopAdmission,
    demoMode,
    taskMutations,
    owner,
    writable,
    turnEpoch,
    routeTurns,
    liveTaskRoutes,
    selectedTaskId,
    setSelectedTaskId,
    setSection,
    setShellOverlay,
    setSetupOpen,
    chatGptRoute,
    routeBTaskLifecycle,
    applyLayout,
    publishLayout,
    publishTasksState,
    openLiveTaskSurface,
    chatGptTaskAdmissionReady,
    createLiveChatGptRoute,
    recordAgentUnknown,
  } = ports;

  // What a rename or a pin that was not kept answers.
  const editFailure = (answer: { status: string; code: string }): Result =>
    taskFailure(
      answer.status === "unknown"
        ? "TASK_OUTCOME_UNKNOWN"
        : answer.code === "TASK_NOT_FOUND"
          ? "TASK_NOT_FOUND"
          : "TASK_STATE_UNAVAILABLE",
    );

  // A refusal under its code where a command answers with that code; another,
  // such as one that is a thread admission's, as state that is unavailable.
  const refused = (code: string): Result =>
    taskFailure(
      COMMAND_ERRORS.has(code)
        ? (code as TaskCommandError)
        : "TASK_STATE_UNAVAILABLE",
    );

  // What each kind of command is called where it is judged.
  const VERBS: Readonly<Record<TaskCommand["kind"], TaskQuery["command"]>> = {
    "task.create-chatgpt": "create",
    "task.activate": "activate",
    "task.rename": "rename",
    "task.pin": "pin",
    "task.close": "close",
    "task.cancel": "cancel",
  };

  // A Cancel is never queued behind another and never takes another's result.
  // Whatever a Cancel authorizes (the turn, the document, the page) is captured
  // when it is admitted and is only valid for the attempt that captured it, so
  // a request that waited would act on an identity it did not capture. While
  // any task mutation is in flight (a Cancel's own attempt, which holds the
  // gate from its admission to its persisted result, included) `run` therefore
  // refuses at once with `TASK_OPERATION_IN_PROGRESS`: nothing is clicked,
  // nothing is recorded, the task stays as it was, and the owner can ask again
  // when the first attempt has settled. A Cancel reads the turn's epoch and
  // holds its unsent Send in the tick it is admitted, then takes its ticket;
  // the route, which captures the page when called, refuses to click for any
  // later epoch.
  async function run(value: unknown): Promise<Result> {
    const command = parseCommand(value);
    if (!command.success) return taskFailure("TASK_COMMAND_INVALID");
    // The judge is not there. The answer is the one it gives while the desktop
    // takes no command: nothing was done, and the owner can ask again.
    if (desktopAdmission.engineDown())
      return taskFailure("TASK_OPERATION_IN_PROGRESS");
    // Claimed before anything is awaited, so that two commands can never both
    // be told that no other one holds it.
    const mutation = taskMutations.tryEnter();
    const unhurried =
      command.data.kind === "task.cancel" ? desktopAdmission.hurry() : null;
    try {
      const desktop = {
        closed: desktopAdmission.closed(),
        demo: demoMode,
        pending: mutation === null,
        writable: writable(),
      };
      const data = command.data;
      const query = {
        ...desktop,
        command: VERBS[data.kind],
        ...("taskId" in data ? { task: data.taskId } : {}),
      };
      // A close and a Cancel carry more, and are judged where it is taken.
      if (data.kind !== "task.close" && data.kind !== "task.cancel") {
        const judged = await taskSteps(owner, {
          ...query,
          ...(data.kind === "task.create-chatgpt"
            ? {
                ready: chatGptTaskAdmissionReady(),
                page: Boolean(chatGptRoute()),
              }
            : {}),
        });
        // Showing a held task's page stores nothing, so an open desktop shows
        // it also where the Go core that would judge it is gone, which is where
        // the tasks can no longer be changed. A live core's answer that cannot
        // be read permits nothing.
        const shown =
          !judged.ok &&
          judged.unanswered &&
          !writable() &&
          data.kind === "task.activate" &&
          !desktop.closed &&
          !desktop.demo &&
          !desktop.pending &&
          owner.ref(data.taskId) !== null;
        if (!judged.ok && !shown) {
          return refused(judged.code);
        }
      }
      if (command.data.kind === "task.activate") {
        setSelectedTaskId(command.data.taskId);
        setSection("browser");
        setShellOverlay("none");
        applyLayout();
        publishLayout();
        return (await openLiveTaskSurface(command.data.taskId))
          ? taskSuccess(command.data.taskId)
          : taskFailure("TASK_SURFACE_UNREACHABLE");
      }
      if (command.data.kind === "task.rename") {
        const ref = owner.ref(command.data.taskId);
        if (!ref) return taskFailure("TASK_NOT_FOUND");
        const renamed = await owner.edit(ref, { label: command.data.label });
        if (renamed.status !== "done") return editFailure(renamed);
        liveTaskRoutes
          .get(command.data.taskId)
          ?.setTitle(`${command.data.label.trim()} · Farol`);
        publishTasksState();
        return taskSuccess(command.data.taskId);
      }
      if (command.data.kind === "task.pin") {
        const ref = owner.ref(command.data.taskId);
        if (!ref) return taskFailure("TASK_NOT_FOUND");
        const pinned = await owner.edit(ref, { pinned: command.data.pinned });
        if (pinned.status !== "done") return editFailure(pinned);
        publishTasksState();
        return taskSuccess(command.data.taskId);
      }
      if (command.data.kind === "task.close") {
        const { taskId } = command.data;
        const closed = await routeBTaskLifecycle.close(taskId, desktop);
        if (!closed.ok) return refused(closed.code);
        const tasks = tasksOf(owner).tasks;
        setSelectedTaskId(
          selectedTaskId() === command.data.taskId
            ? (tasks[0]?.taskId ?? "")
            : selectedTaskId(),
        );
        setShellOverlay("none");
        publishTasksState();
        applyLayout();
        publishLayout();
        return taskSuccess(selectedTaskId() || null);
      }
      if (command.data.kind === "task.cancel") {
        const task = taskOf(owner, command.data.taskId);
        const ref = owner.ref(command.data.taskId);
        const route = mutation
          ? liveTaskRoutes.get(command.data.taskId)
          : undefined;
        // The turn this Cancel is for is taken now, before anything is awaited
        // between the admission of this command and here: the page's epoch,
        // and the turn Go runs for the task's thread, if one does.
        const epoch = turnEpoch(command.data.taskId);
        const turn = routeTurns.turn(command.data.taskId);
        // Held in that same tick, on every path: a turn not sent yet must not
        // be sent while the answer is out, and the Cancel is for the page shown
        // now. What stops it then does so with it still unsent; otherwise the
        // release lets it go on.
        const release = route?.holdSend(epoch ?? -1);
        try {
          const judged = await taskSteps(owner, {
            ...query,
            route: route !== undefined,
            ...(turn === "none" || turn === "left"
              ? {}
              : { turn: turn === "admitting" ? "admitting" : "running" }),
          });
          if (!judged.ok) return refused(judged.code);
          // What the desktop holds no more of is nothing it can stop.
          if (!task || !ref) return taskFailure("TASK_NOT_FOUND");
          if (judged.steps[0] === "agent") {
            // An earlier version's Agent: nothing is left to stop or to take,
            // and what became of it is not known. The record says so, and the
            // task can be closed.
            await recordAgentUnknown(task);
            return taskFailure("AGENT_ASSIGNMENT_OUTCOME_UNKNOWN");
          }
          // Go passes only a Cancel with a page and a turn that can be named.
          if (!route || turn === "admitting") {
            return taskFailure("TASK_NOT_FOUND");
          }
          if (turn === "left") {
            // A page of a Go core that is gone: the core of now knows no turn
            // to take a ticket for, and the task stays unknown.
            const result = await route.cancelActiveTask(epoch ?? -1);
            return result === "cancelled"
              ? taskSuccess(command.data.taskId)
              : taskFailure(TURN_CANCEL_FAILURES[result]);
          }
          if (turn !== "none") {
            // Go's turn: it takes the ticket, asks this process to stop the
            // page and writes the result.
            const result = await routeTurns.cancel(command.data.taskId, turn);
            // What it wrote is shown with this answer.
            await owner.read();
            return result === "cancelled"
              ? taskSuccess(command.data.taskId)
              : taskFailure(TURN_CANCEL_FAILURES[result]);
          }
          // A page's own work (a Browser task, a summary, a manual or restored
          // page): a ticket of no turn.
          const admitted = await owner.cancel(ref, 0);
          if (admitted.status !== "done") {
            // Nothing was clicked, whatever became of the ticket.
            if (admitted.status === "unknown") {
              return taskFailure("TASK_CANCEL_FAILED");
            }
            if (admitted.status === "unavailable") {
              return taskFailure("TASK_STATE_UNAVAILABLE");
            }
            return taskFailure(
              admitted.code === "TASK_NOT_FOUND" ||
                admitted.code === "AGENT_ALREADY_RUNNING" ||
                admitted.code === "TASK_STATE_UNAVAILABLE"
                ? admitted.code
                : "TASK_NOT_RUNNING",
            );
          }
          // The route checks the epoch again before it clicks. Only a missing
          // route has none, and that was refused above.
          const result = await route.cancelActiveTask(epoch ?? -1);
          // Nothing was clicked, so the task and its record stay exactly as
          // they were.
          if (
            result === "not_running" ||
            result === "page_changed" ||
            result === "not_yet_bound"
          ) {
            return taskFailure(TURN_CANCEL_FAILURES[result]);
          }
          // A route that is gone, or on another turn by now, leaves nothing to
          // write to. The receipt below is the click's own, never a refusal:
          // the page was touched. So the owner's answer, a failed save it
          // surfaces included, changes nothing.
          if (turnEpoch(command.data.taskId) === epoch) {
            await owner.cancelled(
              admitted.value.ticket,
              0,
              result === "cancelled" ? "cancelled" : "outcome_unknown",
            );
          }
          return result === "cancelled"
            ? taskSuccess(command.data.taskId)
            : taskFailure("TASK_CANCEL_FAILED");
        } finally {
          release?.();
        }
      }

      const admitted = await owner.admit({ origin: "owner" });
      if (admitted.status !== "done") {
        const { code } = admitted;
        if (admitted.status === "unknown") {
          return taskFailure("TASK_OUTCOME_UNKNOWN");
        }
        return taskFailure(
          admitted.status === "refused" &&
            (code === "TASK_CAPACITY_REACHED" ||
              code === "TASK_ROUTE_UNAVAILABLE")
            ? code
            : "TASK_STATE_UNAVAILABLE",
        );
      }
      const task = admitted.value;
      const route = createLiveChatGptRoute(task.taskId, task.label);
      liveTaskRoutes.set(task.taskId, route);
      setSelectedTaskId(task.taskId);
      setSection("browser");
      setSetupOpen(false);
      setShellOverlay("none");
      publishTasksState();
      publishLayout();
      if (!(await openLiveTaskSurface(task.taskId))) {
        return taskFailure("TASK_SURFACE_UNREACHABLE");
      }
      return taskSuccess(task.taskId);
    } finally {
      unhurried?.();
      mutation?.release();
    }
  }

  return { run };
}
