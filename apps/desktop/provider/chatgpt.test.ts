import fs from "node:fs/promises";
import { ServerResponse } from "node:http";
import os from "node:os";
import path from "node:path";
import { createHash } from "node:crypto";
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  startCodexChatGptProvider,
  type CodexChatGptConversation,
  type CodexChatGptProviderRuntime,
} from "./chatgpt";
import { failure } from "../../../src/pkg/kernel/domain/result";
import { CodexContextContinuity } from "./continuity";
import { turnKey, turnTag } from "./identity";
import { canonicalJson } from "./registry";
import records from "../../../tests/fixtures/provider-turn-records.json" with { type: "json" };
import {
  fileJournal,
  type ProviderTurnJournal,
} from "../../../tests/support/journal";
import { localOwner, RouteBAdmission } from "../../../tests/support/turns";

function memoryJournal(): ProviderTurnJournal {
  const admitted = new Map<string, string>();
  return {
    admit: async (key, intentSha256) => {
      const existing = admitted.get(key);
      if (existing === undefined) {
        admitted.set(key, intentSha256);
        return "admitted";
      }
      return existing === intentSha256 ? "replayed" : "conflict";
    },
    release: async (key) => {
      admitted.delete(key);
    },
  };
}

class SseReader {
  private readonly reader: ReadableStreamDefaultReader<Uint8Array>;
  private readonly decoder = new TextDecoder();
  private readonly pending: Readonly<Record<string, unknown>>[] = [];
  private carry = "";
  readonly events: Readonly<Record<string, unknown>>[] = [];

  constructor(response: Response) {
    if (!response.body) throw new Error("SSE_BODY_MISSING");
    this.reader = response.body.getReader();
  }

  async until(type: string): Promise<Readonly<Record<string, unknown>>> {
    for (;;) {
      while (this.pending.length > 0) {
        const event = this.pending.shift();
        if (!event) continue;
        this.events.push(event);
        if (event.type === type) return event;
      }
      const chunk = await this.reader.read();
      if (chunk.done) throw new Error(`SSE_ENDED_BEFORE:${type}`);
      this.carry += this.decoder.decode(chunk.value, { stream: true });
      const frames = this.carry.split("\n\n");
      this.carry = frames.pop() ?? "";
      for (const frame of frames) {
        const data = frame
          .split("\n")
          .find((line) => line.startsWith("data: "))
          ?.slice(6);
        if (!data) continue;
        this.pending.push(
          JSON.parse(data) as Readonly<Record<string, unknown>>,
        );
      }
    }
  }
}

function requestBody(model = "legacy-route/mind") {
  return {
    model,
    stream: true,
    store: false,
    input: [
      {
        type: "message",
        role: "user",
        content: [{ type: "input_text", text: "Say hello" }],
      },
    ],
    tools: [],
    client_metadata: {
      session_id: "session-route-b",
      thread_id: "thread-route-b",
      turn_id: "turn-route-b",
      root_turn_id: "turn-route-b",
    },
  };
}

function toolRequestBody() {
  return {
    ...requestBody(),
    tools: [
      {
        type: "function",
        name: "exec_command",
        description: "Run one command through the exact native host registry.",
        parameters: {
          type: "object",
          properties: { cmd: { type: "string", minLength: 1 } },
          required: ["cmd"],
          additionalProperties: false,
        },
        strict: true,
      },
    ],
  };
}

function compactionHistory() {
  return [
    {
      type: "message",
      role: "user",
      content: [{ type: "input_text", text: "Keep the latest constraint." }],
    },
  ];
}

function compactionMetadata() {
  return JSON.stringify({
    thread_id: "thread-route-b",
    turn_id: "turn-compact-1",
  });
}

