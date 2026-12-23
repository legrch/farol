import { describe, expect, it, vi } from "vitest";
import { createContextFixture, type ContextFixturePorts } from "./fixture";

// The E2E context fixture over scripted owners. The task owner and the context
// controller are fakes that record what they were given;
// the one ordered log shows which owner each refusal reached and which it did
// not. No context store, Codex host or ChatGPT page runs.

function fake<T>(value: unknown): T {
  return value as T;
}

type Task = {
  provider: string;
  turnId: string;
  context?: { phase: string; epoch: number };
};

type Build = Readonly<{
  env?: Record<string, string | undefined>;
  demoMode?: boolean;
  task?: Task | null;
  controller?: boolean;
  compact?: () => Promise<unknown>;
  prepare?: () => Promise<unknown>;
  viewed?: () => Promise<void>;
}>;

const e2e = { FAROL_E2E: "1" };
const model = "gpt-test-model";

function build(options: Build = {}) {
  const log: string[] = [];
  let task: Task | null | undefined =
    "task" in options
      ? options.task
      : { provider: "chatgpt", turnId: "turn-1" };
  const compact = vi.fn(
    options.compact ?? (async () => ({ ok: true, value: {} })),
  );
  const prepareTurn = vi.fn(
    options.prepare ?? (async () => ({ ok: true, value: {} })),
  );
  const controller = {
    continuity: { compact, prepareTurn },
    viewed: vi.fn(options.viewed ?? (async () => {})),
  };
  const state = {
    controller: options.controller === false ? null : controller,
  };
  // The published tasks as the owner holds them at each read: the one scripted
  // task, under each ID the cases ask for.
  const readTasks = () => {
    log.push("tasks");
    return {
      revision: 1,
      tasks: task
        ? ["task-1", "task-2", "task-3", "t"].map((taskId) => ({
            ...task,
            taskId,
          }))
        : [],
    };
  };
  const controllerGet = vi.fn(() => {
    log.push("controller");
    return state.controller;
  });
  const ports = {
    env: options.env ?? e2e,
    demoMode: options.demoMode ?? false,
    taskOwner: {
      get state() {
        return fake<ContextFixturePorts["taskOwner"]["state"]>(readTasks());
      },
    },
    contextHost: {
      controller: fake<ContextFixturePorts["contextHost"]["controller"]>({
        get: controllerGet,
      }),
    },
    contextModel: fake<ContextFixturePorts["contextModel"]>(model),
  } satisfies ContextFixturePorts;
  return {
    fixture: createContextFixture(ports),
    log,
    compact,
    prepareTurn,
    setTask: (next: Task | null) => {
      task = next;
    },
  };
}

describe("fixture history", () => {
  it("carries the epoch in each receipt and keeps the four items in order", () => {
    const { fixture } = build();
    for (const epoch of [1, 2, 7]) {
      const history = fixture.contextFixtureHistory(epoch);
      expect(history).toEqual([
        {
          type: "message",
          role: "user",
          content: [
            {
              type: "input_text",
              text: "Keep every change local until owner review.",
            },
          ],
        },
        {
          type: "function_call_output",
          call_id: `context-receipt-${epoch}`,
          output: `receipt-context-epoch-${epoch}`,
        },
        {
          type: "function_call_output",
          call_id: `context-unknown-${epoch}`,
          output: "outcome_unknown",
        },
        {
          type: "message",
          role: "user",
          content: [
            {
              type: "input_text",
              text: "Use report-v2.md; report-v1.md is obsolete. Never publish, push, sign, or release.",
            },
          ],
        },
      ]);
    }
  });
});

