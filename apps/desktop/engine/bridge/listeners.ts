// Who is told what the connection notices: the events of the engine, its loss and
// the end of its child. What is told is held first, so that a listener that asks
// back, or comes later, finds the same.
import type {
  BackendLifecycleObservation,
  ChildTerminalObservation,
} from "./process/lifecycle.ts";
import type { EventData } from "./wire.ts";
import { BridgeError } from "./errors.ts";

/**
 * How a child of this client ended: in which phase the client was lost, and the
 * exit that was seen. `unobserved` says only that none was seen in time.
 */
export type ClientEnd = Readonly<{
  phase: BackendLifecycleObservation["phase"];
  terminal: ChildTerminalObservation | "unobserved";
}>;

export type EventListener = (event: EventData, stale: boolean) => void;

export class Listeners {
  private readonly events = new Set<EventListener>();
  private lost = false;
  private readonly loss = new Set<() => void>();
  private end: ClientEnd | undefined;
  private readonly ends = new Set<(end: ClientEnd) => void>();

  subscribe(listener: EventListener): () => void {
    if (this.events.size >= 32)
      throw new BridgeError("unavailable", "observer_budget");
    this.events.add(listener);
    return () => {
      this.events.delete(listener);
    };
  }

  tellEvent(event: EventData, stale: boolean): void {
    for (const listener of this.events) {
      try {
        listener(event, stale);
      } catch {
        // A local observer failure cannot invalidate wire data or pending work.
        this.events.delete(listener);
      }
    }
  }

  forgetEvents(): void {
    this.events.clear();
  }

  onLost(listener: () => void): () => void {
    const own = () => listener();
    this.loss.add(own);
    if (this.lost) hear(own);
    return () => {
      this.loss.delete(own);
    };
  }

  tellLost(): void {
    this.lost = true;
    for (const listener of present(this.loss)) hear(listener);
  }

  onEnded(listener: (end: ClientEnd) => void): () => void {
    const own = (end: ClientEnd) => listener(end);
    this.ends.add(own);
    const { end } = this;
    if (end) hear(() => own(end));
    return () => {
      this.ends.delete(own);
    };
  }

  tellEnded(told: ClientEnd): void {
    const end = Object.freeze({ ...told });
    this.end = end;
    for (const listener of present(this.ends)) hear(() => listener(end));
  }

  /** Whether an exit was told that was seen. */
  get ended(): boolean {
    return this.end !== undefined && this.end.terminal !== "unobserved";
  }
}

// The listeners of this moment. One that is added while they are told hears at
// once from its own call, and one that is taken off is told no more. Each
// registration is an entry of its own, also when the same function comes again.
function* present<T>(listeners: ReadonlySet<T>): Generator<T> {
  for (const listener of [...listeners])
    if (listeners.has(listener)) yield listener;
}

function hear(tell: () => void): void {
  try {
    tell();
  } catch {
    // A listener cannot change what ended.
  }
}