describe("Farol Codex to ChatGPT provider transport", () => {
  let runtime: CodexChatGptProviderRuntime | null = null;

  afterEach(async () => {
    await runtime?.close();
    runtime = null;
    vi.restoreAllMocks();
  });

  it.each([
    ["answered before it failed", true, "c/a", "second"],
    ["failed before it was typed", false, "c/a", "first\n\nsecond"],
    ["answered in a conversation now gone", true, "c/b", "first\n\nsecond"],
    [
      "answered before the page lost its address",
      true,
      null,
      "first\n\nsecond",
    ],
    ["showed an answer item", "item", "c/a", "second"],
  ])(
    "types the message of a turn that %s as often as it must",
    async (_name, answered, next, expected) => {
      const prompts: string[] = [];
      const message = (id: string, text: string) => ({
        type: "message",
        role: "user",
        id,
        content: [{ type: "input_text", text }],
      });
      runtime = await startCodexChatGptProvider({
        ready: () => true,
        model: "chatgpt",
        token: "bounded-request-test-token",
        owner: localOwner({ journal: memoryJournal() }),
        conversation: {
          run: async (input, observer) => {
            const open = prompts.length === 0 ? "c/a" : next;
            prompts.push(observer.promptFor?.(open).prompt ?? input.prompt);
            if (answered === "item") {
              await observer.onVisibleItem!({
                sequence: 1,
                id: "answer-1",
                channel: "answer",
                text: "Half",
              });
            } else if (answered) {
              await observer.onTextDelta({
                sequence: 1,
                delta: "Half",
                text: "Half",
                observedCharacters: 4,
              });
            }
            return {
              state: answered ? "outcome_unknown" : "failed_before_submit",
              code: "CHATGPT_TASK_ERROR",
              outputText: answered ? "Half" : "",
              observedProvider: "farol",
              observedModel: "chatgpt",
              observedMode: null,
              conversation: "c/a",
            };
          },
        },
      });
      const send = async (turn: string, input: unknown[]) => {
        const body = requestBody("chatgpt");
        const response = await fetch(`${runtime!.baseUrl}/v1/responses`, {
          method: "POST",
          headers: {
            authorization: "Bearer bounded-request-test-token",
            "content-type": "application/json",
          },
          body: JSON.stringify({
            ...body,
            input,
            client_metadata: {
              ...body.client_metadata,
              turn_id: turn,
              root_turn_id: turn,
            },
          }),
        });
        await response.text();
      };
      await send("turn-1", [message("msg_1", "first")]);
      await send("turn-2", [
        message("msg_1", "first"),
        message("msg_2", "second"),
      ]);
      expect(prompts).toEqual(["first", expected]);
    },
  );

  const compactionPost = async (
    base: string,
    headers: Record<string, string>,
    body: unknown,
    signal?: AbortSignal,
  ) =>
    fetch(`${base}/v1/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer bounded-request-test-token",
        "content-type": "application/json",
        ...headers,
      },
      body: JSON.stringify(body),
      ...(signal ? { signal } : {}),
    });
  const compacting = {
    "x-codex-turn-metadata": JSON.stringify({
      thread_id: "thread-route-b",
      turn_id: "turn-compact-1",
      request_kind: "compaction",
      compaction: {
        implementation: "responses",
        phase: "standalone_turn",
        reason: "user_requested",
        strategy: "memento",
        trigger: "manual",
      },
    }),
  };

  it.each([
    ["has read it", true, 422],
    ["still holds it", false, 503],
  ])(
    "takes the next large compaction once the first %s, whatever its client did",
    async (_name, reads, status) => {
      let calls = 0;
      let release = () => {};
      const pending = new Promise<void>((resolve) => (release = resolve));
      runtime = await startCodexChatGptProvider({
        ready: () => true,
        model: "chatgpt",
        token: "bounded-request-test-token",
        owner: localOwner({ journal: memoryJournal() }),
        conversation: completes,
        compaction: {
          compact: async (input) => {
            calls += 1;
            if (reads) input.parsed?.();
            if (calls === 1) await pending;
            return failure("HOST_COMPACTION_OPAQUE");
          },
        },
      });
      const client = new AbortController();
      const large = sized(5 * 1_024 * 1_024);
      const first = compactionPost(
        runtime.baseUrl,
        compacting,
        large,
        client.signal,
      ).catch(() => null);
      await vi.waitFor(() => expect(calls).toBe(1));
      // One client stays, the other leaves: only the body decides.
      if (!reads) {
        client.abort();
        await first;
      }
      const second = compactionPost(runtime.baseUrl, compacting, large);
      if (reads) await vi.waitFor(() => expect(calls).toBe(2));
      expect((await second).status).toBe(status);
      release();
    },
  );

  it("tells the owner of an old block to apply the updated settings", async () => {
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "chatgpt",
      token: "bounded-request-test-token",
      owner: localOwner({ journal: memoryJournal() }),
      conversation: completes,
      compaction: new CodexContextContinuity({
        session: {} as never,
        limits: {} as never,
      }),
    });
    const response = await compactionPost(runtime.baseUrl, compacting, {
      ...requestBody("chatgpt"),
      client_metadata: undefined,
    });
    expect(response.status).toBe(422);
    await expect(response.json()).resolves.toEqual({
      error: {
        code: "HOST_COMPACTION_LOCAL_UNSUPPORTED",
        message: expect.stringContaining("Apply the updated provider settings"),
      },
    });
  });

  it("retains coalesced SSE frames between sequential expectations", async () => {
    const payload = [
      'event: first\ndata: {"type":"first"}\n\n',
      'event: second\ndata: {"type":"second"}\n\n',
    ].join("");
    const response = new Response(
      new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(new TextEncoder().encode(payload));
          controller.close();
        },
      }),
    );
    const stream = new SseReader(response);

    await expect(stream.until("first")).resolves.toEqual({ type: "first" });
    await expect(stream.until("second")).resolves.toEqual({ type: "second" });
    expect(stream.events).toEqual([{ type: "first" }, { type: "second" }]);
  });

  const completes: CodexChatGptConversation = {
    run: async (_input, observer) => {
      await observer.onVisibleItem!({
        sequence: 1,
        id: "answer-1",
        channel: "answer",
        text: "Done.",
      });
      return {
        state: "completed",
        code: null,
        outputText: "Done.",
        observedProvider: "farol",
        observedModel: "chatgpt",
        observedMode: null,
      };
    },
  };
  async function post(
    conversation: CodexChatGptConversation,
    body: unknown,
    route = "responses",
  ) {
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "chatgpt",
      token: "bounded-request-test-token",
      owner: localOwner({ journal: memoryJournal() }),
      conversation,
    });
    return fetch(`${runtime.baseUrl}/v1/${route}`, {
      method: "POST",
      headers: {
        authorization: "Bearer bounded-request-test-token",
        "content-type": "application/json",
      },
      body: JSON.stringify(body),
    });
  }
  const sized = (bytes: number) => ({
    ...requestBody("chatgpt"),
    instructions: "x".repeat(bytes),
  });

  it("serves a turn whose history is past one megabyte", async () => {
    const response = await post(completes, sized(2 * 1_024 * 1_024));
    expect(response.status).toBe(200);
    expect(await response.text()).toContain("event: response.completed");
  });

  it("answers a turn past the bound as a full context window", async () => {
    const run = vi.fn(completes.run);
    const response = await post({ run }, sized(5 * 1_024 * 1_024));
    expect(response.status).toBe(200);
    const stream = new SseReader(response);
    await expect(stream.until("response.failed")).resolves.toMatchObject({
      response: { error: { code: "context_length_exceeded" } },
    });
    expect(run).not.toHaveBeenCalled();
    expect(runtime!.diagnostics().lastRefusalCode).toBe(
      "FAROL_REQUEST_TOO_LARGE",
    );
  });

  it("reads a compaction past the bound of a turn", async () => {
    const response = await post(
      completes,
      sized(5 * 1_024 * 1_024),
      "responses/compact",
    );
    // No context owner is wired here, so reading it is all there is to see.
    expect(response.status).toBe(501);
  });

  it("says what to do when a history is past the compaction bound too", async () => {
    const response = await post(
      completes,
      sized(17 * 1_024 * 1_024),
      "responses/compact",
    );
    expect(response.status).toBe(422);
    await expect(response.json()).resolves.toEqual({
      error: {
        code: "FAROL_COMPACTION_HISTORY_TOO_LARGE",
        message: expect.stringContaining("Start a new thread."),
      },
    });
  });

  it("says that a message is too long rather than unsupported alone", async () => {
    const response = await post(completes, {
      ...requestBody("chatgpt"),
      input: "x".repeat(128 * 1_024 + 1),
    });
    expect(response.status).toBe(422);
    await expect(response.json()).resolves.toEqual({
      error: {
        code: "FAROL_INPUT_UNSUPPORTED",
        message: expect.stringContaining("131072 characters"),
      },
    });
  });

  it("streams visible status, commentary and answer as distinct ordered non-executable items", async () => {
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "chatgpt",
      token: "visible-output-test-token",
      owner: localOwner({ journal: memoryJournal() }),
      conversation: {
        run: async (_input, observer) => {
          await observer.onVisibleItem!({
            sequence: 1,
            id: "status-1",
            channel: "status",
            text: "Reading files",
          });
          await observer.onVisibleItem!({
            sequence: 2,
            id: "comment-1",
            channel: "commentary",
            text: "Found the test.",
          });
          await observer.onVisibleItem!({
            sequence: 3,
            id: "comment-2",
            channel: "commentary",
            text: "Checking the result.",
          });
          await observer.onVisibleItem!({
            sequence: 4,
            id: "answer-1",
            channel: "answer",
            text: "First paragraph.",
          });
          await gate;
          await observer.onVisibleItem!({
            sequence: 5,
            id: "answer-2",
            channel: "answer",
            text: "```go\nprintln(42)\n```",
          });
          return {
            state: "completed",
            code: null,
            outputText: "First paragraph.\n\n```go\nprintln(42)\n```",
            observedProvider: "chatgpt-web",
            observedModel: null,
            observedMode: null,
          };
        },
      },
    });
    const response = await fetch(`${runtime.baseUrl}/v1/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer visible-output-test-token",
        "content-type": "application/json",
      },
      body: JSON.stringify(requestBody("chatgpt")),
    });
    const stream = new SseReader(response);
    await expect(
      stream.until("response.reasoning_summary_text.delta"),
    ).resolves.toMatchObject({ delta: "Reading files" });
    await expect(
      stream.until("response.output_text.delta"),
    ).resolves.toMatchObject({ delta: "Found the test." });
    expect(
      stream.events.some((event) => event.type === "response.completed"),
    ).toBe(false);
    release();
    const completed = await stream.until("response.completed");
    expect(completed).toMatchObject({
      response: {
        output: [
          {
            type: "reasoning",
            summary: [{ type: "summary_text", text: "Reading files" }],
          },
          {
            type: "message",
            phase: "commentary",
            content: [
              {
                type: "output_text",
                text: "Found the test.\n\nChecking the result.",
              },
            ],
          },
          {
            type: "message",
            phase: "final_answer",
            content: [
              {
                type: "output_text",
                text: "First paragraph.\n\n```go\nprintln(42)\n```",
              },
            ],
          },
        ],
      },
    });
    const openings = stream.events.filter(
      (event) => event.type === "response.output_item.added",
    );
    const endings = stream.events.filter(
      (event) => event.type === "response.output_item.done",
    );
    expect(openings.map((event) => event.output_index)).toEqual([0, 1, 2]);
    expect(endings.map((event) => event.output_index)).toEqual([0, 1, 2]);
    expect(openings.map((event) => (event.item as { id: string }).id)).toEqual(
      endings.map((event) => (event.item as { id: string }).id),
    );
    expect(
      stream.events.some(
        (event) => event.type === "response.function_call_arguments.delta",
      ),
    ).toBe(false);
    expect(runtime.diagnostics().toolCalls).toBe(0);
  });

  it.each(["duplicate", "sequence", "mixed", "status-only"])(
    "refuses invalid visible output: %s",
    async (kind) => {
      runtime = await startCodexChatGptProvider({
        ready: () => true,
        model: "chatgpt",
        token: "visible-output-test-token",
        owner: localOwner({ journal: memoryJournal() }),
        conversation: {
          run: async (_input, observer) => {
            await observer.onVisibleItem!({
              sequence: 1,
              id: "one",
              channel: "status",
              text: "Working",
            });
            if (kind === "mixed") {
              await observer.onTextDelta({
                sequence: 2,
                delta: "Answer",
                text: "Answer",
                observedCharacters: 6,
              });
            } else if (kind !== "status-only") {
              await observer.onVisibleItem!({
                sequence: kind === "sequence" ? 3 : 2,
                id: kind === "duplicate" ? "one" : "two",
                channel: "answer",
                text: "Answer",
              });
            }
            return {
              state: "completed",
              code: null,
              outputText: "",
              observedProvider: "chatgpt-web",
              observedModel: null,
              observedMode: null,
            };
          },
        },
      });
      const response = await fetch(`${runtime.baseUrl}/v1/responses`, {
        method: "POST",
        headers: {
          authorization: "Bearer visible-output-test-token",
          "content-type": "application/json",
        },
        body: JSON.stringify(requestBody("chatgpt")),
      });
      const body = await response.text();
      expect(body).toContain("response.failed");
      expect(body).not.toContain('"type":"response.completed"');
      expect(runtime.diagnostics().toolCalls).toBe(0);
    },
  );

  it("HR-007 holds an initial request's thread until its first round is served, and releases it after a refusal", async () => {
    const holds: string[] = [];
    let released = 0;
    let releaseRun!: () => void;
    const running = new Promise<void>((resolve) => {
      releaseRun = resolve;
    });
    const conversation: CodexChatGptConversation = {
      run: async (_input, observer) => {
        await running;
        await observer.onTextDelta({
          sequence: 1,
          delta: "Held.",
          text: "Held.",
          observedCharacters: 5,
        });
        return {
          state: "completed" as const,
          code: null,
          outputText: "Held.",
          observedProvider: "chatgpt-web",
          observedModel: null,
          observedMode: null,
        };
      },
    };
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "legacy-route/mind",
      token: "route-b-test-token",
      conversation,
      owner: localOwner({
        journal: memoryJournal(),
        threads: Object.assign(new RouteBAdmission(), {
          hold: (threadId: string) => {
            holds.push(threadId);
            return () => {
              released += 1;
            };
          },
        }),
      }),
    });
    const post = (body: unknown) =>
      fetch(`${runtime!.baseUrl}/v1/responses`, {
        method: "POST",
        headers: {
          authorization: "Bearer route-b-test-token",
          "content-type": "application/json",
        },
        body: JSON.stringify(body),
      });

    const first = post(requestBody());
    await vi.waitFor(() => expect(holds).toEqual(["thread-route-b"]));
    expect(released).toBe(0);
    releaseRun();
    expect(await (await first).text()).toContain("response.completed");
    expect(released).toBe(1);

    // Refused before the hold: no hold, nothing to release.
    const wrongModel = await post(requestBody("legacy-route/other"));
    expect(wrongModel.status).toBe(422);
    expect(holds).toHaveLength(1);
    // Refused after the hold, before anything runs: released again.
    const replayed = await post(requestBody());
    expect(replayed.status).toBe(409);
    await expect(replayed.json()).resolves.toEqual({
      error: { code: "FAROL_TURN_ALREADY_SUBMITTED" },
    });
    expect(holds).toHaveLength(2);
    expect(released).toBe(2);
  });

  it("delivers observed text deltas before the terminal host response", async () => {
    let releaseCompletion!: () => void;
    const completionGate = new Promise<void>((resolve) => {
      releaseCompletion = resolve;
    });
    const conversation: CodexChatGptConversation = {
      run: vi.fn(async (input, observer) => {
        expect(input).toMatchObject({
          requestedModel: "legacy-route/mind",
          prompt: "Say hello",
          identity: {
            sessionId: "session-route-b",
            threadId: "thread-route-b",
            turnId: "turn-route-b",
            rootTurnId: "turn-route-b",
          },
          tools: [],
        });
        await observer.onTextDelta({
          sequence: 1,
          delta: "Hel",
          text: "Hel",
          observedCharacters: 3,
        });
        await observer.onTextDelta({
          sequence: 2,
          delta: "lo",
          text: "Hello",
          observedCharacters: 5,
        });
        await completionGate;
        return {
          state: "completed" as const,
          code: null,
          outputText: "Hello",
          observedProvider: "chatgpt-web",
          observedModel: "gpt-6-astra",
          observedMode: "high",
        };
      }),
    };
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "legacy-route/mind",
      token: "route-b-test-token",
      conversation,
      owner: localOwner({ journal: memoryJournal() }),
    });

    const response = await fetch(`${runtime.baseUrl}/v1/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer route-b-test-token",
        "content-type": "application/json",
      },
      body: JSON.stringify(requestBody()),
    });
    expect(response.status).toBe(200);
    expect(response.headers.get("content-type")).toContain("text/event-stream");
    const stream = new SseReader(response);

    await expect(stream.until("response.output_text.delta")).resolves.toEqual(
      expect.objectContaining({ delta: "Hel" }),
    );
    await expect(stream.until("response.output_text.delta")).resolves.toEqual(
      expect.objectContaining({ delta: "lo" }),
    );
    expect(
      stream.events.some((event) => event.type === "response.completed"),
    ).toBe(false);

    releaseCompletion();
    await expect(stream.until("response.completed")).resolves.toMatchObject({
      response: {
        model: "legacy-route/mind",
        status: "completed",
        output: [
          {
            type: "message",
            role: "assistant",
            content: [{ type: "output_text", text: "Hello" }],
          },
        ],
      },
    });
    expect(conversation.run).toHaveBeenCalledTimes(1);
  });

  it.each([false, true])(
    "queues display output across a real tool-response boundary (cancel=%s)",
    async (cancel) => {
      let toolResult = "";
      let displayDelivered = false;
      let runSettled = false;
      runtime = await startCodexChatGptProvider({
        ready: () => true,
        model: "legacy-route/mind",
        token: "route-b-test-token",
        owner: localOwner({ journal: memoryJournal() }),
        conversation: {
          run: async (_input, observer) => {
            try {
              await observer.onVisibleItem!({
                sequence: 1,
                id: "commentary",
                channel: "commentary",
                text: "Starting one tool.",
              });
              const pendingTool = observer.onToolCall({
                name: "exec_command",
                arguments: { cmd: "printf FIXTURE" },
              });
              // A browser may observe progress while the separate MCP caller
              // waits for Codex. That display must not interleave the tool's
              // terminal frame, disappear, or initiate another execution.
              const pendingDisplay = observer.onVisibleItem!({
                sequence: 2,
                id: "progress",
                channel: "status",
                text: "Tool is running",
              });
              const [output] = await Promise.all([pendingTool, pendingDisplay]);
              toolResult = output;
              displayDelivered = true;
              await observer.onVisibleItem!({
                sequence: 3,
                id: "answer",
                channel: "answer",
                text: "Tool complete.",
              });
              return {
                state: "completed",
                code: null,
                outputText: "Tool complete.",
                observedProvider: "chatgpt-web",
                observedModel: null,
                observedMode: null,
              };
            } finally {
              runSettled = true;
            }
          },
        },
      });
      const post = (body: unknown) =>
        fetch(`${runtime!.baseUrl}/v1/responses`, {
          method: "POST",
          headers: {
            authorization: "Bearer route-b-test-token",
            "content-type": "application/json",
          },
          body: JSON.stringify(body),
        });
      const body = toolRequestBody();
      const initial = new SseReader(await post(body));
      const completed = await initial.until("response.completed");
      const output = (
        completed.response as { output: Record<string, unknown>[] }
      ).output;
      expect(output.map((item) => item.type)).toEqual([
        "message",
        "function_call",
      ]);
      const call = output[1]!;
      expect(displayDelivered).toBe(false);
      expect(toolResult).toBe("");
      expect(
        initial.events.some(
          (event) => event.type === "response.reasoning_summary_text.delta",
        ),
      ).toBe(false);
      if (cancel) {
        await runtime.close();
        await vi.waitFor(() => expect(runSettled).toBe(true));
        expect(displayDelivered).toBe(false);
        expect(toolResult).toBe("");
        return;
      }
      const continuation = new SseReader(
        await post({
          ...body,
          tools: [],
          input: [
            call,
            {
              type: "function_call_output",
              call_id: call.call_id,
              output: "FIXTURE",
            },
          ],
        }),
      );
      await expect(
        continuation.until("response.reasoning_summary_text.delta"),
      ).resolves.toMatchObject({ delta: "Tool is running" });
      await expect(
        continuation.until("response.completed"),
      ).resolves.toMatchObject({
        response: {
          output: [
            { type: "reasoning" },
            {
              type: "message",
              phase: "final_answer",
              content: [{ type: "output_text", text: "Tool complete." }],
            },
          ],
        },
      });
      expect(displayDelivered).toBe(true);
      expect(toolResult).toBe("FIXTURE");
      expect(runSettled).toBe(true);
      expect(runtime.diagnostics().toolCalls).toBe(1);
    },
  );

  it("round-trips one exact native tool call before resuming the same conversation", async () => {
    let observedToolOutput = "";
    const prepareTurn = vi.fn().mockResolvedValue({
      ok: true as const,
      value: { trustedContext: null },
    });
    const conversation: CodexChatGptConversation = {
      run: vi.fn(async (_input, observer) => {
        observedToolOutput = await observer.onToolCall({
          name: "exec_command",
          arguments: { cmd: "printf FAROL_NATIVE_TOOL_OK" },
        });
        await observer.onTextDelta({
          sequence: 1,
          delta: "Tool result retained.",
          text: "Tool result retained.",
          observedCharacters: 21,
        });
        return {
          state: "completed" as const,
          code: null,
          outputText: "Tool result retained.",
          observedProvider: "chatgpt-web",
          observedModel: "gpt-6-astra",
          observedMode: "high",
        };
      }),
    };
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "legacy-route/mind",
      token: "route-b-test-token",
      conversation,
      owner: localOwner({ journal: memoryJournal() }),
      compaction: { compact: vi.fn(), prepareTurn },
    });

    const initialBody = toolRequestBody();
    const initial = await fetch(`${runtime.baseUrl}/v1/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer route-b-test-token",
        "content-type": "application/json",
      },
      body: JSON.stringify(initialBody),
    });
    const initialStream = new SseReader(initial);
    const toolTerminal = await initialStream.until("response.completed");
    const toolCall = (
      toolTerminal.response as { output: Readonly<Record<string, unknown>>[] }
    ).output[0];
    expect(toolCall).toMatchObject({
      type: "function_call",
      name: "exec_command",
      arguments: JSON.stringify({ cmd: "printf FAROL_NATIVE_TOOL_OK" }),
      call_id: expect.stringMatching(/^farol_call_[a-f0-9]{32}$/u),
    });
    expect(observedToolOutput).toBe("");

    const continuationBody = {
      ...initialBody,
      tools: [],
      input: [
        toolCall,
        {
          type: "function_call_output",
          call_id: toolCall?.call_id,
          output: "FAROL_NATIVE_TOOL_OK",
        },
      ],
      previous_response_id: null,
    };
    const foreign = await fetch(`${runtime.baseUrl}/v1/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer route-b-test-token",
        "content-type": "application/json",
      },
      body: JSON.stringify({
        ...continuationBody,
        client_metadata: {
          ...continuationBody.client_metadata,
          turn_id: "turn-route-foreign",
          root_turn_id: "turn-route-foreign",
        },
      }),
    });
    expect(foreign.status).toBe(409);
    await expect(foreign.json()).resolves.toEqual({
      error: { code: "FAROL_CONTINUATION_FOREIGN" },
    });

    const changedCall = await fetch(`${runtime.baseUrl}/v1/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer route-b-test-token",
        "content-type": "application/json",
      },
      body: JSON.stringify({
        ...continuationBody,
        input: continuationBody.input.map((item) =>
          item === toolCall
            ? { ...toolCall, arguments: JSON.stringify({ cmd: "changed" }) }
            : item,
        ),
      }),
    });
    expect(changedCall.status).toBe(409);
    await expect(changedCall.json()).resolves.toEqual({
      error: { code: "FAROL_CONTINUATION_INVALID" },
    });
    expect(runtime.diagnostics()).toMatchObject({
      lastRefusalCode: "FAROL_CONTINUATION_CALL_INVALID",
    });
    expect(observedToolOutput).toBe("");
    expect(conversation.run).toHaveBeenCalledTimes(1);

    const continuation = await fetch(`${runtime.baseUrl}/v1/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer route-b-test-token",
        "content-type": "application/json",
      },
      body: JSON.stringify(continuationBody),
    });
    const continuationStream = new SseReader(continuation);
    await expect(
      continuationStream.until("response.output_text.delta"),
    ).resolves.toMatchObject({ delta: "Tool result retained." });
    await expect(
      continuationStream.until("response.completed"),
    ).resolves.toMatchObject({
      response: {
        status: "completed",
        output: [
          expect.objectContaining({
            type: "message",
            content: [{ type: "output_text", text: "Tool result retained." }],
          }),
        ],
      },
    });
    expect(observedToolOutput).toBe("FAROL_NATIVE_TOOL_OK");
    expect(conversation.run).toHaveBeenCalledTimes(1);
    expect(runtime.diagnostics()).toMatchObject({ responseRequests: 4 });

    const duplicate = await fetch(`${runtime.baseUrl}/v1/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer route-b-test-token",
        "content-type": "application/json",
      },
      body: JSON.stringify(continuationBody),
    });
    expect(duplicate.status).toBe(409);
    await expect(duplicate.json()).resolves.toEqual({
      error: { code: "FAROL_CONTINUATION_NOT_FOUND" },
    });
    expect(conversation.run).toHaveBeenCalledTimes(1);
    expect(runtime.diagnostics()).toMatchObject({
      responseRequests: 5,
      activeTurns: 0,
      toolCalls: 1,
    });
    expect(prepareTurn).toHaveBeenCalledTimes(1);
  });

  it.each(["visible", "text"] as const)(
    "does not certify %s output when its adapter swallowed a stream error",
    async (mode) => {
      const conversation: CodexChatGptConversation = {
        run: async (_input, observer) => {
          if (mode === "visible") {
            await observer.onVisibleItem!({
              sequence: 1,
              id: "a",
              channel: "answer",
              text: "A",
            });
            await Promise.resolve()
              .then(() =>
                observer.onVisibleItem!({
                  sequence: 1,
                  id: "a",
                  channel: "answer",
                  text: "changed",
                }),
              )
              .catch(() => undefined);
          } else {
            await observer.onTextDelta({
              sequence: 1,
              delta: "A",
              text: "A",
              observedCharacters: 1,
            });
            await Promise.resolve()
              .then(() =>
                observer.onTextDelta({
                  sequence: 1,
                  delta: "changed",
                  text: "changed",
                  observedCharacters: 7,
                }),
              )
              .catch(() => undefined);
          }
          return {
            state: "completed",
            code: null,
            outputText: "A",
            observedProvider: "chatgpt-web",
            observedModel: null,
            observedMode: null,
          };
        },
      };
      runtime = await startCodexChatGptProvider({
        ready: () => true,
        model: "legacy-route/mind",
        token: "route-b-test-token",
        conversation,
        owner: localOwner({ journal: memoryJournal() }),
      });
      const response = await fetch(`${runtime.baseUrl}/v1/responses`, {
        method: "POST",
        headers: {
          authorization: "Bearer route-b-test-token",
          "content-type": "application/json",
        },
        body: JSON.stringify(requestBody()),
      });
      const result = await response.text();
      expect(result).toContain("response.failed");
      expect(result).toContain("FAROL_PROVIDER_STREAM_INVALID");
      expect(result).not.toContain("response.completed");
      expect(runtime.diagnostics().activeTurns).toBe(0);
    },
  );

  it.each(["completed", "failed_before_submit"] as const)(
    "does not acknowledge context or release replay protection for an inconsistent %s result",
    async (state) => {
      const delivered = vi.fn();
      const turns = memoryJournal();
      const release = vi.spyOn(turns, "release");
      const conversation: CodexChatGptConversation = {
        run: vi.fn(async (_input, observer) => {
          await observer.onTextDelta({
            sequence: 1,
            delta: "A",
            text: "A",
            observedCharacters: 1,
          });
          return {
            state,
            code: null,
            outputText: "B",
            observedProvider: "chatgpt-web",
            observedModel: null,
            observedMode: null,
          };
        }),
      };
      runtime = await startCodexChatGptProvider({
        ready: () => true,
        model: "legacy-route/mind",
        token: "route-b-test-token",
        conversation,
        owner: localOwner({ journal: turns }),
        compaction: {
          compact: vi.fn(),
          prepareTurn: vi.fn().mockResolvedValue({
            ok: true,
            value: { trustedContext: "Validated checkpoint", delivered },
          }),
        },
      });
      const post = () =>
        fetch(`${runtime!.baseUrl}/v1/responses`, {
          method: "POST",
          headers: {
            authorization: "Bearer route-b-test-token",
            "content-type": "application/json",
          },
          body: JSON.stringify(requestBody()),
        });
      const result = await (await post()).text();
      expect(result).toContain("FAROL_PROVIDER_RESULT_INVALID");
      expect(result).not.toContain("response.completed");
      expect(delivered).not.toHaveBeenCalled();
      expect(release).not.toHaveBeenCalled();
      expect((await post()).status).toBe(409);
      expect(conversation.run).toHaveBeenCalledTimes(1);
    },
  );

  it("does not acknowledge a checkpoint when the source finishes after provider cancellation", async () => {
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const delivered = vi.fn();
    let sourceReturned = false;
    const conversation: CodexChatGptConversation = {
      run: async (_input, observer) => {
        await observer.onTextDelta({
          sequence: 1,
          delta: "A",
          text: "A",
          observedCharacters: 1,
        });
        await gate;
        sourceReturned = true;
        return {
          state: "completed",
          code: null,
          outputText: "A",
          observedProvider: "chatgpt-web",
          observedModel: null,
          observedMode: null,
        };
      },
    };
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "legacy-route/mind",
      token: "route-b-test-token",
      conversation,
      owner: localOwner({ journal: memoryJournal() }),
      compaction: {
        compact: vi.fn(),
        prepareTurn: vi.fn().mockResolvedValue({
          ok: true,
          value: { trustedContext: "Validated checkpoint", delivered },
        }),
      },
    });
    const response = await fetch(`${runtime.baseUrl}/v1/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer route-b-test-token",
        "content-type": "application/json",
      },
      body: JSON.stringify(requestBody()),
    });
    try {
      await new SseReader(response).until("response.output_text.delta");
      await runtime.close();
    } finally {
      release();
    }
    await vi.waitFor(() => expect(sourceReturned).toBe(true));
    await new Promise<void>((resolve) => setImmediate(resolve));
    expect(delivered).not.toHaveBeenCalled();
    expect(runtime.diagnostics().activeTurns).toBe(0);
  });

  it("routes unary and streamed host compaction through the summary-only adapter", async () => {
    const conversation: CodexChatGptConversation = { run: vi.fn() };
    const compact = vi
      .fn()
      .mockResolvedValueOnce({
        ok: true,
        value: {
          variant: "unary_replacement_history" as const,
          response: {
            output: [
              {
                type: "message",
                role: "user",
                content: [
                  { type: "input_text", text: "Validated compact context" },
                ],
              },
            ],
          },
        },
      })
      .mockResolvedValueOnce({
        ok: true,
        value: {
          variant: "streamed_compaction_item" as const,
          item: {
            id: "cmp_fixture",
            type: "compaction" as const,
            encrypted_content: "farol-checkpoint-v1:fixture",
          },
        },
      })
      .mockResolvedValueOnce({
        ok: true,
        value: {
          variant: "streamed_compaction_item" as const,
          item: {
            id: "cmp_fixture_native",
            type: "compaction" as const,
            encrypted_content: "farol-checkpoint-v1:fixture-native",
          },
        },
      })
      .mockResolvedValueOnce({
        ok: false,
        error: { code: "HOST_COMPACTION_TRIGGER_MISSING" },
      });
    const options = {
      model: "legacy-route/mind",
      token: "route-b-test-token",
      conversation,
      compaction: { compact },
      owner: localOwner({ journal: memoryJournal() }),
      ready: () => true,
    };
    runtime = await startCodexChatGptProvider(options);

    const unaryBody = {
      model: "legacy-route/mind",
      input: compactionHistory(),
    };
    const unary = await fetch(`${runtime.baseUrl}/v1/responses/compact`, {
      method: "POST",
      headers: {
        authorization: "Bearer route-b-test-token",
        "content-type": "application/json",
        "x-codex-turn-metadata": compactionMetadata(),
      },
      body: JSON.stringify(unaryBody),
    });
    expect(unary.status).toBe(200);
    await expect(unary.json()).resolves.toEqual({
      output: [
        {
          type: "message",
          role: "user",
          content: [{ type: "input_text", text: "Validated compact context" }],
        },
      ],
    });

    const streamedBody = {
      model: "legacy-route/mind",
      stream: true,
      input: [...compactionHistory(), { type: "compaction_trigger" }],
    };
    const streamed = await fetch(`${runtime.baseUrl}/v1/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer route-b-test-token",
        "content-type": "application/json",
        "x-codex-turn-metadata": compactionMetadata(),
      },
      body: JSON.stringify(streamedBody),
    });
    expect(streamed.status).toBe(200);
    const stream = new SseReader(streamed);
    await expect(stream.until("response.output_item.done")).resolves.toEqual({
      type: "response.output_item.done",
      output_index: 0,
      item: {
        id: "cmp_fixture",
        type: "compaction",
        encrypted_content: "farol-checkpoint-v1:fixture",
      },
    });
    await expect(stream.until("response.completed")).resolves.toMatchObject({
      response: {
        model: "legacy-route/mind",
        status: "completed",
        output: [
          {
            id: "cmp_fixture",
            type: "compaction",
            encrypted_content: "farol-checkpoint-v1:fixture",
          },
        ],
      },
    });

    const installedMetadata = JSON.stringify({
      thread_id: "thread-route-b",
      turn_id: "turn-compact-installed",
      compaction: {
        implementation: "responses_compaction_v2",
        phase: "standalone_turn",
        reason: "user_requested",
        strategy: "memento",
        trigger: "manual",
      },
      request_kind: "compaction",
    });
    const installedBody = {
      model: "legacy-route/mind",
      stream: true,
      input: [...compactionHistory(), { type: "compaction_trigger" }],
      tools: [],
      client_metadata: {
        session_id: "session-route-b",
        thread_id: "thread-route-b",
        turn_id: "turn-compact-installed",
        "x-codex-turn-metadata": installedMetadata,
      },
    };
    const installed = await fetch(`${runtime.baseUrl}/v1/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer route-b-test-token",
        "content-type": "application/json",
      },
      body: JSON.stringify(installedBody),
    });
    expect(installed.status).toBe(200);
    const installedStream = new SseReader(installed);
    await expect(
      installedStream.until("response.output_item.done"),
    ).resolves.toMatchObject({
      item: {
        id: "cmp_fixture_native",
        type: "compaction",
        encrypted_content: "farol-checkpoint-v1:fixture-native",
      },
    });

    const unsupportedMetadata = JSON.stringify({
      thread_id: "thread-route-b",
      turn_id: "turn-compact-unsupported",
      compaction: {
        implementation: "responses_compaction_v2",
        phase: "standalone_turn",
        reason: "user_requested",
        strategy: "memento",
        trigger: "automatic",
      },
      request_kind: "compaction",
    });
    const unsupportedBody = {
      ...installedBody,
      client_metadata: {
        ...installedBody.client_metadata,
        turn_id: "turn-compact-unsupported",
        "x-codex-turn-metadata": unsupportedMetadata,
      },
    };
    const unsupported = await fetch(`${runtime.baseUrl}/v1/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer route-b-test-token",
        "content-type": "application/json",
      },
      body: JSON.stringify(unsupportedBody),
    });
    expect(unsupported.status).toBe(422);
    await expect(unsupported.json()).resolves.toEqual({
      error: { code: "HOST_COMPACTION_TRIGGER_MISSING" },
    });

    expect(compact).toHaveBeenNthCalledWith(1, {
      endpoint: "responses_compact",
      body: unaryBody,
      metadataHeader: compactionMetadata(),
      parsed: expect.any(Function),
    });
    expect(compact).toHaveBeenNthCalledWith(2, {
      endpoint: "responses",
      body: streamedBody,
      metadataHeader: compactionMetadata(),
      parsed: expect.any(Function),
    });
    expect(compact).toHaveBeenNthCalledWith(3, {
      endpoint: "responses",
      body: installedBody,
      metadataHeader: undefined,
      parsed: expect.any(Function),
    });
    expect(compact).toHaveBeenNthCalledWith(4, {
      endpoint: "responses",
      body: unsupportedBody,
      metadataHeader: undefined,
      parsed: expect.any(Function),
    });
    expect(conversation.run).not.toHaveBeenCalled();
  });

  it("EV-05 runs one logical initial request once across completion, lost delivery and restart", async () => {
    const journalRoot = await fs.mkdtemp(
      path.join(os.tmpdir(), "farol-provider-turns-"),
    );
    try {
      let hold: Promise<void> | null = null;
      const run = vi.fn<CodexChatGptConversation["run"]>(
        async (_input, observer) => {
          await observer.onTextDelta({
            sequence: 1,
            delta: "Hello",
            text: "Hello",
            observedCharacters: 5,
          });
          if (hold) await hold;
          return {
            state: "completed",
            code: null,
            outputText: "Hello",
            observedProvider: "chatgpt-web",
            observedModel: "gpt-6-astra",
            observedMode: "high",
          };
        },
      );
      const start = () =>
        startCodexChatGptProvider({
          ready: () => true,
          model: "legacy-route/mind",
          token: "route-b-test-token",
          conversation: { run },
          owner: localOwner({
            journal: fileJournal(journalRoot),
          }),
        });
      const post = (body: unknown, signal?: AbortSignal) =>
        fetch(`${runtime?.baseUrl}/v1/responses`, {
          method: "POST",
          headers: {
            authorization: "Bearer route-b-test-token",
            "content-type": "application/json",
          },
          body: JSON.stringify(body),
          ...(signal ? { signal } : {}),
        });
      const withTurn = (turnId: string, text = "Say hello") => ({
        ...requestBody(),
        input: [
          {
            type: "message",
            role: "user",
            content: [{ type: "input_text", text }],
          },
        ],
        client_metadata: {
          ...requestBody().client_metadata,
          turn_id: turnId,
          root_turn_id: turnId,
        },
      });
      const alreadySubmitted = {
        error: { code: "FAROL_TURN_ALREADY_SUBMITTED" },
      };
      runtime = await start();

      // Completed, then the host repeats the same initial request.
      const completed = new SseReader(await post(withTurn("turn-complete")));
      await completed.until("response.completed");
      const repeated = await post(withTurn("turn-complete"));
      expect(repeated.status).toBe(409);
      await expect(repeated.json()).resolves.toEqual(alreadySubmitted);
      expect(run).toHaveBeenCalledTimes(1);

      // The host loses the stream while ChatGPT is still answering.
      let release!: () => void;
      hold = new Promise<void>((resolve) => {
        release = resolve;
      });
      const controller = new AbortController();
      const lost = new SseReader(
        await post(withTurn("turn-lost"), controller.signal),
      );
      await lost.until("response.output_text.delta");
      controller.abort();
      // While the original run is still answering it owns the identity.
      const duringRun = await post(withTurn("turn-lost"));
      expect(duringRun.status).toBe(409);
      release();
      hold = null;
      await vi.waitFor(() =>
        expect(runtime?.diagnostics().activeTurns).toBe(0),
      );
      const afterLoss = await post(withTurn("turn-lost"));
      expect(afterLoss.status).toBe(409);
      await expect(afterLoss.json()).resolves.toEqual(alreadySubmitted);
      expect(run).toHaveBeenCalledTimes(2);

      // A restarted provider still knows both requests.
      await runtime.close();
      runtime = await start();
      for (const turnId of ["turn-complete", "turn-lost"]) {
        const afterRestart = await post(withTurn(turnId));
        expect(afterRestart.status).toBe(409);
        await expect(afterRestart.json()).resolves.toEqual(alreadySubmitted);
      }
      expect(run).toHaveBeenCalledTimes(2);

      // The same identity carrying another request is a conflict, not a run.
      const changed = await post(withTurn("turn-complete", "Say goodbye"));
      expect(changed.status).toBe(409);
      await expect(changed.json()).resolves.toEqual({
        error: { code: "FAROL_TURN_INTENT_CONFLICT" },
      });
      expect(run).toHaveBeenCalledTimes(2);

      // A deliberately new request with the same text still runs.
      const fresh = new SseReader(await post(withTurn("turn-fresh")));
      await fresh.until("response.completed");
      expect(run).toHaveBeenCalledTimes(3);

      // The journal keeps digests, never the request text.
      for (const entry of await fs.readdir(journalRoot)) {
        const stored = await fs.readFile(path.join(journalRoot, entry), "utf8");
        expect(stored).not.toContain("hello");
        expect(stored).not.toContain("turn-");
      }
    } finally {
      await fs.rm(journalRoot, { recursive: true, force: true });
    }
  });

  // KNOWN: the eight-turn limit is read before the durable admission is
  // awaited and counted after it, so requests that arrive while records are
  // being written all pass it.
  it("counts a turn only after its admission, so slow admissions pass the limit of eight", async () => {
    const waiting: (() => void)[] = [];
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "chatgpt",
      token: "admission-test-token",
      owner: localOwner({
        journal: {
          admit: () =>
            new Promise((admitted) => {
              waiting.push(() => admitted("admitted"));
            }),
          release: async () => undefined,
        },
      }),
      conversation: { run: () => new Promise(() => undefined) },
    });
    const responses = Array.from({ length: 10 }, (_, index) =>
      fetch(`${runtime!.baseUrl}/v1/responses`, {
        method: "POST",
        headers: {
          authorization: "Bearer admission-test-token",
          "content-type": "application/json",
        },
        body: JSON.stringify({
          ...requestBody("chatgpt"),
          client_metadata: {
            session_id: "session-limit",
            thread_id: `thread-${index}`,
            turn_id: `turn-${index}`,
            root_turn_id: `turn-${index}`,
          },
        }),
      }),
    );
    await vi.waitFor(() => expect(waiting).toHaveLength(10));
    for (const admit of waiting) admit();

    expect((await Promise.all(responses)).map(({ status }) => status)).toEqual(
      Array<number>(10).fill(200),
    );
    expect(runtime.diagnostics().activeTurns).toBe(10);
  });

  const refusedRun: CodexChatGptConversation = {
    run: async () => ({
      state: "failed_before_submit",
      code: "CHATGPT_SUBMIT_UNAVAILABLE",
      outputText: "",
      observedProvider: null,
      observedModel: null,
      observedMode: null,
    }),
  };
  const postTurn = (provider: CodexChatGptProviderRuntime, body: unknown) =>
    fetch(`${provider.baseUrl}/v1/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer route-b-test-token",
        "content-type": "application/json",
      },
      body: JSON.stringify(body),
    });

  it("releases the record and starts no run for a host that left before its response opened", async () => {
    const release = vi.fn(async () => undefined);
    const run = vi.fn(refusedRun.run);
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "legacy-route/mind",
      token: "route-b-test-token",
      conversation: { run },
      owner: localOwner({
        journal: { admit: async () => "admitted", release },
      }),
    });
    vi.spyOn(ServerResponse.prototype, "writeHead").mockImplementationOnce(
      function (this: ServerResponse) {
        this.destroy();
        return this;
      },
    );
    await expect(postTurn(runtime, requestBody())).rejects.toThrow();
    await vi.waitFor(() => expect(release).toHaveBeenCalledTimes(1));
    expect(run).not.toHaveBeenCalled();
    expect(runtime.diagnostics().activeTurns).toBe(0);
  });

  it("removes the record before the host hears that nothing was submitted", async () => {
    let finish!: () => void;
    const released = new Promise<void>((resolve) => {
      finish = resolve;
    });
    const release = vi.fn(() => released);
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "legacy-route/mind",
      token: "route-b-test-token",
      conversation: refusedRun,
      owner: localOwner({
        journal: { admit: async () => "admitted", release },
      }),
    });
    let heard = false;
    const body = postTurn(runtime, requestBody())
      .then((response) => response.text())
      .then((text) => {
        heard = true;
        return text;
      });
    await vi.waitFor(() => expect(release).toHaveBeenCalledTimes(1));
    for (let trip = 0; trip < 3; trip += 1) {
      await (
        await fetch(`${runtime.baseUrl}/v1/models`, {
          headers: { authorization: "Bearer route-b-test-token" },
        })
      ).text();
    }
    expect(heard).toBe(false);
    finish();
    expect(await body).toContain("CHATGPT_SUBMIT_UNAVAILABLE");
  });

  it("tells the host the refusal when the record cannot be removed, and keeps refusing the repeat", async () => {
    const admitted = memoryJournal();
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "legacy-route/mind",
      token: "route-b-test-token",
      conversation: refusedRun,
      owner: localOwner({
        journal: {
          admit: admitted.admit,
          release: async () => {
            throw new Error("DISK_FAILED");
          },
        },
      }),
    });
    const first = await (await postTurn(runtime, requestBody())).text();
    expect(first).toContain("CHATGPT_SUBMIT_UNAVAILABLE");
    const repeat = await postTurn(runtime, requestBody());
    expect(repeat.status).toBe(409);
    await expect(repeat.json()).resolves.toEqual({
      error: { code: "FAROL_TURN_ALREADY_SUBMITTED" },
    });
  });

  it("refuses a second tool call with the state code before looking at what it asks", async () => {
    let second: Promise<unknown> | null = null;
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "legacy-route/mind",
      token: "route-b-test-token",
      owner: localOwner({ journal: memoryJournal() }),
      conversation: {
        run: async (_input, observer) => {
          const first = observer.onToolCall({
            name: "exec_command",
            arguments: { cmd: "one" },
          });
          second = observer
            .onToolCall({ name: "no_such_tool", arguments: {} })
            .then(
              () => "issued",
              (error: Error) => error.message,
            );
          await first.catch(() => undefined);
          return await new Promise(() => undefined);
        },
      },
    });
    const response = await postTurn(runtime, toolRequestBody());
    expect(await response.text()).toContain("function_call");
    await expect(second).resolves.toBe("FAROL_TOOL_CALL_STATE_INVALID");
    expect(runtime.diagnostics().toolCalls).toBe(1);
  });

  it("refuses unauthenticated and unsupported-model requests before dispatch", async () => {
    const conversation: CodexChatGptConversation = {
      run: vi.fn(),
    };
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "legacy-route/mind",
      token: "route-b-test-token",
      conversation,
      owner: localOwner({ journal: memoryJournal() }),
    });

    const unauthenticated = await fetch(`${runtime.baseUrl}/v1/responses`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(requestBody()),
    });
    expect(unauthenticated.status).toBe(401);

    const unsupported = await fetch(`${runtime.baseUrl}/v1/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer route-b-test-token",
        "content-type": "application/json",
      },
      body: JSON.stringify(requestBody("legacy-route/unknown")),
    });
    expect(unsupported.status).toBe(422);
    await expect(unsupported.json()).resolves.toEqual({
      error: { code: "FAROL_MODEL_UNAVAILABLE" },
    });
    expect(conversation.run).not.toHaveBeenCalled();
  });

  it("rejects compound IDs and unregistered pins on the canonical HTTP route before dispatch", async () => {
    const conversation: CodexChatGptConversation = { run: vi.fn() };
    const admit = vi.fn(async () => "admitted" as const);
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "chatgpt",
      token: "route-b-test-token",
      conversation,
      owner: localOwner({ journal: { admit, release: async () => undefined } }),
    });
    for (const model of [
      "farol/chatgpt",
      "legacy-route/chatgpt",
      "legacy-route/mind",
      "legacy-route/drive",
      "chatgpt-gpt-5.5",
      "deepseek",
    ]) {
      const response = await fetch(`${runtime.baseUrl}/v1/responses`, {
        method: "POST",
        headers: {
          authorization: "Bearer route-b-test-token",
          "content-type": "application/json",
        },
        body: JSON.stringify(requestBody(model)),
      });
      expect(response.status).toBe(422);
      await expect(response.json()).resolves.toEqual({
        error: { code: "FAROL_MODEL_UNAVAILABLE" },
      });
    }
    expect(conversation.run).not.toHaveBeenCalled();
    expect(admit).not.toHaveBeenCalled();
  });

  it("publishes only the provider-local ChatGPT model in the local catalogue", async () => {
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "chatgpt",
      token: "route-b-test-token",
      conversation: { run: vi.fn() },
      owner: localOwner({ journal: memoryJournal() }),
    });

    const response = await fetch(`${runtime.baseUrl}/v1/models`, {
      headers: { authorization: "Bearer route-b-test-token" },
    });
    expect(response.status).toBe(200);
    await expect(response.json()).resolves.toEqual({
      object: "list",
      data: [
        expect.objectContaining({
          id: "chatgpt",
          object: "model",
          owned_by: "farol",
          slug: "chatgpt",
          display_name: "ChatGPT",
          shell_type: "unified_exec",
          supported_reasoning_levels: [
            expect.objectContaining({ effort: "low" }),
          ],
          default_reasoning_level: "low",
          supported_in_api: true,
        }),
      ],
    });
  });
});

