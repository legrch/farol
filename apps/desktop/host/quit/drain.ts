import { atDeadline, wallClock } from "../deadline";

// The receipt's on-disk contract (schema, serializer, parser) is owned by
// `host/quit/record/receipt.ts` and shared with the promotion reader; the desktop's
// `recordQuitReceipt` writes exactly `serializeQuitReceipt(receipt, at)`.
export {
  serializeQuitReceipt,
  type QuitReceipt,
  type QuitReceiptInput,
} from "./record/receipt";

export type OwnedCloser = Readonly<{ name: string; close(): Promise<void> }>;

// A phase shares Quit's original absolute deadline. Expiration ends waiting,
// never the original operation or custody of an unknown effect.
export async function withinQuitDeadline<T>(
  original: Promise<T>,
  deadlineAt: number | undefined,
  code: string,
): Promise<T> {
  if (deadlineAt === undefined) return original;
  let cancel: (() => void) | undefined;
  try {
    // The wait ends once the clock is at the deadline, so that whoever asks the
    // clock after it gets the same answer.
    const result = await Promise.race([
      original,
      new Promise<never>((_, reject) => {
        cancel = atDeadline(deadlineAt, wallClock, () =>
          reject(new Error(code)),
        );
      }),
    ]);
    // Timers can be delayed by synchronous work. A late resolution cannot
    // renew the phase or turn an expired wait into confirmation.
    if (Date.now() >= deadlineAt) throw new Error(code);
    return result;
  } finally {
    cancel?.();
  }
}

export type QuitDrainReceipt = Readonly<{
  drained: boolean;
  // Owned children whose exit was not confirmed before the deadline, or
  // whose close failed: the app cannot claim they stopped.
  unconfirmed: readonly string[];
}>;

/** Fixed, content-free Quit stages. Diagnostic only: never authority. */
export type QuitStage =
  | Readonly<{ stage: "drain-entered" }>
  | Readonly<{ stage: "claim-step-failed"; step: string }>
  | Readonly<{ stage: "second-quit" }>
  | Readonly<{ stage: "preparation-begin" }>
  | Readonly<{
      stage: "preparation-end";
      result: "accepted" | "timed-out" | "failed";
    }>
  | Readonly<{ stage: "collect-end"; closers: number }>
  | Readonly<{ stage: "closer-begin"; closer: number; name: string }>
  | Readonly<{
      stage: "closer-end";
      closer: number;
      name: string;
      result: "confirmed" | "failed" | "timed-out";
      code?: string;
    }>
  // A closer or recorder that finished after its terminal result was emitted.
  | Readonly<{ stage: "closer-late"; closer: number; name: string }>
  | Readonly<{ stage: "record-late" }>
  | Readonly<{ stage: "preparation-late" }>
  | Readonly<{ stage: "drain-end"; drained: boolean; unconfirmed: number }>
  | Readonly<{ stage: "record-begin" }>
  | Readonly<{
      stage: "record-end";
      result: "recorded" | "failed" | "timed-out";
    }>
  | Readonly<{ stage: "exit-requested" }>;

/** Must not throw or block; every call is isolated anyway. */
type QuitStageObserver = (stage: QuitStage) => void;

// Bridge and core failures carry a code. Local closers also throw fixed
// identifiers as messages. Never search inside a sentence for an identifier.
// Only the first members of a joined error are read, and none inside them, so
// no error can hold up the Quit that reports it.
function closerCode(error: unknown, joined = false): string | undefined {
  const identifier =
    /^(?:[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)*|[a-z][a-z0-9]*(?:_[a-z0-9]+)*)$/u;
  const valid = (value: unknown): value is string =>
    typeof value === "string" && value.length <= 64 && identifier.test(value);
  try {
    if (!error || typeof error !== "object") return;
    const code = "code" in error ? error.code : undefined;
    if (valid(code)) return code;
    if (error instanceof AggregateError) {
      if (joined) return;
      for (const member of error.errors.slice(0, 16)) {
        const found = closerCode(member, true);
        if (found) return found;
      }
      return;
    }
    if (error instanceof Error) {
      const message = error.message;
      if (valid(message)) return message;
    }
  } catch {
    // An unreadable rejection must still leave a failed stage.
  }
  return undefined;
}

