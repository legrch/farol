import type { WebContents } from "electron";
import { randomUUID } from "node:crypto";
import { setTimeout as delay } from "node:timers/promises";
import {
  createTaskCanceller,
  type TaskCancelOutcome,
} from "../navigation/conversation";
import type { ActiveTurn, TurnCall, TurnRoute } from "./begin";
import type { LiveRoute } from "../surface/live";
import type {
  ChatGptConnectorCheckResult,
  ChatGptSubmissionResult,
} from "./result";
import { runTurn } from "./run";
import { stampTurnScript } from "../scripts";
import type { ChatGptRouteSurface } from "../surface/surface";

export type RouteTurnsPorts = Readonly<{
  live: LiveRoute;
  activity: Readonly<{
    running: () => boolean | null;
    start: (contents: WebContents) => void;
    record: (running: boolean) => void;
  }>;
  // Pins the exact page shown now, or null where there is none.
  captureTarget: () => (() => boolean) | null;
  // Gives the route back after a turn.
  vacate: () => void;
}> &
  Pick<
    TurnRoute,
    | "updateAdmitted"
    | "taskInFlight"
    | "occupy"
    | "open"
    | "observe"
    | "readiness"
    | "runScript"
    | "prepareInstantProfile"
    | "prepareCheckProfile"
  >;

/**
 * The turns of one route, one at a time, and what may end them: which turn is
 * in flight, whether it has been sent, the Cancels and the holds on its Send.
 */
export class RouteTurns {
  // The turn in flight, while one runs, from the start of its preparation to
  // its end.
  private activeTurn: ActiveTurn | null = null;
  // Set when a local Cancel ended the turn in flight before it was sent, so
  // that the turn reports the cancellation and not an unrelated failure.
  private activeTurnLocal: TurnCall["local"] | null = null;
  // Cancels called and not yet answered, by any epoch.
  private cancelsInFlight = 0;
  // The page-turn epoch: a counter that only increases and is never cleared.
  // Every turn Farol submits advances it when it begins, before any effect on a
  // page; a Cancel captures it, and every effect of that Cancel requires it
  // unchanged. "No turn" is not a value.
  private turnEpoch = 0;
  private taskObservationGeneration = 0;
  // The Sends held back (see `hold`): each release, with its epoch, the turn in
  // flight when it was taken, and whether the page still is the one shown then.
  private readonly heldSends = new Map<
    Promise<void>,
    Readonly<{
      epoch: number;
      turn: ActiveTurn | null;
      open: () => void;
      samePage: () => boolean;
    }>
  >();
  private readonly route: TurnRoute;
  private readonly cancelTask: ReturnType<typeof createTaskCanceller>;

  constructor(private readonly ports: RouteTurnsPorts) {
    this.route = this.asTurnRoute();
    this.cancelTask = this.createCanceller();
  }

  /** The page-turn epoch of this route (0 until a turn ran). */
  epoch(): number {
    return this.turnEpoch;
  }

  observationGeneration(): number {
    return this.taskObservationGeneration;
  }

  async run(
    call: Omit<TurnCall, "local">,
  ): Promise<ChatGptConnectorCheckResult | ChatGptSubmissionResult> {
    const local = { cancelled: false };
    const result = await runTurn(this.route, { ...call, local });
    // A turn a local Cancel ended before it was sent reports the cancellation,
    // whichever step noticed it and however that step classifies its failure. A
    // page that is not signed in is such a failure: nothing was sent from it.
    const unsent =
      result.state === "failed_before_submit" ||
      result.state === "not_authenticated";
    return local.cancelled && unsent
      ? {
          ...result,
          state: "failed_before_submit",
          code: "CHATGPT_TASK_CANCELLED",
        }
      : result;
  }

  /**
   * Holds back the Send of the turn of `epoch` until the release this returns.
   * A Cancel that has to ask its owner takes it in the tick it reads the epoch,
   * so that the turn is not sent while the answer is out. Only a Send not yet
   * dispatched waits, and an epoch that is not the current one holds nothing.
   * The Cancel is for the page shown in that tick too: where no turn names a
   * conversation, one that changed before the click is not touched.
   */
  hold(epoch: number): () => void {
    if (epoch !== this.turnEpoch) return () => undefined;
    let open: () => void = () => undefined;
    const released = new Promise<void>((resolve) => (open = resolve));
    const samePage = this.ports.captureTarget() ?? (() => false);
    const turn = this.activeTurn;
    this.heldSends.set(released, { epoch, turn, open, samePage });
    return () => {
      this.heldSends.delete(released);
      open();
    };
  }