// The request's identity and intent are the provider's to compute; what Go
// keeps for them is stated by the fixture its records are held to.
describe("provider turn identity as the shared record vectors state it", () => {
  it.each(records.vectors)("asks for one record: $name", async (vector) => {
    const admit = vi.fn(async () => "admitted" as const);
    const provider = await startCodexChatGptProvider({
      ready: () => true,
      model: "chatgpt",
      token: "record-vector-test-token",
      owner: localOwner({ journal: { admit, release: async () => undefined } }),
      conversation: {
        run: async (_input, observer) => {
          await observer.onTextDelta({
            sequence: 1,
            delta: "ok",
            text: "ok",
            observedCharacters: 2,
          });
          return {
            state: "completed",
            code: null,
            outputText: "ok",
            observedProvider: "chatgpt-web",
            observedModel: null,
            observedMode: null,
          };
        },
      },
    });
    try {
      const response = await fetch(`${provider.baseUrl}/v1/responses`, {
        method: "POST",
        headers: {
          authorization: "Bearer record-vector-test-token",
          "content-type": "application/json",
        },
        body: JSON.stringify(vector.request),
      });
      expect(await response.text()).toContain("response.completed");
    } finally {
      await provider.close();
    }
    const sha256 = (value: string) =>
      createHash("sha256").update(value).digest("hex");
    expect(turnKey(vector.identity)).toBe(vector.key);
    expect(turnTag(vector.identity)).toBe(vector.turnTag);
    expect(
      canonicalJson({
        model: vector.request.model,
        input: vector.request.input,
        tools: vector.request.tools,
      }),
    ).toBe(vector.intent);
    expect(sha256(vector.intent)).toBe(vector.intentSha256);
    expect(`${sha256(vector.key)}.json`).toBe(vector.file);
    expect(admit).toHaveBeenCalledExactlyOnceWith(
      vector.key,
      vector.intentSha256,
    );
  });
});
