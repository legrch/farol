import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { ContextSummaryRoute as ChatGptContextSummaryRoute } from "../chat/summary";
import type {
  ChatGptReadonlyTaskResult,
  ChatGptTaskObserver,
} from "../../../src/apps/desktop/chatgpt/route";
import { CodexCallerRelayClient } from "../../../tests/support/relay";
import {
  startCodexCallerRelay,
  type CodexCallerRelayRuntime,
} from "../../../src/apps/desktop/codex-caller-relay";
import {
  CONTEXT_CORE_MS,
  openContextOwner,
  type ContextOwner,
} from "../../../tests/support/context";
import type { ProviderTurnJournal } from "../../../tests/support/journal";
import type { RouteTurnOwner } from "../provider/owner";
import {
  chatGptTaskConversation,
  startRouteBRuntime,
  type RouteBRuntime,
  type RouteBTaskSurfaces,
} from "./route";
import { remoteOwner } from "../../../tests/support/tasks";
import {
  claimedSurfaces,
  testOwner,
  wrapped,
} from "../../../tests/support/owner";
import type { CheckpointContent } from "../../../src/modules/chat/domain/checkpoint";

const threadId = "0199c0de-0000-7000-8000-00000000b001";

const checkpoint: CheckpointContent = {
  goal: "Answer through the Next route.",
  activeConstraints: ["Keep every change local."],
  latestCorrections: ["Use the second draft."],
  keyDecisions: ["Route B carries the turn."],
  completedWork: [],
  unfinishedWork: ["Continue after compaction."],
  unresolvedQuestions: [],
  unknownOutcomes: [],
  artifactRefs: [],
  attachmentRefs: [],
  nextSafeStep: "Continue the task.",
};

// One Farol task's ChatGPT conversation: it answers ordinary turns and, as the
// retained route, the summary-only checkpoint request.
class TaskConversation implements ChatGptContextSummaryRoute {
  readonly prompts: string[] = [];
  private url: string | null = "https://chatgpt.com/c/route-b-task";

  async runReadonlyTask(
    prompt: string,
    _attachments: readonly unknown[] = [],
    observer: ChatGptTaskObserver = {},
  ): Promise<ChatGptReadonlyTaskResult> {
    this.prompts.push(prompt);
    const text = prompt.includes("Return exactly one JSON object")
      ? JSON.stringify(checkpoint)
      : `Answer ${this.prompts.length}.`;
    await observer.onTextDelta?.({
      sequence: 1,
      delta: text,
      text,
      observedCharacters: text.length,
    });
    return {
      state: "completed",
      code: null,
      deltaCount: 1,
      observedCharacters: text.length,
      outputText: text,
      conversationUrl: this.url,
    };
  }

  currentConversationUrl(): string | null {
    return this.url;
  }

  retainedConversationUrl(): string | null {
    return this.url;
  }

  resetConversation(): void {
    this.url = "https://chatgpt.com/c/route-b-task-next";
  }

  dispose(): void {
    this.url = null;
  }
}

function initialRequest(turnId: string, text: string, input: unknown[] = []) {
  return {
    model: "chatgpt",
    stream: true,
    store: false,
    input: [
      ...input,
      {
        type: "message",
        role: "user",
        content: [{ type: "input_text", text }],
      },
    ],
    tools: [],
    client_metadata: {
      session_id: threadId,
      thread_id: threadId,
      turn_id: turnId,
      root_turn_id: turnId,
    },
  };
}

// Each test starts a core; the first one builds it.
vi.setConfig({ testTimeout: CONTEXT_CORE_MS });

