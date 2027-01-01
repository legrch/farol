// The streams of the child: what is heard on them, and the one writer to its
// input. A pipe that took a frame but is full takes no other until it drains.
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import type { EventEmitter } from "node:events";

export type PipeListeners = Readonly<{
  data(data: Buffer): void;
  end(): void;
  streamError(): void;
  diagnostic(data: Buffer): void;
  childError(): void;
  childClose(exitCode: number | null, signal: NodeJS.Signals | null): void;
}>;

export class Pipe {
  private writerBusy = false;
  private detachStreams: (() => void)[] = [];
  private readonly onDrain = (): void => {
    this.writerBusy = false;
  };

  constructor(private readonly child: ChildProcessWithoutNullStreams) {}

  attach(listeners: PipeListeners): void {
    const { child } = this;
    const { data, end, streamError, diagnostic } = listeners;
    const { childError, childClose } = listeners;
    child.once("error", childError);
    child.once("close", childClose);
    this.detachStreams = [
      hear(child.stdout, "data", data),
      hear(child.stdout, "end", end),
      hear(child.stdout, "error", streamError),
      hear(child.stdin, "error", streamError),
      hear(child.stderr, "data", diagnostic),
      hear(child.stderr, "error", streamError),
      () => child.stdin.off("drain", this.onDrain),
      () => child.off("error", childError),
      () => child.off("close", childClose),
    ];
  }

  /** Lets go of a child that somebody else owns. */
  detach(): void {
    for (const detach of this.detachStreams) detach();
    this.detachStreams = [];
  }

  get full(): boolean {
    return this.writerBusy;
  }

  write(bytes: Buffer): void {
    // The question goes out over a full pipe too, which waits for one drain.
    if (!this.child.stdin.write(bytes) && !this.writerBusy) {
      this.writerBusy = true;
      this.child.stdin.once("drain", this.onDrain);
    }
  }
}

function hear(
  source: EventEmitter,
  event: string,
  listener: Parameters<EventEmitter["on"]>[1],
): () => void {
  source.on(event, listener);
  return () => {
    source.off(event, listener);
  };
}
