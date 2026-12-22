// One admission owner per host thread: an ordinary turn and a context summary
// of the same thread never overlap. A summary is refused while a turn of its
// thread is running (so the running turn keeps its tools and its result is
// delivered), and a new turn is refused while its thread is being summarized,
// so no relay turn is ever open during a summary: the summary reaches no host
// tool whatever its history asks for. Other threads are not affected.
export class RouteBAdmission {
  private readonly running = new Set<string>();
  private readonly summarizing = new Set<string>();
  // Initial requests held from their preparation (which may confirm a
  // context handoff) through durable admission until their turn runs. They
  // do not exclude each other or a turn; they only mark the thread as in
  // use, so it is continuously owned and cannot be closed in between.
  private readonly held = new Map<string, number>();

  owns(threadId: string): boolean {
    return (
      this.running.has(threadId) ||
      this.summarizing.has(threadId) ||
      (this.held.get(threadId) ?? 0) > 0
    );
  }

  hold(threadId: string): () => void {
    this.held.set(threadId, (this.held.get(threadId) ?? 0) + 1);
    let holding = true;
    return () => {
      if (!holding) return;
      holding = false;
      const remaining = (this.held.get(threadId) ?? 1) - 1;
      if (remaining > 0) this.held.set(threadId, remaining);
      else this.held.delete(threadId);
    };
  }

  // Scoped preparation exclusion only. Go keeps lifecycle/queue ownership;
  // an already running original summary cannot admit a new preparation.
  tryHold(threadId: string): (() => void) | null {
    if (this.summarizing.has(threadId)) return null;
    return this.hold(threadId);
  }

  beginTurn(threadId: string): boolean {
    if (this.summarizing.has(threadId) || this.running.has(threadId)) {
      return false;
    }
    this.running.add(threadId);
    return true;
  }

  endTurn(threadId: string): void {
    this.running.delete(threadId);
  }

  // A summary also waits for held initial requests: a held preparation may
  // still be confirming a context handoff after its turn ended, and a summary
  // must not read or advance that thread's context in the meantime.
  beginSummary(threadId: string): boolean {
    if (
      this.running.has(threadId) ||
      this.summarizing.has(threadId) ||
      (this.held.get(threadId) ?? 0) > 0
    ) {
      return false;
    }
    this.summarizing.add(threadId);
    return true;
  }

  endSummary(threadId: string): void {
    this.summarizing.delete(threadId);
  }
}
