// The pipe between the desktop's own client and its engine, with a place to kill
// the engine at. Nothing of either side is replaced: the frames that the client
// writes and the engine answers pass here, and one of them can be the last.
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { performance } from "node:perf_hooks";

import { Decoder } from "../../apps/desktop/engine/bridge/channel/frame";
import type { Request, Response } from "../../apps/desktop/engine/bridge/wire";

/** One request the client wrote, and how long its answer took. */
export type Sent = {
  readonly engine: number;
  readonly method: string;
  readonly operationId: string | undefined;
  readonly body: string;
  readonly at: number;
  took?: number;
};

/**
 * Where the engine is killed. By the frames of the nth request of a method:
 * written and never read, answered with the answer lost, answered and told, or
 * so many milliseconds after it was written.
 */
export type Point = Readonly<{ method: string; nth: number }> &
  Readonly<
    { how: "unread" | "unanswered" | "answered" } | { how: "at"; ms: number }
  >;

export function createEngineLink() {
  const sent: Sent[] = [];
  let engines = 0;
  let current: ChildProcessWithoutNullStreams | undefined;
  let point: Point | null = null;
  let from = 0;
  let killed = false;

  function kill(child = current!): void {
    killed = true;
    point = null;
    child.kill("SIGKILL");
  }

  /** Whether this request is the one the engine is to be killed at. */
  function due(one: Sent): boolean {
    if (point?.method !== one.method) return false;
    const same = sent.slice(from).filter(({ method }) => method === one.method);
    return same.indexOf(one) + 1 === point.nth;
  }

  function attach(child: ChildProcessWithoutNullStreams): void {
    const engine = (engines += 1);
    current = child;
    const waiting = new Map<unknown, Sent>();
    const asked = new Decoder();
    const answers = new Decoder();
    const write = child.stdin.write.bind(child.stdin) as (
      ...args: unknown[]
    ) => boolean;
    child.stdin.write = ((bytes: Buffer, ...rest: unknown[]) => {
      let last = false;
      asked.push(bytes, (value) => {
        const { id, method, params } = value as Request;
        const one: Sent = {
          engine,
          method,
          operationId: params.operationId,
          body: JSON.stringify(params.body),
          at: performance.now(),
        };
        sent.push(one);
        waiting.set(id, one);
        if (!due(one)) return;
        if (point!.how === "unread") last = true;
        else if (point!.how === "at")
          setTimeout(() => !killed && kill(child), point!.ms);
      });
      // The client takes it for written, as it is where the pipe holds it.
      if (last) kill(child);
      return last || write(bytes, ...rest);
    }) as typeof child.stdin.write;
    let mute = false;
    const emit = child.stdout.emit.bind(child.stdout);
    child.stdout.emit = ((event: string, ...args: unknown[]) => {
      if (event !== "data") return emit(event, ...args);
      if (mute) return true;
      let told = false;
      answers.push(args[0] as Buffer, (value) => {
        const one = waiting.get((value as Response).id);
        if (!one) return;
        one.took = performance.now() - one.at;
        if (!due(one)) return;
        if (point!.how === "unanswered") mute = true;
        else if (point!.how !== "unread") told = true;
      });
      if (mute || told) kill(child);
      return mute || emit(event, ...args);
    }) as typeof child.stdout.emit;
  }

  return {
    attach,
    sent,
    /** The effects that the engine of now has not answered. */
    open: () =>
      sent.filter(
        (one) => one.engine === engines && one.operationId && !("took" in one),
      ),
    /** Sets the place; the requests are counted from here. */
    arm: (at: Point | null): void => {
      point = at;
      from = sent.length;
      killed = false;
    },
    kill,
    /** The engine was killed by somebody else at its place. */
    died: (): void => void (killed = true),
    killed: () => killed,
    pid: () => current!.pid!,
    engines: () => engines,
  };
}

export type EngineLink = ReturnType<typeof createEngineLink>;
