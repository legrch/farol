import type {
  OperationMetadata,
  OperationReport,
  OperationsRecorder,
} from "../renderer/operations-contract";
import { closedAnswer } from "./answer";

/** The report of an answer, or of what was thrown in its place. */
export const answered = (
  value: unknown,
  rejected = false,
): OperationReport => ({
  answered: {
    value: closedAnswer(value, rejected),
    ...(rejected ? { rejected } : {}),
  },
});

/** Observe settlement without replacing the action's promise or admitting work.
 * How the operation ended is for the log owner to say. */
export function observeOperation<T>(
  recorder: OperationsRecorder,
  metadata: OperationMetadata,
  action: () => Promise<T>,
): Promise<T> {
  const start = performance.now();
  let finish: ReturnType<NonNullable<OperationsRecorder["begin"]>> = () => {};
  try {
    finish =
      recorder.begin?.(metadata) ??
      ((said, code, durationMs) =>
        recorder.record(metadata, said, code, durationMs));
  } catch {
    // Observation failure cannot suppress the action or alter its timing.
  }
  const record = (report: () => OperationReport) => {
    try {
      finish(report(), null, performance.now() - start);
    } catch {
      // The observer cannot replace settlement, including the original error.
    }
  };
  let original: Promise<T>;
  try {
    original = action();
  } catch (error) {
    // Even a thrown proxy/getter is opaque: do not inspect the exception.
    record(() => ({ thrown: true }));
    throw error;
  }
  void original.then(
    (value) => record(() => answered(value)),
    (error) => record(() => answered(error, true)),
  );
  return original;
}