function emit(observer: QuitStageObserver | undefined, stage: QuitStage) {
  if (!observer) return;
  try {
    observer(stage);
  } catch {
    // Observation can never change Quit.
  }
}

/**
 * Diagnostics are delivered synchronously at the event's source, so their
 * order and time are the event's own. Sinks must be constant-time captures
 * (the trace enqueues; serialization and I/O happen later off this path).
 */
/**
 * One Quit phase's terminal report. Whichever comes first, the phase's own
 * settlement or its deadline timer, decides the single terminal result; a
 * settlement observed at or after the absolute deadline is a timeout even if
 * the overdue timer has not run yet. A settlement after the terminal result
 * is reported once more, as a separate late event, and changes nothing.
 */
function phaseTerminal<R extends string>(ports: {
  end(result: R | "timed-out", error?: unknown): void;
  late(): void;
  expired(): boolean;
}) {
  let final: R | "timed-out" | null = null;
  return {
    settle(result: R, error?: unknown): R | "timed-out" {
      if (final !== null) {
        ports.late();
        return final;
      }
      final = ports.expired() ? "timed-out" : result;
      ports.end(final, error);
      if (final === "timed-out") ports.late();
      return final;
    },
    timeout(): void {
      if (final !== null) return;
      final = "timed-out";
      ports.end(final);
    },
  };
}

/**
 * Closes every owned child at quit and waits for each to confirm, up to one
 * shared deadline. Sending a signal is not a drain; only a confirmed close
 * is. What did not confirm is named, never reported as drained.
 */
export async function drainOwnedChildren(
  closers: readonly OwnedCloser[],
  deadlineMs: number,
  // Preparation may have spent part of Quit's original absolute budget.
  // Omitted by existing callers, whose relative-drain semantics are retained.
  deadlineAt?: number,
  observer?: QuitStageObserver,
): Promise<QuitDrainReceipt> {
  // Each closer is its own obligation: two closers sharing a name are
  // confirmed separately, never by the first one to finish. Every closer gets
  // exactly one terminal closer-end; a finish after that is closer-late.
  let expired = false;
  const confirmed = new Set<number>();
  const terminals = closers.map((closer, index) =>
    phaseTerminal<"confirmed" | "failed">({
      end: (result, error) =>
        emit(observer, {
          stage: "closer-end",
          closer: index,
          name: closer.name,
          result,
          ...(result === "failed" && {
            code: closerCode(error) ?? "unclassified",
          }),
        }),
      late: () =>
        emit(observer, {
          stage: "closer-late",
          closer: index,
          name: closer.name,
        }),
      expired: () =>
        expired || (deadlineAt !== undefined && Date.now() >= deadlineAt),
    }),
  );
  const closing = Promise.allSettled(
    closers.map(async (closer, index) => {
      emit(observer, {
        stage: "closer-begin",
        closer: index,
        name: closer.name,
      });
      try {
        await closer.close();
      } catch (error) {
        terminals[index]!.settle("failed", error);
        throw error;
      }
      if (terminals[index]!.settle("confirmed") === "confirmed")
        confirmed.add(index);
    }),
  );
  let cancel: (() => void) | undefined;
  const expire = () => {
    // Latched in the timer itself, before any settlement in the same turn.
    expired = true;
    terminals.forEach((terminal) => terminal.timeout());
  };
  await Promise.race([
    closing,
    new Promise<void>((resolve) => {
      const end = () => {
        expire();
        resolve();
      };
      // The closers were handed the same deadline.
      cancel =
        deadlineAt === undefined
          ? wallClock.after(end, deadlineMs)
          : atDeadline(deadlineAt, wallClock, end);
    }),
  ]);
  cancel?.();
  expire();
  const unconfirmed = closers
    .filter((_, index) => !confirmed.has(index))
    .map((closer) => closer.name);
  return { drained: unconfirmed.length === 0, unconfirmed };
}

