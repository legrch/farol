import { describe, expect, it, vi } from "vitest";
import {
  publishDeepTests,
  recoverChatGptConversation,
  recoverChatGptTask,
  recoverDeepTests,
  recoveredOperations,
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

type Conversation = {
  readonly state: string;
  readonly conversationUrl: string | null;
};

function conversationHarness(
  load: () => Promise<Conversation | null>,
  canonical: (url: string) => string | null = (url) => url,
  create?: () => never,
) {
  const events: string[] = [];
  const store = {
    load: vi.fn(async () => {
      events.push("load");
      return load();
    }),
  };
  const ports = {
    create: create ?? (() => store),
    canonicalUrl: vi.fn(canonical),
    setStore: vi.fn((value: typeof store | null) => {
      events.push(value === null ? "store:null" : "store:set");
    }),
    setConversation: vi.fn((value: Conversation | null) => {
      events.push(`conversation:${value?.state ?? "null"}`);
    }),
  };
  return { events, store, ports };
}

describe("conversation recovery", () => {
  const retained = {
    state: "retained",
    conversationUrl: "https://chatgpt.test/c/1",
  };

  it("answers the canonical address of a retained conversation", async () => {
    const h = conversationHarness(async () => retained);
    await expect(recoverChatGptConversation(h.ports)).resolves.toEqual({
      retainedUrl: "https://chatgpt.test/c/1",
    });
    expect(h.events).toEqual(["store:set", "load", "conversation:retained"]);
    expect(h.ports.canonicalUrl).toHaveBeenCalledWith(
      "https://chatgpt.test/c/1",
    );
  });

  it("publishes the store before the load and the conversation after it", async () => {
    let seenDuringLoad: string[] = [];
    const h = conversationHarness(async () => {
      seenDuringLoad = [...h.events];
      return retained;
    });
    await recoverChatGptConversation(h.ports);
    expect(seenDuringLoad).toEqual(["store:set", "load"]);
  });

  it("starts at home with the store kept when nothing is stored", async () => {
    const h = conversationHarness(async () => null);
    await expect(recoverChatGptConversation(h.ports)).resolves.toEqual({
      retainedUrl: null,
    });
    expect(h.events).toEqual(["store:set", "load", "conversation:null"]);
    expect(h.ports.canonicalUrl).not.toHaveBeenCalled();
  });

  it("starts at home with the conversation kept when it is not retained", async () => {
    const h = conversationHarness(async () => ({
      state: "cleared",
      conversationUrl: null,
    }));
    await expect(recoverChatGptConversation(h.ports)).resolves.toEqual({
      retainedUrl: null,
    });
    expect(h.events).toEqual(["store:set", "load", "conversation:cleared"]);
  });

  it("treats a retained record without an address as corrupt", async () => {
    const h = conversationHarness(async () => ({
      state: "retained",
      conversationUrl: null,
    }));
    await expect(recoverChatGptConversation(h.ports)).resolves.toEqual({
      retainedUrl: null,
    });
    expect(h.events).toEqual([
      "store:set",
      "load",
      "conversation:retained",
      "store:null",
      "conversation:null",
    ]);
  });

  it("treats a non-canonical address as corrupt", async () => {
    const h = conversationHarness(
      async () => retained,
      () => "https://chatgpt.test/",
    );
    await expect(recoverChatGptConversation(h.ports)).resolves.toEqual({
      retainedUrl: null,
    });
    expect(h.events.slice(-2)).toEqual(["store:null", "conversation:null"]);
  });

  it("treats an address that cannot be canonicalized as corrupt", async () => {
    const h = conversationHarness(
      async () => retained,
      () => null,
    );
    await expect(recoverChatGptConversation(h.ports)).resolves.toEqual({
      retainedUrl: null,
    });
    expect(h.events.slice(-2)).toEqual(["store:null", "conversation:null"]);
  });

  it("treats a failing canonicalization as corrupt", async () => {
    const h = conversationHarness(
      async () => retained,
      () => {
        throw new Error("refused");
      },
    );
    await expect(recoverChatGptConversation(h.ports)).resolves.toEqual({
      retainedUrl: null,
    });
    expect(h.events.slice(-2)).toEqual(["store:null", "conversation:null"]);
  });

  it("clears the store and conversation when the load fails", async () => {
    const h = conversationHarness(async () => {
      throw new Error("unreadable");
    });
    await expect(recoverChatGptConversation(h.ports)).resolves.toEqual({
      retainedUrl: null,
    });
    expect(h.events).toEqual([
      "store:set",
      "load",
      "store:null",
      "conversation:null",
    ]);
  });

  it("clears both when the store cannot be created", async () => {
    const h = conversationHarness(
      async () => null,
      undefined,
      () => {
        throw new Error("root refused");
      },
    );
    await expect(recoverChatGptConversation(h.ports)).resolves.toEqual({
      retainedUrl: null,
    });
    expect(h.events).toEqual(["store:null", "conversation:null"]);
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
