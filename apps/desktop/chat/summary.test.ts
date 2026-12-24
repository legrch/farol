import { describe, expect, it, vi } from "vitest";

import type { ChatGptReadonlyTaskResult } from "../../../src/apps/desktop/chatgpt/route";
import type { ContextLink, ContextReply, PageNote } from "../bridge/session";
import type { ChatSessionAsk } from "../bridge/wire";
import limits from "../../../tests/fixtures/handoff-limits.json";
import historyFacts from "../../../tests/fixtures/history-facts.json";
import {
  createContextSummaryPages,
  type ContextSummaryRoute,
  type ContextSummaryRoutes,
} from "./summary";

const history = [
  {
    type: "message",
    role: "user",
    content: [{ type: "input_text", text: "Keep the constraint." }],
  },
];

const completed: ChatGptReadonlyTaskResult = {
  state: "completed",
  code: null,
  deltaCount: 1,
  observedCharacters: 7,
  outputText: '{"a":1}',
  turnUserId: "user-1",
  turnAssistantId: "assistant-1",
  conversationUrl: "https://chatgpt.test/c/a",
};

const ended = (
  state: ChatGptReadonlyTaskResult["state"],
  code: string | null = null,
): ChatGptReadonlyTaskResult => ({
  state,
  code: code as ChatGptReadonlyTaskResult["code"],
  deltaCount: 0,
  observedCharacters: 0,
  outputText: "",
});

function route(url: string | null = "https://chatgpt.test/c/a") {
  const state = { url, result: completed, typed: [] as string[] };
  const fake = {
    runReadonlyTask: vi.fn<ContextSummaryRoute["runReadonlyTask"]>(
      async (prompt, _attachments, observer) => {
        await observer?.onDispatchIntent?.();
        state.typed.push(prompt);
        await observer?.onCorrelation?.({
          turnUserId: "user-1",
          turnAssistantId: "assistant-1",
        });
        return state.result;
      },
    ),
    observeReadonlyTask: vi.fn(async () => state.result),
    currentConversationUrl: () => state.url,
    retainedConversationUrl: () => state.url,
    resetConversation: vi.fn(() => {
      state.url = null;
    }),
    dispose: vi.fn(),
  } satisfies ContextSummaryRoute;
  return { state, fake };
}

function link(accept = true) {
  const notes: PageNote[] = [];
  const value: ContextLink = {
    history: async () => history,
    note: async (note) => {
      notes.push(note);
      return accept;
    },
  };
  return { value, notes };
}

type Given = { [K in keyof ChatSessionAsk]?: ChatSessionAsk[K] | undefined };

const ask = (kind: string, more: Given = {}): ChatSessionAsk =>
  ({
    ask: "1",
    kind,
    operation: "op-1",
    task: "task-1",
    source: "retained_agent",
    boundary: "boundary-1",
    url: "https://chatgpt.test/c/a",
    ...more,
  }) as ChatSessionAsk;

const fresh = (kind: string, more: Given = {}) =>
  ask(kind, { source: "canonical_history", ...more });

function pages(routes: Partial<ContextSummaryRoutes> = {}, budget?: number) {
  const retained = route();
  const made = route(null);
  const all = {
    retained: vi.fn(routes.retained ?? (() => retained.fake)),
    createFallback: vi.fn(routes.createFallback ?? (() => made.fake)),
    recoverFallback: vi.fn(routes.recoverFallback ?? (() => made.fake)),
    forget: vi.fn(routes.forget ?? (async () => true)),
  };
  return {
    retained,
    made,
    routes: all,
    driver: createContextSummaryPages({
      routes: all,
      contentBytes: () => limits.maximumCheckpointContentBytes,
      ...(budget === undefined ? {} : { maximumPromptCharacters: budget }),
    }),
  };
}

