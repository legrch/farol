type QuitSignal = "SIGINT" | "SIGTERM";

type SignalSource = Readonly<{
  on(signal: QuitSignal, listener: () => void): unknown;
  removeListener(signal: QuitSignal, listener: () => void): unknown;
}>;

export type GracefulQuitSignals = Readonly<{
  // From here a signal is remembered. Install no earlier than the run marker,
  // which invites the signal: before it native termination is preserved.
  hold(): void;
  // Before-quit is listening, or startup has failed: a remembered signal and
  // every later one ask to quit.
  ready(): void;
  dispose(): void;
}>;

export function createGracefulQuitSignals(
  ports: Readonly<{
    signals: SignalSource;
    requestQuit(): void;
    isQuitting(): boolean;
    // Diagnostic only; never throws into the signal path.
    observe?(signal: QuitSignal, ignored: boolean): void;
  }>,
): GracefulQuitSignals {
  let listening = false;
  let ready = false;
  let requested = false;
  let disposed = false;
  const handle = (signal: QuitSignal) => {
    const ignored = disposed || requested || ports.isQuitting();
    try {
      ports.observe?.(signal, ignored);
    } catch {
      // Observation can never change the signal outcome.
    }
    if (ignored) return;
    requested = true;
    if (ready) ports.requestQuit();
  };
  const onSigint = () => handle("SIGINT");
  const onSigterm = () => handle("SIGTERM");
  const hold = () => {
    if (disposed || listening) return;
    listening = true;
    ports.signals.on("SIGINT", onSigint);
    ports.signals.on("SIGTERM", onSigterm);
  };
  return {
    hold,
    ready: () => {
      if (disposed || ready) return;
      hold();
      ready = true;
      if (requested && !ports.isQuitting()) ports.requestQuit();
    },
    dispose: () => {
      if (disposed) return;
      disposed = true;
      ports.signals.removeListener("SIGINT", onSigint);
      ports.signals.removeListener("SIGTERM", onSigterm);
    },
  };
}
