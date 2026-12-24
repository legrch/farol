import type { ClientEnd } from "../bridge/client";
import type { Cell } from "../host/cell";
import type { Sequence } from "../host/sequence";
import type { EngineState } from "../../../src/pkg/ipc/runtime";
import {
  createRestartPolicy,
  type RestartConditions,
  type RestartDecision,
} from "./restart";

// One restart of a lost engine, from the loss to the opened admission: `replace`
// below is the only list of its steps. The policy says whether and when; the
// steps are main's. Two rules hold throughout:
//
// - Nothing starts before the end of the exact old process was seen.
//   `config.json` and the operations log have no lock between processes, so
//   beside the profile's own lock only this keeps two engines apart there.
// - Nothing that was written to an engine that is gone is written to the next
//   one: what was under way stays unknown.
//
// Quit and an update end it between two steps, and never leave two engines: a
// step in flight settles first, which Quit waits for, and the engine it may have
// started is in main's cell, where Quit collects it. A start under way is given
// up at once, as at a launch; see bridge/abandon.ts.

/** What this needs of a core; see DesktopGoCore. */
export type Engine = Readonly<{
  onLost(listener: () => void): unknown;
  onEnded(listener: (end: Pick<ClientEnd, "terminal">) => void): unknown;
  /** Ends what is left of it. An engine that still runs is closed. */
  discard(): Promise<void>;
}>;

export type ReplaceSteps<Core> = Readonly<{
  /** At once: no request of the old engine acts on a page any more. */
  withdraw(old: Core): void;
  /** Whether work the window admitted before the loss is still open. */
  pending(): boolean;
  /** The process is gone: drops what this run holds only for that engine. */
  forget(old: Core): void;
  /**
   * Starts the next one as the first was. `spawning` is called in the tick of
   * the spawn, which its throw prevents; `exited` where the child is seen to
   * end, also after a start that failed. Null where Quit gave the start up and
   * nothing is left of it.
   */
  start(spawning: () => void, exited: () => void): Promise<Core | null>;
  /** The cell every late reader asks; and what startup asks of a new engine. */
  put(next: Core): Promise<void>;
  /** The settings link; the records below are written through it. */
  settings(): Promise<void>;
  /** What only the desktop knows. Go admits nothing before it holds that. */
  facts(): Promise<boolean>;
  /** The ledger, the prepared task and the saved conversation. */
  records(): Promise<unknown>;
  /** The live tasks are taken over. */
  tasks(): Promise<void>;
  /** The context, and the Route B turns behind it. As `facts`, told again. */
  context(): Promise<boolean>;
  /** Whether the approved folders are settled, so that a resume may start. */
  folders(): Promise<boolean>;
  /** Admission is open again: the connection is followed and resumed. */
  resume(settled: boolean): void;
}>;

export type ReplacePorts<Core> = Readonly<{
  conditions: RestartConditions;
  /** The steps Quit waits for. */
  sequence: Pick<Sequence, "run" | "proceed">;
  state: Cell<EngineState>;
  /** The restarts that have finished. */
  restarts: Cell<number>;
  /** The state changed: the window reads the bootstrap again. */
  changed: () => void;
  after: (ms: number, run: () => void) => void;
  steps: ReplaceSteps<Core>;
}>;

export type Replacement<Core> = Readonly<{
  /** The core startup put in the cell; none where Quit gave its start up. */
  follow(core: Core | null): void;
  /** Until then a loss is only noted, and nothing is started. */
  startupFinished(): void;
  /** The owner's one more start, of an engine that was given up on. */
  retry(): void;
}>;

// How long work of the window may keep a restart waiting. Its calls ended with
// the engine, so what is still open then is a page that runs.
const PENDING_MS = 30_000;
const LOOK_MS = 100;
// How long the window is told that the engine is back.
const RESTARTED_MS = 10_000;

type Held<Core> = {
  readonly core: Core;
  /** Of the engine in use the end is news; of another one a step waits for it. */
  used: boolean;
  lost: boolean;
  /** Whether its exit was seen by now. */
  observed: boolean;
  /** Its end was told, as one that was seen or not. */
  readonly end: Promise<void>;
};

