// What the process's lifecycle means for a call: whether a new one may begin,
// and how long a closing process waits for one under way.

export type GoComputerMcpLifecycle = Readonly<{
  isStopping(): Promise<boolean>;
  enterHandler(): (() => void) | null;
  /** Set once the process closes. */
  closing?: boolean;
  /** Calls `late` when it waits no longer for the calls under way; the answer
   * takes the listener back. */
  onOverdue?(late: () => void): () => void;
}>;

// The call's own answer, or undefined once the process waits no longer. A
// listener per call: racing one promise for the process's life would keep every
// answer.
export function unlessOverdue<Answer>(
  working: Promise<Answer>,
  lifecycle: GoComputerMcpLifecycle | undefined,
): Promise<Answer | undefined> {
  if (!lifecycle?.onOverdue) return working;
  return new Promise((resolve, reject) => {
    const forget = lifecycle.onOverdue!(() => resolve(undefined));
    void working.then(resolve, reject).finally(forget);
  });
}

/** Whether a Stop is on. An answer that cannot be got counts as one. */
export function stoppingOf(
  lifecycle: GoComputerMcpLifecycle | undefined,
): () => Promise<boolean> {
  return async () => {
    try {
      return lifecycle ? (await lifecycle.isStopping()) !== false : false;
    } catch {
      return true;
    }
  };
}