export type QuitDrainPorts = Readonly<{
  // Wait for startup once, before collection changes closing flags.
  prepare(): Promise<void>;
  // Collect every owned child once, including attachment staging.
  collect(context: Readonly<{ deadlineAt: number }>): readonly OwnedCloser[];
  deadlineMs: number;
  // Optional phase limits within the original deadline, never fresh budgets.
  preparationMs?: number;
  recordReserveMs?: number;
  // The private diagnostic receipt. Its failure changes nothing about the
  // drain's outcome or the quit.
  record(receipt: QuitDrainReceipt): Promise<void>;
  // Synchronous steps that must hold before preparation or collection can
  // run (admission latch, start cancellation). Called once, right after the
  // attempt is claimed. Each step is isolated: a throwing step is recorded
  // as an unconfirmed obligation and never skips the drain.
  onClaim?: readonly Readonly<{ name: string; run(): void }>[];
  // Optional diagnostic sink; never awaited, never authority.
  observe?: QuitStageObserver;
  // Quits for real, once, after the drain settled or its deadline passed.
  quit(): void;
}>;

type QuitDrainState = "idle" | "draining" | "done";

export type QuitDrain = Readonly<{
  // The host intercepts further events once the drain hands over to exit.
  onBeforeQuit(event: Readonly<{ preventDefault(): void }>): void;
  state(): QuitDrainState;
}>;

/**
 * Quit as the product composes it: the first quit is held while every owned
 * child is closed and confirmed up to one deadline, the receipt is recorded,
 * and only then does the real quit run. A second quit while draining neither
 * restarts the drain nor skips it. The host owns the final exit.
 */