describe("the budget of a summary prompt", () => {
  it("is refused at construction when it is no budget", () => {
    expect(() => pages({}, -1)).toThrow(
      "CHATGPT_CONTEXT_SUMMARY_BUDGET_INVALID",
    );
  });

  it("summarizes a history of 2 MiB from its newest items", async () => {
    const long = Array.from({ length: 40 }, (_, n) => ({
      type: "message",
      role: "user",
      content: [
        { type: "input_text", text: `step ${n} ${"x".repeat(52_000)}` },
      ],
    }));
    const value = { ...link().value, history: async () => long };
    for (const [source, url, budget] of [
      ["canonical_history", undefined, 128 * 1_024],
      // A retained conversation may never have had the older items.
      ["retained_agent", "https://chatgpt.test/c/a", 128 * 1_024],
    ] as const) {
      const driver = pages();
      const asked = (kind: string) => ask(kind, { source, url });
      await expect(driver.driver.ask(asked("check"), value)).resolves.toEqual(
        {},
      );
      await driver.driver.ask(asked("open"), value);
      await expect(
        driver.driver.ask(asked("submit"), value),
      ).resolves.toMatchObject({
        state: "completed",
        output: { output: '{"a":1}' },
      });
      const page = source === "retained_agent" ? driver.retained : driver.made;
      const [prompt = ""] = page.state.typed;
      expect(prompt.length).toBeLessThanOrEqual(budget);
      // Nearly the whole room, not a short tail.
      expect(prompt.length).toBeGreaterThan(budget / 2);
      expect(prompt).toContain("step 39 ");
      expect(prompt).not.toContain("step 0 ");
      expect(prompt).toContain("[Farol: ");
    }
  });

  it("puts the earlier checkpoint in the prompt once", async () => {
    const carried = historyFacts.find((row) => row.carried)!.history[0];
    const { encrypted_content: marker } = carried as {
      encrypted_content: string;
    };
    const marked = [
      { ...history[0]!, content: [{ type: "input_text", text: marker }] },
      ...history,
    ];
    const driver = pages();
    const value = { ...link().value, history: async () => marked };
    await driver.driver.ask(ask("open"), value);
    await driver.driver.ask(ask("submit"), value);
    const [prompt] = driver.retained.state.typed;
    expect(prompt).toContain("the previous checkpoint stands here");
    expect(prompt).not.toContain(marker);
  });

  it("answers a check by the composed prompt", async () => {
    await expect(
      pages().driver.ask(ask("check"), link().value),
    ).resolves.toEqual({});
    await expect(
      pages({}, 1_000).driver.ask(ask("check"), {
        ...link().value,
        history: async () => [
          {
            ...history[0],
            content: [{ type: "input_text", text: "x".repeat(2_000) }],
          },
        ],
      }),
    ).resolves.toEqual({ code: "COMPACTION_BUDGET_EXCEEDED" });
  });

  it("refuses a history whose earlier checkpoint cannot be read", async () => {
    const broken = {
      ...link().value,
      history: async () => [
        {
          type: "message",
          role: "user",
          content: [{ type: "input_text", text: "farol-checkpoint-v1:????" }],
        },
      ],
    };
    const h = pages();
    const checked = await h.driver.ask(ask("check"), broken);
    expect(checked.code).toMatch(/^HOST_CHECKPOINT/);
    await h.driver.ask(ask("open"), link().value);
    await expect(h.driver.ask(ask("submit"), broken)).resolves.toEqual({
      state: "not_submitted",
      code: checked.code,
    });
    expect(h.retained.fake.runReadonlyTask).not.toHaveBeenCalled();
  });
});

describe("opening the page of an operation", () => {
  it("shows the retained page's conversation", async () => {
    await expect(
      pages().driver.ask(ask("open"), link().value),
    ).resolves.toEqual({
      found: true,
      current: "https://chatgpt.test/c/a",
      retained: "https://chatgpt.test/c/a",
    });
  });

  it("makes a page of its own for a canonical history, once", async () => {
    const h = pages();
    const open = () =>
      h.driver.ask(fresh("open", { url: undefined }), link().value);
    await expect(open()).resolves.toEqual({ found: true });
    await open();
    expect(h.routes.createFallback).toHaveBeenCalledExactlyOnceWith({
      taskId: "task-1",
    });
  });

  it("takes up the conversation a canonical history was sent to", async () => {
    const h = pages();
    await h.driver.ask(fresh("open"), link().value);
    expect(h.routes.recoverFallback).toHaveBeenCalledExactlyOnceWith(
      { taskId: "task-1" },
      "https://chatgpt.test/c/a",
    );
    expect(h.routes.createFallback).not.toHaveBeenCalled();
  });

  it.each([
    ["no page is retained", { retained: () => null }, ask("open")],
    [
      "making the page fails",
      {
        createFallback: (): ContextSummaryRoute => {
          throw new Error("no window");
        },
      },
      fresh("open", { url: undefined }),
    ],
    [
      "a canonical history names no operation",
      {},
      fresh("open", { operation: undefined }),
    ],
  ])("finds nothing when %s", async (_name, routes, given) => {
    await expect(
      pages(routes).driver.ask(given, link().value),
    ).resolves.toEqual({ found: false });
  });
});