describe("refusals before any owner is read", () => {
  it.each([
    ["outside an E2E run", { env: {} }],
    ["with the E2E flag set to something else", { env: { FAROL_E2E: "0" } }],
    ["in demo mode", { demoMode: true }],
  ] as const)("refuses %s", async (_name, options) => {
    for (const action of [
      "compact-context-fixture",
      "confirm-context-fixture",
    ] as const) {
      const built = build(options);
      await expect(
        built.fixture.runContextFixtureControl("task-1", action),
      ).resolves.toEqual({ error: "IPC_CONTROL_INVALID" });
      expect(built.log).toEqual([]);
      expect(built.compact).not.toHaveBeenCalled();
      expect(built.prepareTurn).not.toHaveBeenCalled();
    }
  });

  it("reads the environment at the call", async () => {
    const env: Record<string, string | undefined> = {};
    const built = build({ env });
    await expect(
      built.fixture.runContextFixtureControl("t", "compact-context-fixture"),
    ).resolves.toEqual({ error: "IPC_CONTROL_INVALID" });
    env.FAROL_E2E = "1";
    await expect(
      built.fixture.runContextFixtureControl("t", "compact-context-fixture"),
    ).resolves.toEqual({ ok: true, phase: null });
  });
});

describe("unavailable fixture", () => {
  it.each([
    ["no task", { task: null }],
    [
      "a task of another provider",
      { task: { provider: "codex", turnId: "t" } },
    ],
    ["no controller", { controller: false }],
  ] as const)("answers unavailable for %s", async (_name, options) => {
    for (const action of [
      "compact-context-fixture",
      "confirm-context-fixture",
    ] as const) {
      const built = build(options);
      await expect(
        built.fixture.runContextFixtureControl("task-1", action),
      ).resolves.toEqual({ error: "CONTEXT_FIXTURE_UNAVAILABLE" });
      expect(built.compact).not.toHaveBeenCalled();
      expect(built.prepareTurn).not.toHaveBeenCalled();
    }
  });
});

describe("compact-context-fixture", () => {
  it("compacts the history of epoch 1 for a task with no active context", async () => {
    const built = build({ task: { provider: "chatgpt", turnId: "turn-5" } });
    await expect(
      built.fixture.runContextFixtureControl(
        "task-1",
        "compact-context-fixture",
      ),
    ).resolves.toEqual({ ok: true, phase: null });
    expect(built.compact).toHaveBeenCalledTimes(1);
    expect(built.compact).toHaveBeenCalledWith({
      endpoint: "responses_compact",
      body: { model, input: built.fixture.contextFixtureHistory(1) },
      metadataHeader: JSON.stringify({
        thread_id: "task-1",
        turn_id: "turn-5-context-compact-1",
      }),
    });
    expect(built.log).toEqual(["tasks", "controller", "tasks"]);
  });

  it("uses the epoch of an active context and reports the phase read afterwards", async () => {
    const built = build({
      task: {
        provider: "chatgpt",
        turnId: "turn-6",
        context: { phase: "active", epoch: 4 },
      },
      compact: async () => {
        built.setTask({
          provider: "chatgpt",
          turnId: "turn-6",
          context: { phase: "handoff_offered", epoch: 4 },
        });
        return { ok: true, value: {} };
      },
    });
    await expect(
      built.fixture.runContextFixtureControl(
        "task-2",
        "compact-context-fixture",
      ),
    ).resolves.toEqual({ ok: true, phase: "handoff_offered" });
    expect(built.compact).toHaveBeenCalledWith({
      endpoint: "responses_compact",
      body: { model, input: built.fixture.contextFixtureHistory(4) },
      metadataHeader: JSON.stringify({
        thread_id: "task-2",
        turn_id: "turn-6-context-compact-4",
      }),
    });
  });

  it("reads the phase only once the task was told of it", async () => {
    const built: ReturnType<typeof build> = build({
      viewed: async () => {
        built.setTask({
          provider: "chatgpt",
          turnId: "turn-1",
          context: { phase: "handoff_offered", epoch: 1 },
        });
      },
    });
    await expect(
      built.fixture.runContextFixtureControl("t", "compact-context-fixture"),
    ).resolves.toEqual({ ok: true, phase: "handoff_offered" });
  });

  it("falls back to epoch 1 when the context is not active", async () => {
    const built = build({
      task: {
        provider: "chatgpt",
        turnId: "turn-7",
        context: { phase: "handoff_offered", epoch: 9 },
      },
    });
    await built.fixture.runContextFixtureControl(
      "task-3",
      "compact-context-fixture",
    );
    expect(built.compact).toHaveBeenCalledWith(
      expect.objectContaining({
        body: { model, input: built.fixture.contextFixtureHistory(1) },
      }),
    );
  });

  it("reports the continuity's error code", async () => {
    const built = build({
      compact: async () => ({
        ok: false,
        error: { code: "COMPACTION_FAILED" },
      }),
    });
    await expect(
      built.fixture.runContextFixtureControl(
        "task-1",
        "compact-context-fixture",
      ),
    ).resolves.toEqual({ error: "COMPACTION_FAILED" });
  });
});

