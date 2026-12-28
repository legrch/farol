// The effects this connection has sent: the operation IDs under which it may
// have had one, by the family of the effect, with the calls that are under way
// or ended without a refusal.
type Mark = { calls: number };

export function sentEffects() {
  const sent = new Map<string, Mark>();
  return {
    has: (effectID: string): boolean => sent.has(effectID),
    /** Counts one more call that goes to the engine under this ID. */
    mark(effectID: string): Readonly<{ mark: Mark; resent: boolean }> {
      let mark = sent.get(effectID);
      const resent = mark !== undefined;
      if (!mark) {
        // Bounded: an evicted ID is taken for new, as after a reconnect.
        if (sent.size >= 1024) sent.delete(sent.keys().next().value!);
        mark = { calls: 0 };
        sent.set(effectID, mark);
      }
      mark.calls++;
      return { mark, resent };
    },
    // A refused call had no effect for a later one to point at. It takes back
    // its own mark only: another call with this ID may have had one.
    settle(effectID: string, mark: Mark, status: unknown): void {
      if (
        /^(?:refused|unavailable|unsupported)$/u.test(String(status)) &&
        --mark.calls === 0 &&
        sent.get(effectID) === mark
      )
        sent.delete(effectID);
    },
  };
}
