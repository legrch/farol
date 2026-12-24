import type {
  FarolModelTurnHandler,
  FarolModelSseEvent,
  FarolModelCompactionHandler,
} from "../../../src/apps/desktop/farol-model-endpoint";
import type {
  OperationsRecorder,
  OperationStatement,
} from "../renderer/operations-contract";
import { closedAnswer } from "./answer";
import { answered, observeOperation } from "./observe";

/** Observe only closed terminal fields. Never retain request/response content.
 * What the frames prove is for the log owner to say. */
export function recordedModelTurn(
  recorder: OperationsRecorder,
  handler: FarolModelTurnHandler,
): FarolModelTurnHandler {
  return async (request) => {
    const started = performance.now();
    const metadata = {
      source: "Codex",
      kind: "model.responses.turn",
      target: {},
    } as const;
    const finish =
      recorder.begin?.(metadata) ??
      ((said: OperationStatement, code: string | null, durationMs: number) =>
        recorder.record(metadata, said, code, durationMs));
    let first: unknown;
    let terminals = 0;
    let broken = false;
    const observe = (frame: FarolModelSseEvent) => {
      if (
        ![
          "response.completed",
          "response.failed",
          "response.incomplete",
        ].includes(frame.event) ||
        terminals++
      )
        return;
      const record = (v: unknown): Record<string, unknown> =>
        v !== null && typeof v === "object" && !Array.isArray(v)
          ? (v as Record<string, unknown>)
          : {};
      const data = record(frame.data);
      const response = record(data.response);
      first = closedAnswer({
        outcome: frame.event,
        error: response.error ?? data.error,
        status: response.status,
      });
    };
    const record = () =>
      finish(
        {
          stream: {
            ...(first === undefined ? {} : { first }),
            repeated: terminals > 1,
            broken,
          },
        },
        null,
        performance.now() - started,
      );
    try {
      const result = await handler(request);
      if (!result.ok) {
        finish(answered(result), null, performance.now() - started);
        return result;
      }
      if ("stream" in result) {
        const original = result.stream;
        return {
          ok: true,
          stream: (async function* () {
            try {
              for await (const frame of original) {
                observe(frame);
                yield frame;
              }
            } catch (error) {
              broken = true;
              throw error;
            } finally {
              record();
            }
          })(),
        };
      }
      result.events.forEach(observe);
      record();
      return result;
    } catch (error) {
      record();
      throw error;
    }
  };
}
export function recordedCompaction(
  recorder: OperationsRecorder,
  handler: FarolModelCompactionHandler,
): FarolModelCompactionHandler {
  return (request) =>
    observeOperation(
      recorder,
      { source: "Codex", kind: "model.responses.compact", target: {} },
      () => handler(request),
    );
}