export function createQuitDrain(ports: QuitDrainPorts): QuitDrain {
  const reserve = ports.recordReserveMs ?? 0;
  const preparationMs = ports.preparationMs ?? ports.deadlineMs;
  if (
    !Number.isFinite(ports.deadlineMs) ||
    ports.deadlineMs < 0 ||
    !Number.isFinite(reserve) ||
    reserve < 0 ||
    reserve > ports.deadlineMs ||
    !Number.isFinite(preparationMs) ||
    preparationMs < 0
  )
    throw new Error("QUIT_BUDGET_INVALID");
  let state: QuitDrainState = "idle";
  const observe = ports.observe;
  return {
    state: () => state,
    onBeforeQuit: (event) => {
      event.preventDefault();
      if (state !== "idle") {
        emit(observe, { stage: "second-quit" });
        return;
      }
      state = "draining";
      emit(observe, { stage: "drain-entered" });
      // Latch admission before the first synchronous preparation step.
      const claimFailures: string[] = [];
      for (const step of ports.onClaim ?? []) {
        try {
          step.run();
        } catch {
          claimFailures.push(step.name);
          emit(observe, { stage: "claim-step-failed", step: step.name });
        }
      }
      const startedAt = Date.now();
      const deadlineAt = startedAt + ports.deadlineMs;
      const remaining = () => Math.max(0, deadlineAt - Date.now());
      const drainDeadlineAt = deadlineAt - reserve;
      const drainRemaining = () => Math.max(0, drainDeadlineAt - Date.now());
      const preparationDeadlineAt = Math.min(
        drainDeadlineAt,
        startedAt + preparationMs,
      );
      const preparationRemaining = () =>
        Math.max(0, preparationDeadlineAt - Date.now());
      const collectAndDrain = (): Promise<QuitDrainReceipt> => {
        try {
          const closers = [
            ...ports.collect(Object.freeze({ deadlineAt: drainDeadlineAt })),
          ];
          emit(observe, {
            stage: "collect-end",
            closers: closers.length,
          });
          const budget = drainRemaining();
          if (budget === 0) {
            // Still ask every actual closer to stop, but an exit after the
            // deadline is not confirmed within this Quit's budget. The same
            // terminal rule reports each as timed out, then late if it ends.
            const terminals = closers.map((closer, index) =>
              phaseTerminal<"confirmed" | "failed">({
                end: (result) =>
                  emit(observe, {
                    stage: "closer-end",
                    closer: index,
                    name: closer.name,
                    result,
                  }),
                late: () =>
                  emit(observe, {
                    stage: "closer-late",
                    closer: index,
                    name: closer.name,
                  }),
                expired: () => true,
              }),
            );
            void Promise.allSettled(
              closers.map(async (closer, index) => {
                // Start, then its timeout, then dispatch, per closer.
                emit(observe, {
                  stage: "closer-begin",
                  closer: index,
                  name: closer.name,
                });
                terminals[index]!.timeout();
                try {
                  await closer.close();
                  terminals[index]!.settle("confirmed");
                } catch {
                  terminals[index]!.settle("failed");
                }
              }),
            );
            return Promise.resolve({
              drained: false,
              unconfirmed: closers.map((closer) => closer.name),
            });
          }
          return drainOwnedChildren(closers, budget, drainDeadlineAt, observe);
        } catch {
          // Collection may already have disposed some handles before throwing.
          // Their exit is unproved, so keep the run marker and still quit.
          return Promise.resolve({
            drained: false,
            unconfirmed: ["collection"],
          });
        }
      };
      const prepareAndDrain = async (): Promise<QuitDrainReceipt> => {
        let unconfirmed = false;
        if (preparationRemaining() > 0) {
          emit(observe, { stage: "preparation-begin" });
          let decided = false;
          let settled = false;
          const reportLate = () => emit(observe, { stage: "preparation-late" });
          const decide = (result: "accepted" | "failed" | "timed-out") => {
            if (decided) return;
            decided = true;
            unconfirmed = result !== "accepted";
            emit(observe, { stage: "preparation-end", result });
            if (result === "timed-out" && settled) reportLate();
          };
          let cancelWait!: () => void;
          const expired = new Promise<void>((resolve) => {
            cancelWait = atDeadline(preparationDeadlineAt, wallClock, () => {
              decide("timed-out");
              resolve();
            });
          });
          const attempt = ports.prepare();
          // Settlement can precede a delayed race continuation, or follow
          // the timer's decision. Exactly one side reports a late attempt.
          const observeSettlement = () => {
            settled = true;
            if (decided) reportLate();
          };
          void attempt.then(observeSettlement, observeSettlement);
          if (preparationRemaining() === 0) {
            decide("timed-out");
          } else {
            try {
              await Promise.race([attempt, expired]);
              decide(preparationRemaining() === 0 ? "timed-out" : "accepted");
            } catch {
              decide(preparationRemaining() === 0 ? "timed-out" : "failed");
            }
          }
          cancelWait();
        }
        const receipt = await collectAndDrain();
        return unconfirmed
          ? {
              drained: false,
              unconfirmed: ["preparation", ...receipt.unconfirmed],
            }
          : receipt;
      };
      let recordTimer: NodeJS.Timeout | undefined;
      void prepareAndDrain()
        .then((drainedReceipt) => {
          // In the same continuation that starts recording, as before: a
          // claim step that could not be established is an unconfirmed stop.
          const receipt: QuitDrainReceipt =
            claimFailures.length === 0
              ? drainedReceipt
              : {
                  drained: false,
                  unconfirmed: [
                    ...claimFailures.map((name) => `claim:${name}`),
                    ...drainedReceipt.unconfirmed,
                  ],
                };
          emit(observe, {
            stage: "drain-end",
            drained: receipt.drained,
            unconfirmed: receipt.unconfirmed.length,
          });
          // Recording is bounded by the same absolute deadline that bounds
          // the drain (the elapsed drain time counts against it): a
          // `record` that never settles must not delay quit past it.
          emit(observe, { stage: "record-begin" });
          // Exactly one terminal record-end; a recorder that settles after
          // it reports record-late instead of a second result.
          const recording = phaseTerminal<"recorded" | "failed">({
            end: (result) => emit(observe, { stage: "record-end", result }),
            late: () => emit(observe, { stage: "record-late" }),
            expired: () => remaining() === 0,
          });
          const recorded = ports.record(receipt).then(
            () => void recording.settle("recorded"),
            () => void recording.settle("failed"),
          );
          const budget = remaining();
          // An exhausted preparation/drain has no fresh receipt budget. The
          // diagnostic still starts, but cannot postpone the real Quit.
          if (budget === 0) {
            recording.timeout();
            return undefined;
          }
          return Promise.race([
            recorded,
            new Promise<void>((resolve) => {
              recordTimer = setTimeout(() => {
                recording.timeout();
                resolve();
              }, budget);
              // The diagnostic write must not be able to strand the real
              // quit. Keep its absolute-deadline timer referenced for the
              // same reason as the child-drain deadline above.
            }),
          ]);
        })
        .catch(() => undefined)
        .finally(() => {
          clearTimeout(recordTimer);
          state = "done";
          // Never awaited: the real Quit cannot wait for any diagnostic.
          emit(observe, { stage: "exit-requested" });
          ports.quit();
        });
    },
  };
}
