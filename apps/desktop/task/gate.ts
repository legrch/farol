// One task mutation at a time, for the whole process.
//
// Admitting a Codex host thread as a task, starting or cancelling a native
// Agent, activating or closing a task, and a Product Agent reservation
// expiring all change the same live task registry and the same private stores
// behind it. They run on one event loop but each of them awaits — a durable
// save, a promotion lease, a surface opening — so two of them interleave
// freely unless something holds them apart. This is that something: the flag
// `main.ts` used to keep as a bare `let taskMutationInFlight`, moved here so
// the rule it encodes is a decision a test can drive rather than a module
// variable nothing can reach.
//
// The task commands and both Product Agent expiry verdicts read it, and the
// Route B lifecycle claims it for a thread's first turn.
//
// A bare boolean is not enough for either. Reading it free and claiming it are
// not one step for a caller that awaits between the two: a thread's first turn
// removes any Agent-input residue and deletes any retained context, two
// filesystem round trips, before its claim admits the task, so it holds the
// gate from its first check until its page opened. A claimant that cleared a
// flag another still held would let the next command in while a mutation is
// still in flight, and the expiry verdicts would read it free and cancel a
// live Agent session mid-mutation, the race
// `productAgentSessionExpiryVerdict` documents as must-reschedule.
//
// So a claim is a handle, as in `AuthorityTransitionReservation`: `tryEnter`
// refuses rather than overwriting a live claim, and a handle frees only the
// claim it is still holding.

/** A claim on the gate. Freeing it twice, or after it was lost, does nothing. */
export type TaskMutationHandle = Readonly<{ release: () => void }>;

export class TaskMutationGate {
  private holder: symbol | null = null;

  /** True while a task mutation holds the gate. */
  inFlight(): boolean {
    return this.holder !== null;
  }

  /**
   * Claim the gate, or return null when another mutation holds it. Never
   * waits: the caller refuses with its own reason.
   */
  tryEnter(): TaskMutationHandle | null {
    if (this.holder !== null) return null;
    const token = Symbol("task-mutation");
    this.holder = token;
    return {
      release: () => {
        if (this.holder === token) this.holder = null;
      },
    };
  }
}
