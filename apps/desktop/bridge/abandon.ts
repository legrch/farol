// A start of the engine that is no longer wanted: Quit came while it was under
// way. Nothing here retries or cancels work that was already asked of a started
// engine; only the start itself is given up.

/** The rejection of a start that Quit gave up. */
export class StartAbandoned extends Error {
  constructor(
    /** True when the engine left nothing behind that a later run must settle. */
    readonly clean: boolean,
  ) {
    super("backend_start_abandoned");
    this.name = "StartAbandoned";
  }
}

/**
 * The work, or a rejection as soon as the start is given up. Only for work that
 * writes nothing: it is left to end on its own.
 */
export function unlessAbandoned<T>(
  work: Promise<T>,
  abandon: AbortSignal | undefined,
): Promise<T> {
  if (!abandon) return work;
  return new Promise<T>((resolve, reject) => {
    const give = () => reject(new StartAbandoned(true));
    if (abandon.aborted) give();
    else abandon.addEventListener("abort", give, { once: true });
    void work
      .then(resolve, reject)
      .finally(() => abandon.removeEventListener("abort", give));
  });
}