export function createReplacement<Core extends Engine>(
  ports: ReplacePorts<Core>,
): Replacement<Core> {
  const { conditions, sequence, state, restarts, after, steps } = ports;
  const policy = createRestartPolicy(conditions);
  let current: Held<Core> | null = null;
  // The last process may still run: no press of a button starts another one.
  let unseen = false;
  // Each decision takes the place of the wait before it.
  let decisions = 0;

  function show(next: EngineState): void {
    if (state.get() === next) return;
    state.set(next);
    try {
      ports.changed();
    } catch {
      // A window that cannot be told changes nothing here.
    }
  }

  function act(decision: RestartDecision): void {
    const own = (decisions += 1);
    if (decision.kind === "start") void run();
    else if (decision.kind === "stop") show("stopped");
    else if (decision.kind === "after")
      after(decision.ms, () => {
        if (own === decisions) act(policy.look());
      });
  }

  /** An engine ended; `observed` says whether its exit was seen. */
  function ended(observed: boolean, decision: RestartDecision): void {
    unseen = !observed;
    show(unseen || decision.kind === "stop" ? "stopped" : "restarting");
    act(decision);
  }

  function follow(core: Core, used: boolean): Held<Core> {
    let tell!: () => void;
    let told = false;
    const held: Held<Core> = {
      core,
      used,
      lost: false,
      observed: false,
      end: new Promise((resolve) => (tell = resolve)),
    };
    // In this order: both tell at once what came before.
    core.onLost(() => {
      held.lost = true;
      // Admission is closed by this, before anything else.
      if (conditions.quitting()) return;
      show("restarting");
      steps.withdraw(core);
    });
    core.onEnded(({ terminal }) => {
      const observed = terminal !== "unobserved";
      held.observed = observed;
      // Told twice only where the exit came after it had been given up on.
      const news = told ? unseen && observed : held.used && held.lost;
      told = true;
      tell();
      // Under a Quit the engine is Quit's to end.
      if (news && !conditions.quitting())
        ended(observed, policy.lost(observed));
    });
    return held;
  }

  const pause = () =>
    new Promise<void>((resolve) => after(LOOK_MS, () => resolve()));

  async function idle(): Promise<void> {
    const until = conditions.now() + PENDING_MS;
    while (steps.pending()) {
      sequence.proceed();
      // No death of an engine: only the owner starts it after this.
      if (conditions.now() >= until) throw new Error("restart_work_pending");
      await pause();
    }
  }

  /** The steps of one restart, and what is to be done after them. */
  async function replace(
    old: Core,
    then: (next: () => void) => void,
  ): Promise<void> {
    let fresh: Held<Core> | null = null;
    const withheld: { by: RestartDecision | null } = { by: null };
    try {
      await idle();
      sequence.proceed();
      steps.forget(old);
      // A release that failed is no death: it stops here, for the owner to see.
      await old.discard();
      sequence.proceed();
      const started = await steps.start(
        () => {
          sequence.proceed();
          const decision = policy.spawning();
          if (decision.kind === "start") return;
          withheld.by = decision;
          throw new Error("restart_withheld");
        },
        () => {
          // A started engine's own client tells its end.
          if (fresh) return;
          const decision = policy.observed();
          if (unseen) ended(true, decision);
        },
      );
      if (!started) {
        sequence.proceed();
        throw new Error("restart_abandoned");
      }
      const next = (fresh = follow(started, false));
      current = next;
      // Also where Quit has begun: it collects what is in the cell.
      await steps.put(started);
      const whole = () => {
        sequence.proceed();
        if (next.lost) throw new Error("restart_engine_lost");
      };
      whole();
      // An engine that does not hold the desktop's facts admits nothing.
      const told = (held: boolean) => {
        whole();
        if (!held) throw new Error("restart_facts_unconfirmed");
      };
      await steps.settings();
      whole();
      told(await steps.facts());
      whole();
      await steps.records();
      whole();
      await steps.tasks();
      whole();
      told(await steps.context());
      whole();
      const settled = await steps.folders();
      whole();
      next.used = true;
      policy.started();
      restarts.set(restarts.get() + 1);
      show("restarted");
      const finished = restarts.get();
      after(RESTARTED_MS, () => {
        if (state.get() === "restarted" && restarts.get() === finished)
          show("running");
      });
      then(() => steps.resume(settled));
    } catch (error) {
      const { by } = withheld;
      if (by) {
        then(() => act(by));
        return;
      }
      if (!fresh) {
        const decision = policy.startFailed(error);
        // Without a Quit it waits only for an exit that was not seen.
        const observed = decision.kind !== "wait";
        then(() => ended(observed, decision));
        if (!observed) throw error;
        return;
      }
      // Quit closes the engine in the cell with everything it holds.
      if (conditions.quitting()) throw error;
      // One that fails to be released stops the next run at its first steps.
      await fresh.core.discard().catch(() => undefined);
      await fresh.end;
      const { observed } = fresh;
      then(() => ended(observed, policy.stepFailed(observed)));
      if (!observed) throw error;
    }
  }

  async function run(): Promise<void> {
    const old = current!.core;
    let next: () => void = () => undefined;
    try {
      await sequence.run(() => replace(old, (then) => (next = then)));
    } catch {
      // The sequence keeps for Quit that something may be left.
    }
    // Only now, since it may begin the next run.
    if (!conditions.quitting()) next();
  }

  return {
    follow: (core) => {
      if (core) current = follow(core, true);
    },
    startupFinished: () => {
      policy.startupFinished();
      act(policy.look());
    },
    retry: () => {
      if (state.get() !== "stopped" || unseen) return;
      show("restarting");
      act(policy.again());
    },
  };
}
