import type { WebContents } from "electron";
import type { BestEffortProfileResult } from "../../../../apps/desktop/chat/ping";
import type { InstantProfileRefusal } from "../../../../apps/desktop/chat/instant";
import type {
  ReadinessObserver,
  TaskScriptDispatchGate,
  TaskScriptRunner,
} from "../../../../apps/desktop/chat/observe";
import {
  connectorTimingElapsed,
  taskDeadline,
  type TaskProfile,
} from "../../../../apps/desktop/chat/task";
import { raceDeadline } from "../../../pkg/deadline/deadline";
import { monotonicClock, monotonicNow } from "./clock";
import type { ChatGptTaskObserver } from "./observer";
import type { ChatGptPageObservation } from "./policy";
import { TurnSeen } from "./result";
import type { StagedChatGptAttachment } from "./staging";
import type { ChatGptOpenResult, ChatGptRouteSurface } from "./surface";

// What every step of a turn works with: the call, the route it runs on, the
// record of what it has seen, and the marks that name it.

export type TurnCall = Readonly<{
  prompt: string;
  attachments: readonly StagedChatGptAttachment[];
  observer: ChatGptTaskObserver;
  profile: TaskProfile;
  appTarget: Readonly<{ name: string }> | undefined;
  // Set by a Cancel that ends this turn before it was sent.
  local: { cancelled: boolean };
}>;

// The turn in flight, as a Cancel sees it.
export type ActiveTurn = {
  // Every turn has an epoch of its own, so a Cancel of one can never be taken
  // for a Cancel of the next.
  readonly epoch: number;
  // Set when the Send script is about to leave, the first moment the turn may
  // have sent.
  dispatched: boolean;
};

// The route, as one turn sees it. Every read is live: it asks the route at the
// moment the step needs the answer, and nothing here is a copy.
export type TurnRoute = Readonly<{
  options: Readonly<{
    e2eOrigin: string | null;
    requiredAppName?: string;
    publicOutputProfile?: "message-anchors-v1";
    taskTimeoutMs?: number;
    taskPollMs?: number;
  }>;
  updateAdmitted: () => boolean;
  taskInFlight: () => boolean;
  // Takes the route for a turn, before anything is observed.
  occupy: () => void;
  // Names the turn: from here on a Cancel binds it.
  enter: (
    local: TurnCall["local"],
  ) => Readonly<{ active: ActiveTurn; generation: number }>;
  // Gives the route back. Marks of another turn stay.
  leave: (active: ActiveTurn, local: TurnCall["local"]) => void;
  surface: () => ChatGptRouteSurface | null;
  documentGeneration: () => number;
  observationGeneration: () => number;
  open: () => Promise<ChatGptOpenResult>;
  observe: () => Promise<ChatGptPageObservation>;
  readiness: Pick<
    ReadinessObserver<ChatGptRouteSurface>,
    "latest" | "sequence" | "invalidate"
  >;
  runScript: TaskScriptRunner<WebContents>;
  prepareInstantProfile: (
    candidate: ChatGptRouteSurface,
    temporary: boolean,
    deadline: number,
    generation: number,
  ) => Promise<InstantProfileRefusal | null>;
  prepareCheckProfile: (
    candidate: ChatGptRouteSurface,
    deadline: number,
    generation: number,
  ) => Promise<BestEffortProfileResult>;
  recordActivity: (running: boolean) => void;
  // Leaves the epoch in the page; nothing waits for it.
  markTurn: (contents: WebContents, epoch: number) => void;
  // The releases of every hold on the Send of this epoch.
  heldSends: (epoch: number) => readonly Promise<void>[];
  pollDelay: (ms: number) => Promise<void>;
}>;

export type Turn = Readonly<{
  call: TurnCall;
  route: TurnRoute;
  seen: TurnSeen;
  active: ActiveTurn;
  requiredAppName: string | undefined;
  // The observation this turn began. It is compared by `superseded` alone.
  generation: number;
  deadline: number;
  // The explicit connection check ("Ping") is Farol's own check, not a system
  // operation. It is best effort and has no exactly-once guarantee: it binds no
  // document identity, so a page that moves, a double click or an interruption
  // at worst sends the check twice or not at all. Only the ordinary task routes
  // keep the identity fences.
  ping: boolean;
  // The turn asks for a prepared Instant profile.
  instant: boolean;
  timing: (stage: TimingStage) => void;
  // A Cancel, or a later turn, has ended this one's observation.
  superseded: () => boolean;
  // Called right before an effect on the page, with nothing awaited between.
  throwIfCancelled: () => void;
  execute: (
    contents: WebContents,
    script: string,
    allowNavigationAfter?: boolean | "response",
    gate?: TaskScriptDispatchGate,
  ) => Promise<unknown>;
  observeReadiness: () => Promise<ChatGptPageObservation>;
}>;

type TimingStage = Parameters<
  NonNullable<ChatGptTaskObserver["onConnectorTiming"]>
>[0]["stage"];

function connectorTiming({ appTarget, observer }: TurnCall) {
  const start = performance.now();
  return (stage: TimingStage): void => {
    if (
      !appTarget ||
      !observer.readConnectorReceipt ||
      !observer.onConnectorTiming
    )
      return;
    const elapsedMs = connectorTimingElapsed(start, performance.now());
    if (elapsedMs === null) return;
    try {
      observer.onConnectorTiming({ stage, elapsedMs });
    } catch {
      /* Diagnostics cannot affect the original check. */
    }
  };
}

/** Takes the route and names the turn. The caller owns its `route.leave`. */
export function beginTurn(
  route: TurnRoute,
  call: TurnCall,
  requiredAppName: string | undefined,
): Turn {
  route.occupy();
  const timing = connectorTiming(call);
  timing("started");
  const { active, generation } = route.enter(call.local);
  const deadline = taskDeadline(
    monotonicNow(),
    Boolean(call.observer.manualSubmissionOnly),
    route.options.taskTimeoutMs,
  );
  const superseded = () => generation !== route.observationGeneration();
  return {
    call,
    route,
    seen: new TurnSeen(),
    active,
    requiredAppName,
    generation,
    deadline,
    ping: call.observer.connectionCheck === true,
    instant:
      call.profile === "temporary-instant" ||
      call.profile === "connector-instant",
    timing,
    superseded,
    throwIfCancelled: () => {
      if (superseded()) throw new Error("CHATGPT_TASK_CANCELLED");
    },
    execute: (contents, script, allowNavigationAfter = false, gate) =>
      route.runScript(
        contents,
        script,
        true,
        deadline,
        generation,
        allowNavigationAfter,
        gate,
      ),
    observeReadiness: async () => {
      if (monotonicNow() >= deadline)
        throw new Error("ChatGPT task deadline exceeded");
      return raceDeadline(route.observe(), deadline, monotonicClock, () => {
        route.readiness.invalidate();
        throw new Error("ChatGPT task deadline exceeded");
      });
    },
  };
}