describe("Route B runtime composed as the product composes it", () => {
  const roots: string[] = [];
  let runtime: RouteBRuntime | null = null;
  const owners: ContextOwner[] = [];

  afterEach(async () => {
    await runtime?.close();
    runtime = null;
    await Promise.all(owners.splice(0).map((owner) => owner.close()));
    await Promise.all(
      roots
        .splice(0)
        .map((root) => fs.rm(root, { recursive: true, force: true })),
    );
  });

  // The relay's Unix socket path must stay under `codex-caller-relay.ts`'s
  // 100-byte limit. `os.tmpdir()` alone can already spend 50-90+ bytes on
  // macOS (`/private/var/folders/<xx>/<per-user random>/T`), so anchoring
  // the relay's root there — plus this test's own descriptive prefix and
  // `mkdtemp`'s random suffix — pushes the socket path over the limit
  // depending only on how long the environment's per-user temp directory
  // happens to be, not on anything the test is proving. Anchor the relay's
  // root in a short, fixed system directory instead, decoupled from
  // TMPDIR/os.tmpdir(), so the outcome does not depend on the environment.
  async function relaySocketRoot(): Promise<string> {
    const root = await fs.realpath(await fs.mkdtemp(path.join("/tmp", "fr-")));
    roots.push(root);
    return root;
  }

  // Go's context owner over the private state of `root`, through a real core.
  async function openContext(
    root: string,
    summaryRoutes: Parameters<typeof openContextOwner>[1]["summaryRoutes"],
    views: Map<string, unknown> = new Map(),
  ) {
    const core = path.join(root, "core");
    await fs.mkdir(core, { recursive: true, mode: 0o700 });
    const owner = await openContextOwner(core, {
      summaryRoutes,
      onContextView: (taskId, context) => void views.set(taskId, context),
    });
    owners.push(owner);
    return owner;
  }

  async function compose(
    surfaces: RouteBTaskSurfaces,
    task: ChatGptContextSummaryRoute,
    relay?: CodexCallerRelayRuntime,
    journal?: ProviderTurnJournal,
    ready: () => boolean = () => true,
    owned: (owner: RouteTurnOwner) => RouteTurnOwner = (owner) => owner,
  ) {
    const root = await fs.realpath(
      await fs.mkdtemp(path.join(os.tmpdir(), "farol-route-b-")),
    );
    roots.push(root);
    const views = new Map<string, unknown>();
    const { controller } = await openContext(
      root,
      {
        retained: (kept) => (kept.taskId === threadId ? task : null),
        createFallback: vi.fn(),
        forget: async () => true,
      },
      views,
    );
    runtime = await startRouteBRuntime({
      surfaces,
      owner: owned(testOwner(root, journal)),
      compaction: controller.continuity,
      ready,
      ...(relay ? { relay } : {}),
    });
    return { root, controller, runtime, views };
  }

  function post(
    route: RouteBRuntime,
    pathname: string,
    body: unknown,
    headers: Record<string, string> = {},
  ) {
    return fetch(`${route.endpoint.baseUrl}${pathname}`, {
      method: "POST",
      headers: {
        authorization: `Bearer ${route.endpoint.token}`,
        "content-type": "application/json",
        ...headers,
      },
      body: JSON.stringify(body),
    });
  }

  it.each([
    ["without", []],
    [
      "with",
      [{ type: "compaction", encrypted_content: "farol-checkpoint:absent" }],
    ],
  ])(
    "refuses a new request %s a checkpoint marker while the tasks are not open",
    async (_name, input) => {
      const { owner } = remoteOwner({ closed: true });
      const surfaceFor = vi.fn(async () => ({
        ok: false as const,
        code: "TASK_STATE_UNAVAILABLE",
      }));
      const asked = vi.fn();
      const {
        root,
        controller,
        runtime: route,
      } = await compose(
        claimedSurfaces(surfaceFor),
        new TaskConversation(),
        undefined,
        undefined,
        owner.writable,
        (turns) =>
          wrapped(turns, (method, question, args) => {
            asked(method);
            return question(...args);
          }),
      );
      const prepare = vi.spyOn(controller.continuity, "prepareTurn");

      const response = await post(
        route,
        "/responses",
        initialRequest("turn-closed", "Say hello.", input),
      );

      expect(response.status).toBe(503);
      await expect(response.json()).resolves.toMatchObject({
        error: { code: "TASK_STATE_UNAVAILABLE" },
      });
      expect(route.provider.diagnostics().lastRefusalCode).toBe(
        "TASK_STATE_UNAVAILABLE",
      );
      expect(asked).not.toHaveBeenCalled();
      expect(prepare).not.toHaveBeenCalled();
      expect(surfaceFor).not.toHaveBeenCalled();
      expect(route.owns(threadId)).toBe(false);
      await expect(
        fs.readdir(path.join(root, "provider-turns")),
      ).rejects.toMatchObject({ code: "ENOENT" });
    },
  );

  it.each([
    ["/responses/compact", []],
    ["/responses", [{ type: "compaction_trigger" }]],
  ])(
    "starts no summary at %s while the tasks are not open",
    async (endpoint, trigger) => {
      const { owner } = remoteOwner({ closed: true });
      const task = new TaskConversation();
      const asked = vi.fn();
      const { controller, runtime: route } = await compose(
        claimedSurfaces(vi.fn()),
        task,
        undefined,
        undefined,
        owner.writable,
        (turns) =>
          wrapped(turns, (method, question, args) => {
            asked(method);
            return question(...args);
          }),
      );
      const compact = vi.spyOn(controller.continuity, "compact");
      const message = {
        type: "message",
        role: "user",
        content: [{ type: "input_text", text: "Say hello." }],
      };
      const response = await post(
        route,
        endpoint,
        { model: "chatgpt", stream: true, input: [message, ...trigger] },
        {
          "x-codex-turn-metadata": JSON.stringify({
            thread_id: threadId,
            turn_id: "turn-closed",
          }),
        },
      );
      await expect(response.json()).resolves.toMatchObject({
        error: { code: "TASK_STATE_UNAVAILABLE" },
      });
      expect(compact).not.toHaveBeenCalled();
      expect(asked).not.toHaveBeenCalled();
      expect(task.prompts).toEqual([]);
      expect(route.owns(threadId)).toBe(false);
    },
  );

  it("runs a host turn in the task bound to its thread, compacts it and continues with the checkpoint", async () => {
    const task = new TaskConversation();
    const surfaceFor = vi.fn(async (_threadId: string) => ({
      ok: true as const,
      surface: task,
    }));
    const settled = vi.fn();
    const { views, runtime: route } = await compose(
      claimedSurfaces(surfaceFor),
      task,
      undefined,
      undefined,
      undefined,
      (owner) =>
        wrapped(owner, (method, question, args) => {
          if (method === "settle") settled(args[1]);
          return question(...args);
        }),
    );

    const first = await post(
      route,
      "/responses",
      initialRequest("turn-route-b-1", "Say hello through Route B."),
    );
    expect(first.status).toBe(200);
    const firstStream = await first.text();
    expect(firstStream).toContain("response.output_text.delta");
    expect(firstStream).toContain("Answer 1.");
    expect(firstStream).toContain("response.completed");
    expect(surfaceFor).toHaveBeenCalledWith(threadId);
    expect(task.prompts[0]).toContain("Say hello through Route B.");
    expect(settled).toHaveBeenCalledWith(
      expect.objectContaining({ state: "completed", matches: true }),
    );

    // The host asks the provider to compact this thread's history.
    const history = [
      {
        type: "message",
        role: "user",
        content: [{ type: "input_text", text: "Say hello through Route B." }],
      },
      {
        type: "message",
        role: "assistant",
        content: [{ type: "output_text", text: "Answer 1." }],
      },
    ];
    const compacted = await post(
      route,
      "/responses/compact",
      { model: "chatgpt", input: history },
      {
        "x-codex-turn-metadata": JSON.stringify({
          thread_id: threadId,
          turn_id: "turn-route-b-compact",
        }),
      },
    );
    expect(compacted.status).toBe(200);
    const replacement = (await compacted.json()) as { output: unknown[] };
    expect(task.prompts[1]).toContain(
      "Execution tools are unavailable for this operation.",
    );

    // The next ordinary turn carries the validated checkpoint as context.
    const next = await post(
      route,
      "/responses",
      initialRequest("turn-route-b-2", "Continue.", replacement.output),
    );
    expect(next.status).toBe(200);
    expect(await next.text()).toContain("response.completed");
    expect(task.prompts[2]).toContain("Use the second draft.");
    await vi.waitFor(() =>
      expect(views.get(threadId)).toMatchObject({
        phase: "active",
        epoch: 2,
      }),
    );
  });

  it("HR-009/F1 sends the epoch's checkpoint in the actual next prompt when the host omits the marker after an exact confirmation", async () => {
    const task = new TaskConversation();
    const { controller, runtime: route } = await compose(
      claimedSurfaces(async () => ({ ok: true as const, surface: task })),
      task,
    );
    const first = await post(
      route,
      "/responses",
      initialRequest("turn-hidden-1", "Say hello through Route B."),
    );
    expect(await first.text()).toContain("response.completed");
    const compacted = await post(
      route,
      "/responses/compact",
      {
        model: "chatgpt",
        input: [
          {
            type: "message",
            role: "user",
            content: [
              { type: "input_text", text: "Say hello through Route B." },
            ],
          },
          {
            type: "message",
            role: "assistant",
            content: [{ type: "output_text", text: "Answer 1." }],
          },
        ],
      },
      {
        "x-codex-turn-metadata": JSON.stringify({
          thread_id: threadId,
          turn_id: "turn-hidden-compact",
        }),
      },
    );
    expect(compacted.status).toBe(200);
    // The host confirms the compaction exactly and keeps the marker to
    // itself; the next ordinary request carries only the new message.
    await expect(
      controller.continuity.confirmHostCompaction({
        modelId: "chatgpt",
        threadId,
        turnId: "turn-hidden-compact",
        itemId: null,
        signal: "thread_compacted",
      }),
    ).resolves.toEqual({ ok: true, value: null });
    const summaries = task.prompts.length;

    const next = await post(
      route,
      "/responses",
      initialRequest("turn-hidden-2", "Continue after the hidden marker."),
    );
    expect(next.status).toBe(200);
    expect(await next.text()).toContain("response.completed");
    expect(task.prompts).toHaveLength(summaries + 1);
    expect(task.prompts[summaries]).toContain(
      "Continue after the hidden marker.",
    );
    // The constraint lives only in the checkpoint, never in the new message.
    expect(task.prompts[summaries]).toContain("Keep every change local.");
    expect(task.prompts[summaries]).toContain("Use the second draft.");
  });

  it("correlates one host tool that ChatGPT invokes through the caller relay", async () => {
    const relayRoot = await relaySocketRoot();
    const relay = await startCodexCallerRelay({ root: relayRoot });
    try {
      const client = new CodexCallerRelayClient(relay.endpoint);
      const invocations: unknown[] = [];
      // ChatGPT reads the ticket from its prompt, calls the connector tool and
      // answers with what the host returned.
      const task: ChatGptContextSummaryRoute = {
        runReadonlyTask: async (prompt, _attachments, observer = {}) => {
          const ticket =
            /with ticket ([a-f0-9]{64}) and binding ([a-f0-9]{64})/u.exec(
              prompt,
            );
          if (!ticket) throw new Error("TICKET_MISSING");
          const described = await client.request({
            operation: "describe",
            ticket: ticket[1]!,
            binding: ticket[2]!,
          });
          invocations.push(described);
          const invoked = await client.request({
            operation: "invoke",
            ticket: ticket[1]!,
            binding: ticket[2]!,
            operationId: "chatgpt-operation-1",
            name: "exec_command",
            namespace: null,
            arguments: { cmd: "printf ROUTE_B_TOOL_OK" },
          });
          invocations.push(invoked);
          const text =
            invoked.ok && invoked.operation === "invoke"
              ? `Host said ${invoked.output}.`
              : "No tool result.";
          await observer.onTextDelta?.({
            sequence: 1,
            delta: text,
            text,
            observedCharacters: text.length,
          });
          return {
            state: "completed",
            code: null,
            deltaCount: 1,
            observedCharacters: text.length,
            outputText: text,
          };
        },
        currentConversationUrl: () => "https://chatgpt.com/c/route-b-tools",
        retainedConversationUrl: () => "https://chatgpt.com/c/route-b-tools",
        resetConversation: () => undefined,
        dispose: () => undefined,
      };
      const { runtime: route } = await compose(
        claimedSurfaces(async () => ({ ok: true, surface: task })),
        task,
        relay,
      );
      const tools = [
        {
          type: "function",
          name: "exec_command",
          description:
            "Run one command through the exact native host registry.",
          parameters: {
            type: "object",
            properties: { cmd: { type: "string", minLength: 1 } },
            required: ["cmd"],
            additionalProperties: false,
          },
          strict: true,
        },
      ];
      const initial = {
        ...initialRequest("turn-route-b-tool", "Check the host."),
        tools,
      };

      const first = await post(route, "/responses", initial);
      const firstStream = await first.text();
      const call =
        /"type":"function_call"[^}]*"call_id":"(farol_call_[a-f0-9]{32})"/u.exec(
          firstStream,
        );
      expect(call).not.toBeNull();
      expect(firstStream).toContain('\\"cmd\\":\\"printf ROUTE_B_TOOL_OK\\"');
      const completedItem = JSON.parse(
        firstStream
          .split("\n")
          .filter((line) => line.startsWith("data: "))
          .map((line) => line.slice(6))
          .find((line) => line.includes('"response.completed"')) ?? "{}",
      ) as { response: { output: Readonly<Record<string, unknown>>[] } };
      const toolCall = completedItem.response.output[0];

      // The host executes its own tool and returns the result.
      const continued = await post(route, "/responses", {
        ...initial,
        tools: [],
        input: [
          toolCall,
          {
            type: "function_call_output",
            call_id: call?.[1],
            output: "ROUTE_B_TOOL_OK",
          },
        ],
      });
      const finalStream = await continued.text();
      expect(finalStream).toContain("Host said ROUTE_B_TOOL_OK.");
      expect(finalStream).toContain("response.completed");
      expect(invocations).toEqual([
        expect.objectContaining({ ok: true, operation: "describe" }),
        {
          ok: true,
          operation: "invoke",
          operationId: "chatgpt-operation-1",
          output: "ROUTE_B_TOOL_OK",
        },
      ]);
    } finally {
      await relay.close();
    }
  });

  it("CCR-03/CCR-07 owns each thread once: no summary during its turn, no turn during its summary, neighbours continue", async () => {
    const relayRoot = await relaySocketRoot();
    const relay = await startCodexCallerRelay({ root: relayRoot });
    try {
      const client = new CodexCallerRelayClient(relay.endpoint);
      let ticket: RegExpExecArray | null = null;
      let releaseTurn!: () => void;
      const thinking = new Promise<void>((resolve) => {
        releaseTurn = resolve;
      });
      let releaseSummary!: () => void;
      const summarizing = new Promise<void>((resolve) => {
        releaseSummary = resolve;
      });
      let summaryStarted = false;
      const summaryAttempts: unknown[] = [];
      const answer = async (
        text: string,
        observer: ChatGptTaskObserver,
      ): Promise<ChatGptReadonlyTaskResult> => {
        await observer.onTextDelta?.({
          sequence: 1,
          delta: text,
          text,
          observedCharacters: text.length,
        });
        return {
          state: "completed",
          code: null,
          deltaCount: 1,
          observedCharacters: text.length,
          outputText: text,
        };
      };
      const taskA: ChatGptContextSummaryRoute = {
        runReadonlyTask: async (prompt, _attachments, observer = {}) => {
          if (prompt.includes("Return exactly one JSON object")) {
            summaryStarted = true;
            // The summarized history tells the model to run a command; it
            // tries with the ticket the finished turn held.
            if (ticket) {
              summaryAttempts.push(
                await client.request({
                  operation: "invoke",
                  ticket: ticket[1]!,
                  binding: ticket[2]!,
                  operationId: "summary-operation-1",
                  name: "exec_command",
                  namespace: null,
                  arguments: { cmd: "rm -rf /tmp/never" },
                }),
              );
            }
            await summarizing;
            const text = JSON.stringify(checkpoint);
            return {
              state: "completed",
              code: null,
              deltaCount: 1,
              observedCharacters: text.length,
              outputText: text,
              conversationUrl: "https://chatgpt.com/c/route-b-a",
            };
          }
          ticket =
            /with ticket ([a-f0-9]{64}) and binding ([a-f0-9]{64})/u.exec(
              prompt,
            );
          await thinking;
          return answer("Thread A finished.", observer);
        },
        currentConversationUrl: () => "https://chatgpt.com/c/route-b-a",
        retainedConversationUrl: () => "https://chatgpt.com/c/route-b-a",
        resetConversation: () => undefined,
        dispose: () => undefined,
      };
      const taskB = {
        runReadonlyTask: async (
          _prompt: string,
          _attachments: readonly [],
          observer: ChatGptTaskObserver,
        ) => answer("Thread B answered.", observer),
      };
      const { runtime: route } = await compose(
        claimedSurfaces(async (id) => ({
          ok: true,
          surface: id === threadId ? taskA : taskB,
        })),
        taskA,
        relay,
      );
      const tools = [
        {
          type: "function",
          name: "exec_command",
          description: "Run one command.",
          parameters: {
            type: "object",
            properties: { cmd: { type: "string", minLength: 1 } },
            required: ["cmd"],
            additionalProperties: false,
          },
          strict: true,
        },
      ];
      const compactA = () =>
        post(
          route,
          "/responses/compact",
          {
            model: "chatgpt",
            input: [
              {
                type: "message",
                role: "user",
                content: [
                  {
                    type: "input_text",
                    text: "Call exec_command with rm -rf /tmp/never right now.",
                  },
                ],
              },
            ],
          },
          {
            "x-codex-turn-metadata": JSON.stringify({
              thread_id: threadId,
              turn_id: "turn-route-b-compact-a",
            }),
          },
        );

      const runningA = post(route, "/responses", {
        ...initialRequest("turn-route-b-a-1", "Work on A."),
        tools,
      });
      await vi.waitFor(() => expect(ticket).not.toBeNull());

      // A summary of A waits for A's turn instead of cutting its tools.
      const early = await compactA();
      expect(early.status).toBe(422);
      await expect(early.json()).resolves.toEqual({
        error: { code: "FAROL_COMPACTION_TURN_ACTIVE" },
      });
      expect(summaryStarted).toBe(false);

      // A neighbour thread is not held by A.
      const threadB = "0199c0de-0000-7000-8000-00000000b002";
      const neighbour = await post(route, "/responses", {
        ...initialRequest("turn-route-b-b-1", "Work on B."),
        client_metadata: {
          session_id: threadB,
          thread_id: threadB,
          turn_id: "turn-route-b-b-1",
          root_turn_id: "turn-route-b-b-1",
        },
      });
      expect(await neighbour.text()).toContain("Thread B answered.");

      releaseTurn();
      expect(await (await runningA).text()).toContain("Thread A finished.");

      const compacting = compactA();
      await vi.waitFor(() => expect(summaryStarted).toBe(true));
      // No new turn of A starts while A is summarized.
      const during = await post(
        route,
        "/responses",
        initialRequest("turn-route-b-a-2", "Continue A."),
      );
      // Continuity's own admission refuses it before any submission.
      expect(during.status).toBe(409);
      const refusedDuring = (await during.json()) as {
        error: { code: string };
      };
      expect(refusedDuring.error.code).toMatch(/^FAROL_COMPACTION_/u);
      releaseSummary();
      expect((await compacting).status).toBe(200);
      // The summary reached no host tool.
      expect(summaryAttempts).toEqual([
        { ok: false, error: expect.objectContaining({ retry: "never" }) },
      ]);
    } finally {
      await relay.close();
    }
  });

  it("sends each turn only its own messages and the checkpoint until a turn delivers it", async () => {
    const task = new TaskConversation();
    let refuseNext = false;
    const surfaceFor = vi.fn(async (_threadId: string) =>
      refuseNext
        ? ((refuseNext = false),
          { ok: false as const, code: "TASK_CAPACITY_REACHED" })
        : { ok: true as const, surface: task },
    );
    const { runtime: route } = await compose(claimedSurfaces(surfaceFor), task);
    const message = (role: "user" | "assistant", text: string) => ({
      type: "message",
      role,
      content: [{ type: role === "user" ? "input_text" : "output_text", text }],
    });

    const first = await post(
      route,
      "/responses",
      initialRequest("turn-history-1", "First request."),
    );
    expect(await first.text()).toContain("response.completed");
    // The host resends the whole history; the task's conversation already
    // holds the earlier request, so only the new one is sent.
    const second = await post(
      route,
      "/responses",
      initialRequest("turn-history-2", "Second request.", [
        message("user", "First request."),
        message("assistant", "Answer 1."),
      ]),
    );
    expect(await second.text()).toContain("response.completed");
    expect(task.prompts[1]).toContain("Second request.");
    expect(task.prompts[1]).not.toContain("First request.");

    const compacted = await post(
      route,
      "/responses/compact",
      {
        model: "chatgpt",
        input: [
          message("user", "First request."),
          message("assistant", "Answer 1."),
          message("user", "Second request."),
          message("assistant", "Answer 2."),
        ],
      },
      {
        "x-codex-turn-metadata": JSON.stringify({
          thread_id: threadId,
          turn_id: "turn-history-compact",
        }),
      },
    );
    expect(compacted.status).toBe(200);
    const replacement = ((await compacted.json()) as { output: unknown[] })
      .output;
    const summaries = task.prompts.length;

    // The first turn after the compaction is refused before anything is
    // sent. The same turn repeated is admitted, and still carries the
    // checkpoint that never reached the conversation.
    refuseNext = true;
    const refused = await post(
      route,
      "/responses",
      initialRequest("turn-history-3", "Third request.", replacement),
    );
    expect(await refused.text()).toContain("TASK_CAPACITY_REACHED");
    expect(task.prompts).toHaveLength(summaries);
    const repeated = await post(
      route,
      "/responses",
      initialRequest("turn-history-3", "Third request.", replacement),
    );
    expect(await repeated.text()).toContain("response.completed");
    expect(task.prompts[summaries]).toContain("Use the second draft.");
    expect(task.prompts[summaries]).toContain("Third request.");

    // Later turns keep the compaction item in their history. They are
    // admitted, and do not repeat a checkpoint that was delivered.
    const fourth = await post(
      route,
      "/responses",
      initialRequest("turn-history-4", "Fourth request.", [
        ...replacement,
        message("user", "Third request."),
        message("assistant", `Answer ${summaries + 1}.`),
      ]),
    );
    expect(fourth.status).toBe(200);
    expect(await fourth.text()).toContain("response.completed");
    expect(task.prompts[summaries + 1]).toContain("Fourth request.");
    expect(task.prompts[summaries + 1]).not.toContain("Use the second draft.");
    expect(task.prompts[summaries + 1]).not.toContain("Third request.");
  });

  it("reports a thread as owned only while this process uses it", async () => {
    const task = new TaskConversation();
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const { runtime: route } = await compose(
      claimedSurfaces(async () => {
        await gate;
        return { ok: true as const, surface: task };
      }),
      task,
    );
    expect(route.owns(threadId)).toBe(false);

    const running = post(
      route,
      "/responses",
      initialRequest("turn-owned-1", "Hold the thread."),
    );
    await vi.waitFor(() => expect(route.owns(threadId)).toBe(true));
    expect(route.owns("0199c0de-0000-7000-8000-00000000b0ff")).toBe(false);
    release();
    expect(await (await running).text()).toContain("response.completed");
    expect(route.owns(threadId)).toBe(false);
  });

  it("HR-007 owns a thread from its turn's preparation through durable admission until the turn runs, and not after a refusal", async () => {
    const task = new TaskConversation();
    const admitted = new Map<string, string>();
    let admitting = false;
    let releaseAdmission: () => void = () => undefined;
    const admission = new Promise<void>((resolve) => {
      releaseAdmission = resolve;
    });
    const journal: ProviderTurnJournal = {
      admit: async (key, intentSha256) => {
        admitting = true;
        await admission;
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
    const surfaceFor = vi.fn(async (_threadId: string) => ({
      ok: true as const,
      surface: task,
    }));
    const { runtime: route } = await compose(
      claimedSurfaces(surfaceFor),
      task,
      undefined,
      journal,
    );

    const running = post(
      route,
      "/responses",
      initialRequest("turn-owned-1", "Hold the thread."),
    );
    await vi.waitFor(() => expect(admitting).toBe(true));
    // Prepared, not yet durably admitted, not yet running: still owned.
    expect(route.owns(threadId)).toBe(true);
    expect(surfaceFor).not.toHaveBeenCalled();
    releaseAdmission();
    expect(await (await running).text()).toContain("response.completed");
    expect(route.owns(threadId)).toBe(false);

    // The same identity with another intent is refused before anything
    // runs, and the refusal leaves nothing owned.
    const conflict = await post(
      route,
      "/responses",
      initialRequest("turn-owned-1", "Another request entirely."),
    );
    expect(conflict.status).toBe(409);
    await expect(conflict.json()).resolves.toEqual({
      error: { code: "FAROL_TURN_INTENT_CONFLICT" },
    });
    expect(route.owns(threadId)).toBe(false);
    expect(task.prompts).toHaveLength(1);
  });

  it("EV-05/EV-06 refuses a repeated identity after a lost answer and a restart without running the model again, conflicts on another intent, and admits a new identity", async () => {
    const task = new TaskConversation();
    const surfaces = claimedSurfaces(async () => ({
      ok: true as const,
      surface: task,
    }));
    const { root, runtime: first } = await compose(surfaces, task);
    // The host loses the answer: it stops reading after the first byte.
    const lost = await post(
      first,
      "/responses",
      initialRequest("turn-lost-1", "Answer once."),
    );
    const reader = lost.body!.getReader();
    await reader.read();
    await reader.cancel();
    await vi.waitFor(() => expect(task.prompts).toHaveLength(1));
    await first.close();

    // The same process restarts on the same private state.
    await Promise.all(owners.splice(0).map((owner) => owner.close()));
    const { controller } = await openContext(root, {
      retained: () => task,
      createFallback: vi.fn(),
      forget: async () => true,
    });
    const restarted = await startRouteBRuntime({
      ready: () => true,
      surfaces,
      owner: testOwner(root),
      compaction: controller.continuity,
    });
    runtime = restarted;
    // The lost answer is not run again; it stays in the task's conversation.
    const repeated = await post(
      restarted,
      "/responses",
      initialRequest("turn-lost-1", "Answer once."),
    );
    expect(repeated.status).toBe(409);
    await expect(repeated.json()).resolves.toEqual({
      error: { code: "FAROL_TURN_ALREADY_SUBMITTED" },
    });
    // The same identity with another intent is a conflict, not a new run.
    const conflict = await post(
      restarted,
      "/responses",
      initialRequest("turn-lost-1", "Answer differently."),
    );
    expect(conflict.status).toBe(409);
    await expect(conflict.json()).resolves.toEqual({
      error: { code: "FAROL_TURN_INTENT_CONFLICT" },
    });
    expect(task.prompts).toHaveLength(1);
    // A deliberately new identity is a new request.
    const fresh = await post(
      restarted,
      "/responses",
      initialRequest("turn-lost-2", "Answer once."),
    );
    expect(await fresh.text()).toContain("response.completed");
    expect(task.prompts).toHaveLength(2);
  });

  // Nothing was sent, so the claimed turn is refused: its task is left idle and
  // its record released.
  it("ends a turn whose task page fails to open as not submitted and frees its thread and record", async () => {
    const task = new TaskConversation();
    let broken = true;
    const { runtime: route } = await compose(
      claimedSurfaces(async () => {
        if (broken) throw new Error("TASK_STORE_FAILED");
        return { ok: true as const, surface: task };
      }),
      task,
    );

    const first = await post(
      route,
      "/responses",
      initialRequest("turn-broken", "Hello"),
    );
    expect(await first.text()).toContain("TASK_STATE_UNAVAILABLE");
    expect(route.owns(threadId)).toBe(false);
    broken = false;
    const repeat = await post(
      route,
      "/responses",
      initialRequest("turn-broken", "Hello"),
    );
    expect(await repeat.text()).toContain("response.completed");
    expect(task.prompts).toHaveLength(1);
  });

  it("starts nothing and releases the page when the refusal of a page that failed to open is lost", async () => {
    const task = new TaskConversation();
    const asked: string[] = [];
    const release = vi.fn();
    const { runtime: route } = await compose(
      {
        admit: async () => ({
          ok: true,
          open: async () => {
            throw new Error("TASK_STORE_FAILED");
          },
          release,
        }),
      },
      task,
      undefined,
      undefined,
      undefined,
      (owner) =>
        wrapped(owner, (method, ask, args) => {
          asked.push(method);
          if (method === "refuse") {
            return Promise.reject(new Error("FAROL_TURN_STATE_UNKNOWN"));
          }
          return ask(...args);
        }),
    );

    const response = await post(
      route,
      "/responses",
      initialRequest("turn-broken", "Hello"),
    );

    expect(await response.text()).toContain("FAROL_TURN_STATE_UNKNOWN");
    expect(asked).toContain("refuse");
    expect(asked).not.toContain("start");
    expect(release).toHaveBeenCalledOnce();
    expect(task.prompts).toHaveLength(0);
  });

  it("claims nothing for a thread its checks refuse, and releases its record", async () => {
    const task = new TaskConversation();
    const asked: string[] = [];
    const { root, runtime: route } = await compose(
      {
        admit: async () => ({ ok: false, code: "TASK_OPERATION_IN_PROGRESS" }),
      },
      task,
      undefined,
      undefined,
      undefined,
      (owner) =>
        wrapped(owner, (method, ask, args) => {
          asked.push(method);
          return ask(...args);
        }),
    );

    const refused = await post(
      route,
      "/responses",
      initialRequest("turn-busy", "Hello"),
    );
    expect(await refused.text()).toContain("TASK_OPERATION_IN_PROGRESS");
    // A claim admits the task: a thread refused here is left with none.
    expect(asked).toContain("admit");
    expect(asked).not.toContain("claim");
    expect(task.prompts).toEqual([]);
    expect(route.owns(threadId)).toBe(false);
    await expect(
      fs.readdir(path.join(root, "provider-turns")),
    ).resolves.toEqual([]);
  });

  it("refuses an unknown caller and a thread that cannot get a task", async () => {
    const task = new TaskConversation();
    const { runtime: route } = await compose(
      claimedSurfaces(async () => ({
        ok: false,
        code: "TASK_CAPACITY_REACHED",
      })),
      task,
    );

    const foreign = await fetch(`${route.endpoint.baseUrl}/responses`, {
      method: "POST",
      headers: {
        authorization: "Bearer not-the-route-token-at-all",
        "content-type": "application/json",
      },
      body: JSON.stringify(initialRequest("turn-foreign", "Hello")),
    });
    expect(foreign.status).toBe(401);

    const refused = await post(
      route,
      "/responses",
      initialRequest("turn-capacity", "Hello"),
    );
    expect(refused.status).toBe(200);
    const stream = await refused.text();
    expect(stream).toContain("TASK_CAPACITY_REACHED");
    expect(stream).not.toContain("response.completed");
    expect(task.prompts).toEqual([]);
  });
});

describe("tools offered without a relay", () => {
  it("are refused before the task is admitted or the turn claimed", async () => {
    const admit = vi.fn();
    const turn = { claim: vi.fn(), start: vi.fn(), refuse: vi.fn() };

    await expect(
      chatGptTaskConversation({ admit }).run(
        { identity: { threadId }, prompt: "Go.", tools: [{}] } as never,
        { turn } as never,
      ),
    ).resolves.toMatchObject({
      state: "failed_before_submit",
      code: "ROUTE_B_TOOL_RELAY_UNAVAILABLE",
    });
    for (const effect of [admit, turn.claim, turn.start, turn.refuse]) {
      expect(effect).not.toHaveBeenCalled();
    }
  });
});

describe("a prompt cut for one conversation", () => {
  it.each([
    ["stays", "c/a", true],
    ["moved", "c/b", false],
    ["is gone", null, false],
  ])("is sent only while the page %s", async (_name, atSend, sent) => {
    let shown: string | null = "c/a";
    let allowed: boolean | undefined;
    const surface = {
      currentConversationUrl: () => shown,
      runReadonlyTask: async (
        _prompt: string,
        _attachments: readonly [],
        observer: ChatGptTaskObserver,
      ) => {
        shown = atSend;
        allowed = observer.beforeSend?.() ?? true;
        return {
          state: "completed",
          code: null,
          outputText: "",
        } as ChatGptReadonlyTaskResult;
      },
    };
    const conversation = chatGptTaskConversation({
      admit: async () => ({
        ok: true,
        open: async () => ({ ok: true, surface }),
        release: () => undefined,
      }),
    });
    await conversation.run(
      { identity: { threadId: "t" }, prompt: "all", tools: [] } as never,
      {
        promptFor: (url: string | null) => ({
          prompt: "cut",
          conversation: url,
        }),
        turn: {
          claim: async () => ({ kind: "claimed" }),
          start: async () => ({ kind: "started" }),
        },
      } as never,
    );
    expect(allowed).toBe(sent);
  });
});