describe("submitting a summary", () => {
  it("records the send before the prompt and the turn after it", async () => {
    const h = pages();
    const l = link();
    await h.driver.ask(ask("open"), l.value);
    await expect(h.driver.ask(ask("submit"), l.value)).resolves.toMatchObject({
      state: "completed",
      // A history without a checkpoint brings none.
      output: { output: '{"a":1}' },
    });
    expect(l.notes).toEqual([
      { url: "https://chatgpt.test/c/a" },
      {
        url: "https://chatgpt.test/c/a",
        userId: "user-1",
        assistantId: "assistant-1",
      },
    ]);
    expect(h.retained.state.typed).toHaveLength(1);
  });

  // What that history proves is Go's to read, from the history it holds.
  it("uploads the checkpoint the history brought beside the answer", async () => {
    const carrying = historyFacts.find((row) => row.carried !== null)!;
    const h = pages();
    const l = { ...link().value, history: async () => carrying.history };
    await h.driver.ask(ask("open"), l);
    await expect(h.driver.ask(ask("submit"), l)).resolves.toMatchObject({
      output: { output: '{"a":1}', checkpoint: carrying.carried },
    });
  });

  it.each([
    // Both are under a million characters; only the bytes differ.
    ["keeps an answer one upload holds", "g", 800_000, true],
    ["leaves out one it cannot", "\u20ac", 800_000, false],
  ])("%s", async (_name, letter, length, sent) => {
    const h = pages();
    const outputText = JSON.stringify({ goal: letter.repeat(length) });
    h.retained.state.result = { ...completed, outputText };
    await h.driver.ask(ask("open"), link().value);
    await expect(
      h.driver.ask(ask("submit"), link().value),
    ).resolves.toMatchObject({
      state: "completed",
      output: { output: sent ? outputText : "" },
    });
  });

  it("names the conversation the turn ended in, not the one shown after it", async () => {
    const h = pages();
    await h.driver.ask(ask("open"), link().value);
    h.retained.fake.runReadonlyTask.mockImplementationOnce(async () => {
      h.retained.state.url = "https://chatgpt.test/c/other";
      return completed;
    });
    await expect(
      h.driver.ask(ask("submit"), link().value),
    ).resolves.toMatchObject({
      url: "https://chatgpt.test/c/a",
      userId: "user-1",
      assistantId: "assistant-1",
    });
  });

  it("types nothing when the send cannot be recorded", async () => {
    const h = pages();
    const l = link(false);
    await h.driver.ask(ask("open"), l.value);
    await expect(h.driver.ask(ask("submit"), l.value)).rejects.toThrow(
      "CONTEXT_SUMMARY_RECORD_REFUSED",
    );
    expect(h.retained.state.typed).toEqual([]);
  });

  it.each([
    ["no page was opened", false, ask("submit"), "SUMMARY_SOURCE_UNAVAILABLE"],
    [
      "the page moved to another conversation",
      true,
      ask("submit", { url: "https://chatgpt.test/c/other" }),
      "SUMMARY_SOURCE_MOVED",
    ],
  ])("sends nothing when %s", async (_name, open, given, code) => {
    const h = pages();
    if (open) await h.driver.ask(ask("open"), link().value);
    await expect(h.driver.ask(given, link().value)).resolves.toEqual({
      state: "not_submitted",
      code,
    });
    expect(h.retained.fake.runReadonlyTask).not.toHaveBeenCalled();
  });

  it("says nothing was submitted when the history cannot be read", async () => {
    const h = pages();
    await h.driver.ask(ask("open"), link().value);
    await expect(
      h.driver.ask(ask("submit"), {
        ...link().value,
        history: async () => {
          throw new Error("context_session_answer_unreadable");
        },
      }),
    ).resolves.toEqual({
      state: "not_submitted",
      code: "SUMMARY_SOURCE_UNAVAILABLE",
    });
    expect(h.retained.fake.runReadonlyTask).not.toHaveBeenCalled();
  });

  it.each<[ChatGptReadonlyTaskResult, ContextReply]>([
    [
      ended("failed_before_submit", "COMPOSER_MISSING"),
      { state: "not_submitted", code: "COMPOSER_MISSING" },
    ],
    [ended("not_authenticated"), { state: "not_authenticated" }],
    [
      {
        ...ended("outcome_unknown", "LOST"),
        turnUserId: "user-9",
        turnAssistantId: null,
      },
      { state: "outcome_unknown", code: "LOST", userId: "user-9" },
    ],
  ])("says what became of a prompt: %o", async (result, reply) => {
    const h = pages();
    h.retained.state.result = result;
    await h.driver.ask(ask("open"), link().value);
    await expect(h.driver.ask(ask("submit"), link().value)).resolves.toEqual(
      reply,
    );
  });
});

