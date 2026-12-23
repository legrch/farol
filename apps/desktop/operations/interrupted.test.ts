import { expect, it, vi } from "vitest";
import { fakeOperationsLog } from "../../../tests/support/operations-log";
import {
  noticeInterruptedCommand,
  recordInterruptedCommand,
} from "./interrupted";
import { OperationsStore } from "./store";

// An in-memory log and a status-port double; no process, provider or recovery.
it("records one durable UNKNOWN notice across fresh starts without resolving history", async () => {
  const log = fakeOperationsLog();
  const core = { interruptedCommand: vi.fn(async () => true) };
  const first = new OperationsStore(() => log.link);
  const second = new OperationsStore(() => log.link);
  await recordInterruptedCommand(core, first);
  expect(await first.shutdown(1000)).toBe(true);
  const before = await second.snapshot(1000);
  expect(before.entries).toHaveLength(1);
  expect(before.entries[0]).toMatchObject({
    kind: "computer_shell_start",
    code: "FRESH_SESSION_INTERRUPTED_COMMAND_UNKNOWN",
    outcome: "unknown",
    target: {},
  });
  await recordInterruptedCommand(core, second);
  expect(await second.shutdown(1000)).toBe(true);
  expect(log.entries).toHaveLength(1);
});

it("does not invent a notice without the current Go observation", async () => {
  const operations = { snapshot: vi.fn(), record: vi.fn() };
  await recordInterruptedCommand(
    { interruptedCommand: async () => false },
    operations,
  );
  expect(operations.snapshot).not.toHaveBeenCalled();
  expect(operations.record).not.toHaveBeenCalled();
  await expect(
    recordInterruptedCommand(
      {
        interruptedCommand: async () => {
          throw Error("STATUS_UNAVAILABLE");
        },
      },
      operations,
    ),
  ).rejects.toThrow("STATUS_UNAVAILABLE");
  expect(operations.record).not.toHaveBeenCalled();
});

it.each(["core", "lifecycle", "missing core"])(
  "only warns when the notice cannot be observed: %s",
  async (broken) => {
    const operations = { snapshot: vi.fn(), record: vi.fn() };
    const warn = vi.fn();
    const fail = () => {
      throw Error("gone");
    };
    await noticeInterruptedCommand({
      core: () =>
        broken === "missing core"
          ? null
          : {
              interruptedCommand: async () =>
                broken === "core" ? fail() : true,
            },
      operationsStore: () => operations,
      archivedShell: broken === "lifecycle" ? fail : () => false,
      warn,
    });
    expect(warn).toHaveBeenCalledWith(
      "The interrupted command notice is unavailable.",
    );
    expect(operations.record).not.toHaveBeenCalled();
  },
);
