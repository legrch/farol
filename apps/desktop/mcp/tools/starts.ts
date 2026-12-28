// What this connection remembers of the commands it started, to name them in the
// log and to hand a command's handle back to the request that started it.
// Server-local observation metadata only; never retains command arguments or I/O.
import { createHash } from "node:crypto";
import type { OperationMetadata } from "../../operations/recorder";
import { operationTarget } from "../answer/target.ts";

type Start = {
  target: OperationMetadata["target"];
  asked: string;
  handle?: string;
};

export function commandStarts() {
  const starts = new Map<string, Start>();
  return {
    /** The command a read or a cancel is about, as the log names it. */
    target(input: {
      operationId: string;
      handle: string;
    }): OperationMetadata["target"] {
      const start = starts.get(input.operationId);
      return start &&
        (start.handle === undefined || start.handle === input.handle)
        ? { ...start.target }
        : { handle: input.handle, start: "unknown" };
    },
    began(
      operationId: string,
      input: Parameters<typeof operationTarget>[0],
      stdin: string | undefined,
    ) {
      // Which request this is, without keeping the command or its input.
      const asked = createHash("sha256")
        .update(JSON.stringify([input, stdin ?? null]))
        .digest("hex");
      let start = starts.get(operationId);
      const first = start === undefined;
      if (!start) {
        // Bound retention; evicted or previous-connection starts stay explicitly unknown.
        if (starts.size >= 1024) starts.delete(starts.keys().next().value!);
        start = { target: operationTarget(input), asked };
        starts.set(operationId, start);
      }
      const forgetRefused = () => {
        if (first && starts.get(operationId) === start)
          starts.delete(operationId);
      };
      return { start, first, asked, forgetRefused };
    },
  };
}
