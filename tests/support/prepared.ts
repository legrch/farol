import { vi } from "vitest";
import type { LedgerAnswer } from "../../apps/desktop/engine/bridge/chat/operation";
import type { ChatTaskVerdict } from "../../apps/desktop/engine/bridge/wire";
import { createOperationLedger } from "../../apps/desktop/chat/preview/ledger";
import {
  createPreparedTasks,
  type PreparedBridge,
} from "../../apps/desktop/chat/preview/prepared";
import { createCleanups } from "../../apps/desktop/host/quit/cleanups";

// Test-only. A scripted Go owner of the prepared task: every call answers done
// unless the test says otherwise. It holds nothing and judges nothing; the
// rules are the Go tests' (apps/engine/modules/chat/domain/task, app and desktop).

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

export function preparedBridge(script: Partial<PreparedBridge> = {}) {
  return {
    recover: vi.fn<PreparedBridge["recover"]>(
      script.recover ?? (async () => done({})),
    ),
    current: vi.fn<PreparedBridge["current"]>(
      script.current ?? (async () => done(stands)),
    ),
  };
}

/** The handler ports of the desktop's real owners over a scripted Go. */
export function preparedPorts(go: ReturnType<typeof preparedBridge>) {
  const operationLedger = createOperationLedger(() => null);
  return {
    operationLedger,
    preparedTasks: createPreparedTasks(() => go, createCleanups()),
    buildIdentity: { buildId: "build" },
  };
}
