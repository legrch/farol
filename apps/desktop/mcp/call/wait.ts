// The wait of one read of a running command.
import { randomUUID } from "node:crypto";
import type { ComputerCall } from "../engine/computer.ts";

// How long one read of a running command waits, how often it looks, how long
// output has to be quiet before it is worth answering, and the page Go gives.
const readWait = 8_000,
  readEvery = 250,
  readQuiet = 1_000,
  readPage = 65_536;

// A command that still runs is looked at again here, not by the caller: it asks
// once for what a command writes over several seconds. Every look is a read of
// its own, and reads change nothing.
export async function waited<
  T extends {
    readonly status: string;
    readonly data?: {
      readonly state: string;
      readonly stdoutOffset: string;
      readonly stderrOffset: string;
      readonly stdoutBytes: string;
      readonly stderrBytes: string;
    };
  },
>(
  read: (call: ComputerCall) => Promise<T>,
  first: ComputerCall,
  over: () => Promise<boolean>,
): Promise<T> {
  const began = performance.now();
  let answer = await read(first);
  let written = 0,
    since = began;
  for (;;) {
    const data = answer.data;
    if (answer.status !== "ok" || data?.state !== "running") return answer;
    const unread = [
      Number(data.stdoutBytes) - Number(data.stdoutOffset),
      Number(data.stderrBytes) - Number(data.stderrOffset),
    ];
    const now = performance.now();
    const total = Number(data.stdoutBytes) + Number(data.stderrBytes);
    if (total !== written) [written, since] = [total, now];
    if (
      now - began >= readWait ||
      unread.some((bytes) => bytes >= readPage) ||
      (unread.some((bytes) => bytes > 0) && now - since >= readQuiet)
    )
      return answer;
    await new Promise((resolve) => setTimeout(resolve, readEvery));
    if (await over()) return answer;
    const later = await read({ ...first, requestId: randomUUID() });
    // A look that was never served takes nothing from the one already held.
    if (later.status === "unavailable") return answer;
    answer = later;
  }
}
