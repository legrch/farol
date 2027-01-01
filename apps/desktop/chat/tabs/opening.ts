import type {
  ProductTaskLifecycle,
  ProductTasksState,
} from "../../ipc/task/task";
import type {
  RegistryAnswer,
  TaskOwner,
  RemoteTaskOwnerPorts,
  TaskRegistryClient,
} from "./owner";

type Route = ReturnType<RemoteTaskOwnerPorts["createLiveChatGptRoute"]>;
type State =
  | { kind: "initial" }
  | { kind: "requested" }
  | { kind: "blocked" }
  | { kind: "unknown" }
  | { kind: "ready"; client: TaskRegistryClient };

const openPauseMs = 5_000;

export function createOpening(
  ports: RemoteTaskOwnerPorts,
  owner: {
    sealed: () => boolean;
    shownRevision: () => number;
    ask: (go: TaskRegistryClient) => Promise<RegistryAnswer<ProductTasksState>>;
    unavailable: Extract<RegistryAnswer<never>, { status: "unavailable" }>;
    takeOver: (
      kept: ReadonlyMap<string, ProductTaskLifecycle>,
      revision: number,
      shown: number,
    ) => Promise<void>;
  },
) {
  let state: State = { kind: "initial" };
  let openAgainAt: number | null = null;
  let latest = 0;
  let restored = false;
  let unconfirmed = false;
  let doubtedBy: TaskRegistryClient | null = null;

  function request() {
    openAgainAt = null;
    const mine = ++latest;
    const start = state.kind === "initial";
    if (start) state = { kind: "requested" };
    return async () => {
      const answer = await open(start);
      // Only the last open asked for says whether to ask again: an earlier
      // refusal must not repeat a later one whose answer was lost.
      if (
        mine === latest &&
        (answer.status === "refused" || answer.status === "unavailable")
      ) {
        openAgainAt = performance.now() + openPauseMs;
      }
      return answer;
    };
  }

  async function open(
    start: boolean,
  ): Promise<RegistryAnswer<ProductTasksState>> {
    const go = ports.registry();
    // Nothing is shown before the routes exist. A failed retry cannot undo
    // an earlier unknown answer or hide the last core's pages.
    if (state.kind === "requested") state = { kind: "blocked" };
    if (!go || owner.sealed()) return owner.unavailable;
    const shown = owner.shownRevision();
    const answer = await owner.ask(go);
    if (answer.status === "unknown") {
      if (state.kind !== "ready") state = { kind: "unknown" };
      doubt(go);
    }
    if (answer.status !== "done") return answer;
    try {
      restore(go, answer.value, start);
    } catch {
      return owner.unavailable;
    }
    const last = given();
    state = { kind: "ready", client: go };
    if (last === null) {
      if (doubtedBy !== null && doubtedBy !== go) unconfirmed = false;
    } else if (last !== go) {
      const kept = reconcile(answer.value, last.state);
      await owner.takeOver(kept, answer.value.revision, shown);
    }
    return answer;
  }

  function reconcile(
    state: ProductTasksState,
    before: ProductTasksState | null,
  ) {
    const kept = new Map(
      state.tasks.map((task) => [task.taskId, task.lifecycle]),
    );
    for (const { taskId } of before?.tasks ?? []) {
      if (kept.has(taskId)) continue;
      ports.liveTaskRoutes.get(taskId)?.dispose();
      ports.liveTaskRoutes.delete(taskId);
    }
    const selected = ports.selectedTaskId();
    if (selected !== "" && !kept.has(selected)) {
      ports.setSelectedTaskId(state.tasks[0]?.taskId ?? "");
      ports.selectionMoved();
    }
    return kept;
  }

  // A route for every task that has none, or no new one.
  function restore(
    go: TaskOwner,
    state: ProductTasksState,
    start: boolean,
  ): void {
    const staged = new Map<string, Route>();
    try {
      for (const { taskId, label } of state.tasks) {
        if (ports.liveTaskRoutes.has(taskId)) continue;
        staged.set(
          taskId,
          ports.createLiveChatGptRoute(
            taskId,
            label,
            go.conversationUrl(taskId) ?? ports.chatGptHomeUrl(),
          ),
        );
      }
    } catch (error) {
      for (const route of staged.values()) route.dispose();
      throw error;
    }
    for (const [taskId, route] of staged) {
      ports.liveTaskRoutes.set(taskId, route);
    }
    // A file that was never written has revision 0 and no task. Only the open
    // of the start selects: a later one leaves the selection as the owner has
    // it, who may be on the home page.
    restored = state.revision > 0 || state.tasks.length > 0;
    if (restored && start) {
      ports.setSelectedTaskId(state.tasks[0]?.taskId ?? "");
    }
  }

  function given() {
    return state.kind === "ready" ? state.client : null;
  }

  function source() {
    return given() ?? ports.registry();
  }

  function held() {
    return state.kind === "blocked" || state.kind === "unknown"
      ? null
      : (source()?.state ?? null);
  }

  function current() {
    const go = ports.registry();
    return given() === null || given() === go ? go : null;
  }

  function doubt(go: TaskRegistryClient) {
    doubtedBy = go;
    unconfirmed = true;
  }

  return {
    request,
    source,
    held,
    current,
    doubt,
    get reached() {
      return state.kind === "ready" || state.kind === "unknown";
    },
    get restored() {
      return restored;
    },
    get retryDue() {
      return openAgainAt !== null && performance.now() >= openAgainAt;
    },
    get unconfirmed() {
      return unconfirmed;
    },
    loseAnswer() {
      unconfirmed = true;
    },
    confirm() {
      unconfirmed = false;
    },
  };
}