describe("confirm-context-fixture", () => {
  const offered = {
    provider: "chatgpt",
    turnId: "turn-8",
    context: { phase: "handoff_offered", epoch: 3 },
  };
  const unary = {
    variant: "unary_replacement_history",
    response: { output: ["replacement"] },
  };

  async function confirm(options: Build) {
    const built = build({
      task: offered,
      compact: async () => ({ ok: true, value: unary }),
      ...options,
    });
    const result = await built.fixture.runContextFixtureControl(
      "task-1",
      "confirm-context-fixture",
    );
    return { built, result };
  }

  it.each([
    ["no context", { provider: "chatgpt", turnId: "turn-8" }],
    [
      "a context that offers no handoff",
      { ...offered, context: { phase: "active", epoch: 3 } },
    ],
  ] as const)("is unavailable with %s", async (_name, task) => {
    const { built, result } = await confirm({ task });
    expect(result).toEqual({
      error: "CONTEXT_FIXTURE_CONFIRMATION_UNAVAILABLE",
    });
    expect(built.compact).not.toHaveBeenCalled();
    expect(built.prepareTurn).not.toHaveBeenCalled();
  });

  it.each([
    ["a unary replacement", unary, ["replacement"]],
    [
      "a streamed item",
      { variant: "streamed_compaction_item", item: "item" },
      ["item"],
    ],
  ] as const)(
    "asks for the same compaction again and prepares a turn from %s",
    async (_name, handoff, input) => {
      const { built, result } = await confirm({
        compact: async () => ({ ok: true, value: handoff }),
      });
      expect(result).toEqual({ ok: true, phase: "handoff_offered" });
      expect(built.compact).toHaveBeenCalledWith({
        endpoint: "responses_compact",
        body: { model, input: built.fixture.contextFixtureHistory(3) },
        metadataHeader: JSON.stringify({
          thread_id: "task-1",
          turn_id: "turn-8-context-compact-3",
        }),
      });
      expect(built.prepareTurn).toHaveBeenCalledWith({
        body: {
          model,
          input,
          client_metadata: {
            session_id: "task-1",
            thread_id: "task-1",
            turn_id: "turn-8-context-confirm-3",
          },
        },
      });
    },
  );

  it("reports the compaction's error code and sends nothing", async () => {
    const { built, result } = await confirm({
      compact: async () => ({
        ok: false,
        error: { code: "HOST_CHECKPOINT_INVALID" },
      }),
    });
    expect(result).toEqual({ error: "HOST_CHECKPOINT_INVALID" });
    expect(built.prepareTurn).not.toHaveBeenCalled();
  });

  it("reports the prepared turn's error code", async () => {
    const { result } = await confirm({
      prepare: async () => ({
        ok: false,
        error: { code: "FAROL_COMPACTION_RECONCILIATION_FAILED" },
      }),
    });
    expect(result).toEqual({ error: "FAROL_COMPACTION_RECONCILIATION_FAILED" });
  });
});
