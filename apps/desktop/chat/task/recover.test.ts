import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  recoverChatGptTask,
  recoveredOperations,
  recoverWithin,
  reopenedLedger,
} from "./recover";

describe("task recovery", () => {
  it.each([{ id: "a", result: {} }, null])(
    "publishes the ledger answer %o",
    async (task) => {
      const setRecoverableTask = vi.fn();
      await recoverChatGptTask({
        recover: async () => task,
        setRecoverableTask,
      });
      expect(setRecoverableTask).toHaveBeenCalledExactlyOnceWith(task);
    },
  );
  it("clears the task on a lost journal read", async () => {
    const setRecoverableTask = vi.fn();
    await recoverChatGptTask({
      recover: async () => {
        throw new Error("lost");
      },
      setRecoverableTask,
    });
    expect(setRecoverableTask).toHaveBeenCalledExactlyOnceWith(null);
  });
});

describe("recovered operations", () => {
  it("asks once and answers the records", async () => {
    const recover = vi.fn(async () => ({
      status: "done" as const,
      value: [],
    }));
    await expect(recoveredOperations({ recover }, true)).resolves.toEqual([]);
    expect(recover).toHaveBeenCalledExactlyOnceWith(true);
  });

  it.each(["refused", "unknown"] as const)(
    "throws when the recovery is %s",
    async (status) => {
      await expect(
        recoveredOperations(
          {
            recover: async () => ({
              status,
              code: "CHATGPT_TASK_JOURNAL_FAILED",
            }),
          },
          false,
        ),
      ).rejects.toThrow("CHATGPT_TASK_JOURNAL_FAILED");
    },
  );
});

describe("the ledger of a later engine", () => {
  it("answers the read out of a reopen", async () => {
    const answer = { status: "done" as const, value: [] };
    const reopen = vi.fn(
      async (_fresh: boolean, _current: () => void) => answer,
    );
    const current = () => undefined;
    const ledger = reopenedLedger({ reopen }, current);
    expect(await ledger.recover(true)).toBe(answer);
    expect(reopen).toHaveBeenCalledExactlyOnceWith(true, current);
  });
});

describe("a recovery with a deadline", () => {
  beforeEach(() => void vi.useFakeTimers());
  afterEach(() => void vi.useRealTimers());

  it("is current until it ends", async () => {
    const read = recoverWithin(1_000, "LATE", async (current) => {
      await new Promise((resolve) => setTimeout(resolve, 999));
      current();
      return "read";
    });
    await vi.advanceTimersByTimeAsync(999);
    await expect(read).resolves.toBe("read");
  });

  it("goes nowhere from the deadline on", async () => {
    const steps: string[] = [];
    let end!: () => void;
    const late = recoverWithin(1_000, "LATE", async (current) => {
      await new Promise<void>((resolve) => (end = resolve));
      steps.push("woke");
      current();
      steps.push("wrote");
    });
    const given = expect(late).rejects.toThrow("LATE");
    await vi.advanceTimersByTimeAsync(1_000);
    await given;
    end();
    await vi.advanceTimersByTimeAsync(0);
    expect(steps).toEqual(["woke"]);
  });
});
