import fs from "node:fs/promises";
import path from "node:path";

// Test-only. Writes an operation record as its owner in Go does: the spelling is
// the one tests/fixtures/chatgpt-task-journal.json states. It judges no step.

const STAMP = "2026-09-18T16:00:00.000Z";

const UNKNOWN = {
  state: "outcome_unknown",
  code: "CHATGPT_TASK_INTERRUPTED_AFTER_INTENT",
  deltaCount: 0,
  observedCharacters: 0,
};

/**
 * The file of one operation: a deep test's in the state directory, or the
 * shared journal in its own.
 */
export function operationFile(directory, operationId, { deep = false } = {}) {
  const file = path.join(
    directory,
    deep ? `deep-test-${operationId}.json` : "chatgpt-task-journal.json",
  );
  let record = {
    schema: 1,
    operationId,
    kind: "readonly",
    phase: "prepared",
    createdAt: STAMP,
    updatedAt: STAMP,
    result: null,
  };
  async function save(phase, result = record.result) {
    record = {
      ...record,
      phase,
      result: result && {
        attachmentCount: 0,
        totalBytes: 0,
        stagingCleanup: null,
        ...result,
      },
    };
    await fs.mkdir(directory, { recursive: true, mode: 0o700 });
    const temporary = `${file}.tmp`;
    await fs.writeFile(temporary, `${JSON.stringify(record, null, 2)}\n`, {
      mode: 0o600,
    });
    await fs.rename(temporary, file);
  }
  return {
    prepare: () => save("prepared"),
    intent: () => save("dispatch_intent"),
    retain: (result) => save("result_retained", result),
    /** What a restart makes of an intent without a result. */
    interrupt: () => save("result_retained", UNKNOWN),
    acknowledge: () => save("delivery_acknowledged"),
    load: async () => JSON.parse(await fs.readFile(file, "utf8")),
  };
}
