import { describe, expect, it, vi } from "vitest";

import type {
  ContextSessionBridge,
  ContextSessionCallbacks,
} from "../bridge/session";
import type { ChatSessionAsk, ChatSessionView } from "../bridge/wire";
import limits from "../../../tests/fixtures/handoff-limits.json";
import {
  createCodexContextController,
  taskContextView,
  type CodexContextControllerOptions,
} from "./context";

// The controller over a scripted bridge: what Go asks reaches the fence or the
// pages, and what the product asks reaches Go.

const view: ChatSessionView = {
  task: "task-1",
  epoch: "3",
  phase: "blocked",
  code: "CONTEXT_BLOCKED",
};

async function build(
  more: Readonly<{
    open?: "done" | "lost";
    unreachable?: boolean;
    remove?: unknown;
  }> = {},
) {
  const events: string[] = [];
  let callbacks!: ContextSessionCallbacks;
  const bridge = {
    poll: vi.fn(async () => void events.push("poll")),
    open: vi.fn(async (owner: string, profile: string) => {
      events.push(`open:${owner}:${profile}`);
      return { status: more.open ?? "done", value: limits };
    }),
    restore: vi.fn(async () => ({ status: "done", value: {} })),
    delete: vi.fn(async () => more.remove),
    drain: vi.fn(async () => void events.push("drain")),
    compact: vi.fn(),
    prepare: vi.fn(),
    confirm: vi.fn(),
    deliver: vi.fn(),
  };
  const onContextView = vi.fn();
  const options: CodexContextControllerOptions = {
    ownerId: "owner",
    providerProfileId: "profile",
    connect: (given) => {
      callbacks = given;
      return more.unreachable
        ? null
        : (bridge as unknown as ContextSessionBridge);
    },
    summaryRoutes: {
      retained: () => null,
      createFallback: () => {
        throw new Error("NO_FALLBACK");
      },
      forget: async () => true,
    },
    onContextView,
  };
  const controller = await createCodexContextController(options);
  const ask = (kind: string, more: Partial<ChatSessionAsk> = {}) =>
    callbacks.ask({ ask: "1", kind, ...more } as ChatSessionAsk, {
      history: async () => [],
      note: async () => true,
    });
  return { controller, bridge, events, ask, callbacks, onContextView };
}

describe("context controller start", () => {
  it("polls before it opens the owner of the profile", async () => {
    const h = await build();
    expect(h.controller).not.toBeNull();
    expect(h.events).toEqual(["poll", "open:owner:profile"]);
  });

  it.each([
    ["without a Go core", { unreachable: true }],
    ["when the owner does not open", { open: "lost" as const }],
  ])("is no controller %s", async (_name, more) => {
    expect((await build(more)).controller).toBeNull();
  });
});

describe("what Go asks of the desktop", () => {
  it("answers no handoff question about a compaction that is not open", async () => {
    const h = await build();
    await expect(
      h.ask("handoff", { operation: "op-1", checkpoint: "e30=" }),
    ).resolves.toEqual({ code: "HOST_COMPACTION_REQUEST_INVALID" });
  });

  it("hands a page ask to the pages", async () => {
    const h = await build();
    await expect(
      h.ask("open", {
        operation: "op-1",
        task: "task-1",
        source: "retained_agent",
      }),
    ).resolves.toEqual({ found: false });
  });

  it("says a view was taken only once its task has it", async () => {
    const h = await build();
    let taken = () => {};
    h.onContextView.mockImplementationOnce(
      () => new Promise<void>((resolve) => (taken = resolve)),
    );
    h.callbacks.view(view);
    let viewed = false;
    const done = h.controller!.viewed().then(() => (viewed = true));
    await new Promise((resolve) => setImmediate(resolve));
    expect(viewed).toBe(false);
    taken();
    await done;
  });

  it("publishes what a task shows", async () => {
    const h = await build();
    h.callbacks.view(view);
    await vi.waitFor(() =>
      expect(h.onContextView).toHaveBeenCalledExactlyOnceWith("task-1", {
        epoch: 3,
        phase: "blocked",
        source: null,
        code: "CONTEXT_BLOCKED",
      }),
    );
    expect(taskContextView({ ...view, source: "retained_agent" }).source).toBe(
      "retained_agent",
    );
  });
});

describe("what the product asks of Go", () => {
  it("restores by the live tasks, the registry and the model", async () => {
    const h = await build();
    await h.controller!.restore(["task-1"], false, "chatgpt");
    expect(h.bridge.restore).toHaveBeenCalledExactlyOnceWith(
      ["task-1"],
      false,
      "chatgpt",
    );
  });

  it.each([
    [{ status: "done", value: { status: "done" } }, "deleted"],
    [{ status: "done", value: { status: "refused" } }, "failed"],
    [{ status: "done", value: { status: "unknown" } }, "failed"],
    [{ status: "refused", code: "x" }, "failed"],
    [{ status: "lost", code: "x" }, "failed"],
  ])("says a delete answered %o is %s", async (remove, outcome) => {
    const h = await build({ remove });
    await expect(h.controller!.delete("task-1", "chatgpt")).resolves.toBe(
      outcome,
    );
  });

  it("stops new compactions before it waits for the open ones", async () => {
    const h = await build();
    await h.controller!.drain();
    expect(h.bridge.drain).toHaveBeenCalledOnce();
  });
});
