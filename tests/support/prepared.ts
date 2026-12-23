import { vi } from "vitest";
import type { LedgerAnswer } from "../../apps/desktop/bridge/operation";
import type { TaskFinished } from "../../apps/desktop/bridge/prepared";
import type {
  ChatTaskFinish,
  ChatTaskPrepared,
  ChatTaskSubmitted,
  ChatTaskVerdict,
} from "../../apps/desktop/bridge/wire";
import { createOperationLedger } from "../../apps/desktop/chat/ledger";
import {
  createPreparedTasks,
  type PreparedBridge,
} from "../../apps/desktop/chat/prepared";
import { createCleanups } from "../../apps/desktop/host/cleanups";

// Test-only. A scripted Go owner of the prepared task: every call answers done
// unless the test says otherwise. It holds nothing and judges nothing; the
// rules are the Go tests' (modules/chat/domain/task, app and desktop).

export const done = <T>(value: T): LedgerAnswer<T> => ({
  status: "done",
  value,
});

/** A verdict over a task that is current and may be asked about. */
export const stands: ChatTaskVerdict = {
  drop: false,
  stands: true,
  confirmable: true,
};

export const prepared: ChatTaskPrepared = {
  expiresAt: "2026-12-23T00:10:00.000Z",
  files: [
    {
      name: "notes.txt",
      mimeType: "text/plain",
      bytes: "5",
      sha256: "a".repeat(64),
      stagedPath: "/fixture/staging/notes.txt",
    },
    {
      name: "plan.md",
      mimeType: "text/markdown",
      bytes: "7",
      sha256: "b".repeat(64),
      stagedPath: "/fixture/staging/plan.md",
    },
  ],
};

/** A permit of the one Send, over those copies. */
export const permitted: ChatTaskSubmitted = {
  granted: true,
  send: { prompt: "prompt text", files: prepared.files },
};

/** What Go kept of a task that ended so. */
export const finished = (
  command: ChatTaskFinish,
  over: Partial<TaskFinished> = {},
): TaskFinished => ({
  removed: true,
  saved: command.page
    ? done({ view: "retained", continuity: "retained" })
    : null,
  record: done({
    schema: 1,
    operationId: command.operationId,
    kind: "attachment",
    phase: "result_retained",
    createdAt: "2026-12-23T00:00:00.000Z",
    updatedAt: "2026-12-23T00:00:00.000Z",
    result: {
      state: command.state,
      code: command.code ?? null,
      deltaCount: Number(command.deltaCount),
      observedCharacters: Number(command.observedCharacters),
      attachmentCount: 2,
      totalBytes: 12,
      stagingCleanup: "removed",
    },
  }),
  ...over,
});

export function preparedBridge(script: Partial<PreparedBridge> = {}) {
  return {
    recover: vi.fn<PreparedBridge["recover"]>(
      script.recover ?? (async () => done({})),
    ),
    current: vi.fn<PreparedBridge["current"]>(
      script.current ?? (async () => done(stands)),
    ),
    prepare: vi.fn<PreparedBridge["prepare"]>(
      script.prepare ?? (async () => done(prepared)),
    ),
    submit: vi.fn<PreparedBridge["submit"]>(
      script.submit ?? (async () => done(permitted)),
    ),
    finish: vi.fn<PreparedBridge["finish"]>(
      script.finish ?? (async (command) => done(finished(command))),
    ),
    cancel: vi.fn<PreparedBridge["cancel"]>(
      script.cancel ?? (async () => done({ removed: true })),
    ),
  };
}

/** The handler ports of the desktop's real owners over a scripted Go. */
export function preparedPorts(go: ReturnType<typeof preparedBridge>) {
  const operationLedger = createOperationLedger(() => null);
  return {
    operationLedger,
    preparedTasks: createPreparedTasks(
      () => go,
      operationLedger,
      createCleanups(),
    ),
    buildIdentity: { buildId: "build" },
  };
}
