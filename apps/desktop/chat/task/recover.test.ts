import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  publishDeepTests,
  recoverChatGptTask,
  recoverDeepTests,
  recoveredOperations,
  recoverWithin,
  reopenedLedger,
} from "./recover";

type Task = { readonly id: string; readonly result?: string | null };

function taskHarness(
  options: Readonly<{
    recover?: () => Promise<Task | null>;
    record?: (result: string) => Promise<{ ok: boolean }>;
  }> = {},
) {
  const events: string[] = [];
  const ports = {
    recover: vi.fn(async () => {
      events.push("recover");
      return options.recover ? options.recover() : null;
    }),
    recordObservation: vi.fn(async (result: string) => {
      events.push(`record:${result}`);
      return options.record ? options.record(result) : { ok: true };
    }),
    setRecoverableTask: vi.fn((value: Task | null) => {
      events.push(`task:${value?.id ?? "null"}`);
    }),
    setObservationPersisted: vi.fn((value: boolean) => {
      events.push(`persisted:${value}`);
    }),
  };
  return { events, ports };
}

describe("task recovery", () => {
  it("publishes a retained result before its observation is recorded", async () => {
    const h = taskHarness({ recover: async () => ({ id: "a", result: "x" }) });
    await recoverChatGptTask(h.ports);
    expect(h.events).toEqual([
      "recover",
      "task:a",
      "record:x",
      "persisted:true",
    ]);
  });

  it("offers no task when nothing was retained", async () => {
    const h = taskHarness();
    await recoverChatGptTask(h.ports);
    expect(h.events).toEqual(["recover", "task:null"]);
  });

  it("does not record a retained task that has no result", async () => {
    const h = taskHarness({ recover: async () => ({ id: "b", result: null }) });
    await recoverChatGptTask(h.ports);
    expect(h.events).toEqual(["recover", "task:b"]);
  });

  it("publishes the persisted flag from the recorded outcome", async () => {
    const h = taskHarness({
      recover: async () => ({ id: "c", result: "x" }),
      record: async () => ({ ok: false }),
    });
    await recoverChatGptTask(h.ports);
    expect(h.events.at(-1)).toBe("persisted:false");
  });

  it.each([
    [
      "the recovery is not answered",
      { recover: () => Promise.reject(new Error("unanswered")) },
      ["recover", "task:null", "persisted:false"],
    ],
    [
      "the record fails after publishing",
      {
        recover: async () => ({ id: "f", result: "x" }),
        record: () => Promise.reject(new Error("write failed")),
      },
      ["recover", "task:f", "record:x", "task:null", "persisted:false"],
    ],
  ])("clears both values when %s", async (_name, options, events) => {
    const h = taskHarness(options);
    await recoverChatGptTask(h.ports);
    expect(h.events).toEqual(events);
  });
});

describe("recovered operations", () => {
  it("asks once for the named journals and answers their records", async () => {
    const recover = vi.fn(async () => ({
      status: "done" as const,
      value: [],
    }));
    await expect(
      recoveredOperations({ recover }, true, false),
    ).resolves.toEqual([]);
    expect(recover).toHaveBeenCalledExactlyOnceWith(true, false);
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
          false,
        ),
      ).rejects.toThrow("CHATGPT_TASK_JOURNAL_FAILED");
    },
  );
});

describe("the ledger of a later engine", () => {
  it("answers both reads out of one reopen", async () => {
    const answers = {
      task: { status: "done" as const, value: [] },
      deep: { status: "refused" as const, code: "DEEP" },
    };
    const reopen = vi.fn(
      async (_fresh: boolean, _current: () => void) => answers,
    );
    const current = () => undefined;
    const ledger = reopenedLedger({ reopen }, current);
    expect(await ledger.recover(false, true)).toBe(answers.task);
    expect(await ledger.recover(true, true)).toBe(answers.deep);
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

describe("deep test recovery", () => {
  it("answers ready with the recovered attempts", async () => {
    const attempts = [{ id: 1 }];
    await expect(recoverDeepTests(async () => attempts)).resolves.toEqual({
      ready: true,
      tests: attempts,
    });
  });

  it("answers ready with none when nothing is outstanding", async () => {
    await expect(recoverDeepTests(async () => [])).resolves.toEqual({
      ready: true,
      tests: [],
    });
  });

  it("answers not ready, without attempts, when the scan fails", async () => {
    const outcome = await recoverDeepTests(async () => {
      throw new Error("DEEP_TEST_RECOVERY_UNAVAILABLE");
    });
    expect(outcome).toEqual({ ready: false });
    expect("tests" in outcome).toBe(false);
  });
});

describe("publishDeepTests", () => {
  it("publishes attempts only from a whole scan", () => {
    const calls: unknown[] = [];
    const ports = {
      setTests: (tests: readonly string[]) => calls.push(tests),
      setReady: (ready: boolean) => calls.push(ready),
    };
    publishDeepTests({ ready: true, tests: ["a"] }, ports);
    publishDeepTests({ ready: false }, ports);
    expect(calls).toEqual([["a"], true, false]);
  });
});