describe("observing a submitted summary", () => {
  const observe = ask("observe", { userId: "user-1" });

  it("reads the named turn and never types", async () => {
    const h = pages();
    await h.driver.ask(ask("open"), link().value);
    await expect(h.driver.ask(observe, link().value)).resolves.toMatchObject({
      state: "completed",
    });
    expect(h.retained.fake.observeReadonlyTask).toHaveBeenCalledWith(
      expect.objectContaining({ turnUserId: "user-1", turnAssistantId: null }),
    );
    expect(h.retained.fake.runReadonlyTask).not.toHaveBeenCalled();
  });

  it.each([
    ["no page was opened", false, observe, completed],
    ["no turn is named", true, ask("observe"), completed],
    ["the turn has no result", true, observe, ended("outcome_unknown")],
  ])("is unknown when %s", async (_name, open, given, result) => {
    const h = pages();
    h.retained.state.result = result;
    if (open) await h.driver.ask(ask("open"), link().value);
    await expect(h.driver.ask(given, link().value)).resolves.toEqual({
      state: "outcome_unknown",
    });
  });
});

describe("leaving a conversation", () => {
  it("resets the named conversation and no newer one", async () => {
    const h = pages();
    await expect(
      h.driver.ask(
        ask("reset", { url: "https://chatgpt.test/c/older" }),
        link().value,
      ),
    ).resolves.toEqual({ reset: false });
    expect(h.retained.fake.resetConversation).not.toHaveBeenCalled();
    await expect(h.driver.ask(ask("reset"), link().value)).resolves.toEqual({
      reset: true,
    });
    // One already left is reset without touching the page again.
    await expect(h.driver.ask(ask("reset"), link().value)).resolves.toEqual({
      reset: true,
    });
    expect(h.retained.fake.resetConversation).toHaveBeenCalledOnce();
  });

  it("is done only once the stored address is cleared", async () => {
    let written = (_durable: boolean) => {};
    const h = pages({
      forget: () =>
        new Promise<boolean>((resolve) => {
          written = resolve;
        }),
    });
    let answered = false;
    const reset = h.driver.ask(ask("reset"), link().value).finally(() => {
      answered = true;
    });
    await new Promise((resolve) => setImmediate(resolve));
    expect([
      h.retained.fake.resetConversation.mock.calls.length,
      answered,
    ]).toEqual([1, false]);
    written(true);
    await expect(reset).resolves.toEqual({ reset: true });

    // A write that is not known to have happened retires nothing, also when the
    // page shows the conversation no more.
    const kept = h.driver.ask(ask("reset"), link().value);
    await new Promise((resolve) => setImmediate(resolve));
    written(false);
    await expect(kept).rejects.toThrow("CONTEXT_SUMMARY_ADDRESS_KEPT");
  });

  it("is not done without a page", async () => {
    await expect(
      pages({ retained: () => null }).driver.ask(ask("reset"), link().value),
    ).resolves.toEqual({ reset: false });
  });

  it("disposes of a page it made and of no retained one", async () => {
    const h = pages();
    await h.driver.ask(ask("open"), link().value);
    await h.driver.ask(ask("dispose"), link().value);
    await h.driver.ask(fresh("open", { operation: "op-2" }), link().value);
    await h.driver.ask(fresh("dispose", { operation: "op-2" }), link().value);
    expect(h.retained.fake.dispose).not.toHaveBeenCalled();
    expect(h.made.fake.dispose).toHaveBeenCalledOnce();
  });

  it("refuses an ask it does not know", async () => {
    await expect(
      pages().driver.ask(ask("other"), link().value),
    ).rejects.toThrow("CONTEXT_SUMMARY_ASK_UNKNOWN");
  });
});