  /** `expectedEpoch` is the page-turn epoch the caller's ticket was taken for;
   * without it the Cancel is for the turn of this very tick. */
  cancel(expectedEpoch?: number): Promise<TaskCancelOutcome> {
    // Counted from the call, before the Cancel captures anything, so a turn
    // that begins while its page scripts are pending marks the page.
    this.cancelsInFlight += 1;
    return this.cancelTask(expectedEpoch).finally(() => {
      this.cancelsInFlight -= 1;
    });
  }

  // The route as a turn sees it. Every member reads or writes at the moment it
  // is called.
  private asTurnRoute(): TurnRoute {
    const { ports } = this;
    const { live } = ports;
    return {
      ...ports,
      options: live.options,
      enter: (local) => {
        const generation = ++this.taskObservationGeneration;
        // A Cancel binds this turn from here on, before the first page effect.
        const active = { epoch: ++this.turnEpoch, dispatched: false };
        this.activeTurn = active;
        this.activeTurnLocal = local;
        return { active, generation };
      },
      leave: (active, local) => {
        // The epoch is not touched: it names this turn for good, so nothing
        // that ends or follows it can look like the absence of a turn.
        if (this.activeTurn === active) this.activeTurn = null;
        if (this.activeTurnLocal === local) this.activeTurnLocal = null;
        ports.vacate();
      },
      surface: live.surface,
      documentGeneration: live.documentGeneration,
      observationGeneration: () => this.taskObservationGeneration,
      recordActivity: ports.activity.record,
      markTurn: (contents, epoch) => this.markTurn(contents, epoch),
      heldSends: (epoch) =>
        [...this.heldSends]
          .filter(([, held]) => held.epoch === epoch)
          .map(([released]) => released),
      pollDelay: (ms) => (live.options.taskPollDelay ?? delay)(ms),
    };
  }

  // Leaves the turn's epoch in its page. Page scripts run in the order they
  // are sent, so this needs no wait; a page that cannot take it simply has no
  // mark, and a Cancel is then bound by its own script, never by this.
  //
  // It is left only while a Cancel is in flight: the page's mark exists to refuse
  // the scripts such a Cancel already sent, and a Cancel that starts later takes
  // this turn's epoch and marks the page with it in its own bind.
  private markTurn(contents: WebContents, epoch: number): void {
    if (this.cancelsInFlight === 0) return;
    try {
      void Promise.resolve(
        contents.executeJavaScript(stampTurnScript(epoch), true),
      ).catch(() => undefined);
    } catch {
      // The same: no mark.
    }
  }

  // The turn a waiting Cancel was asked for, although it has ended since. One
  // that ended unsent stays unsent for that Cancel: the Stop the page may show
  // is an older generation's, and the page is not touched.
  private heldTurn(): ActiveTurn | null {
    for (const { epoch, turn } of this.heldSends.values())
      if (epoch === this.turnEpoch && turn !== null) return turn;
    return null;
  }

  private createCanceller() {
    const { live, activity } = this.ports;
    return createTaskCanceller<WebContents, ChatGptRouteSurface>({
      surface: live.surface,
      loaded: live.loaded,
      observation: () => this.taskObservationGeneration,
      // Only the observation the Cancel started on is ended: a turn that began
      // since has moved the generation on and keeps running.
      supersedeObservation: (generation) => {
        if (this.taskObservationGeneration !== generation) return;
        ++this.taskObservationGeneration;
        // A held Send ends now, before the Cancel that holds it lets go.
        for (const { open } of this.heldSends.values()) open();
        // An unsent turn is ended by this; it reports the cancellation. The
        // turn itself keeps the task and the route until every step it started
        // has settled, so nothing overlaps its successor.
        if (
          this.activeTurn !== null &&
          !this.activeTurn.dispatched &&
          this.activeTurnLocal !== null
        )
          this.activeTurnLocal.cancelled = true;
      },
      observedRunning: () => activity.running() === true,
      epoch: () => this.turnEpoch,
      documentGeneration: live.physicalGeneration,
      moved: () =>
        [...this.heldSends.values()].some(
          ({ epoch, samePage }) => epoch === this.turnEpoch && !samePage(),
        ),
      turn: () => {
        const turn = this.activeTurn ?? this.heldTurn();
        return turn === null ? null : { ...turn };
      },
      now: () => Date.now(),
      newToken: () => randomUUID(),
      after: (callback, ms) => {
        const timer = setTimeout(callback, ms);
        return () => clearTimeout(timer);
      },
      delay: (ms) => delay(ms),
      recordStopped: (contents) => {
        if (live.options.onTaskActivityChanged) activity.start(contents);
        activity.record(false);
      },
    });
  }
}
