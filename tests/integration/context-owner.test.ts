import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  ContextSessionBridge,
  type ContextSessionCallbacks,
} from "../../apps/desktop/bridge/session";
import { createCodexContextController } from "../../apps/desktop/provider/context";
import {
  createContextHost,
  type ContextHostPorts,
} from "../../apps/desktop/task/context";
import {
  startEngineContext,
  startModelRoute,
} from "../../apps/desktop/task/launch";
import { LifetimeBridge } from "../../apps/desktop/bridge/lifetime";
import { startContextCore } from "../../tooling/context-core";
import { remoteOwner } from "../support/tasks";

import type { ContextSummaryRoute } from "../../apps/desktop/chat/summary";
import type { ProductTaskContext } from "../../src/modules/chat/contract/product-task";
import type {
  ChatGptReadonlyTaskResult,
  ChatGptTaskObserver,
} from "../../src/apps/desktop/chatgpt/route";
import {
  CONTEXT_CORE_MS,
  contextExecutable,
  openContextOwner,
  type ContextOwner,
} from "../support/context";

// Go's context owner as the desktop runs it: a real core over a private store,
// the real bridge and codec, the execution fence Go raises under that store, and
// scripted pages.

vi.setConfig({ testTimeout: CONTEXT_CORE_MS });

const thread = "0199c0de-0000-7000-8000-00000000f101";
const other = "0199c0de-0000-7000-8000-00000000f102";
const model = "chatgpt";

const checkpoint = (goal: string) => ({
  goal,
  activeConstraints: ["Never publish."],
  latestCorrections: [],
  keyDecisions: [],
  completedWork: [],
  unfinishedWork: ["Continue."],
  unresolvedQuestions: [],
  unknownOutcomes: [],
  artifactRefs: [],
  attachmentRefs: [],
  nextSafeStep: "Continue the task.",
});

// Where a submit, or what follows it, is cut.
type Cut = "prepared" | "sent" | "correlated" | "retiring";

class Page {
  submits = 0;
  observes = 0;
  resets = 0;
  url: string | null = "https://chatgpt.com/c/context-a";
  // What the next submit ends as, and what runs at a cut.
  outcome: "completed" | "lost" | "usage_limited" = "completed";
  cut: Cut | null = null;
  crash: () => void = () => undefined;
  held: Promise<void> | null = null;
  prompts: string[] = [];
  // When the page moves to another conversation: while the route gets ready,
  // or between the granted note and the click.
  moves: "preparing" | "noted" | null = null;

  private moved(at: "preparing" | "noted"): void {
    if (this.moves === at) this.url = "https://chatgpt.com/c/other";
  }

  private reached(cut: Cut): void {
    if (this.cut === cut) {
      this.cut = null;
      this.crash();
    }
  }

  private answer(goal: string): ChatGptReadonlyTaskResult {
    const outputText = JSON.stringify(checkpoint(goal));
    return {
      state: "completed",
      code: null,
      deltaCount: 1,
      observedCharacters: outputText.length,
      outputText,
      turnUserId: "user-1",
      turnAssistantId: "assistant-1",
      conversationUrl: this.url,
    };
  }

  route: ContextSummaryRoute = {
    runReadonlyTask: async (prompt, _attachments, observer = {}) => {
      this.prompts.push(prompt);
      const record = observer as ChatGptTaskObserver;
      this.reached("prepared");
      this.moved("preparing");
      // As the route does: a note that is refused, or a page its owner no
      // longer takes, ends before the click.
      const unsent: ChatGptReadonlyTaskResult = {
        state: "failed_before_submit",
        code: "CHATGPT_SUBMIT_UNAVAILABLE",
        deltaCount: 0,
        observedCharacters: 0,
        outputText: "",
      };
      try {
        await record.onDispatchIntent?.();
      } catch {
        return unsent;
      }
      this.moved("noted");
      if (record.beforeSend && !record.beforeSend()) return unsent;
      this.submits += 1;
      this.reached("sent");
      await record.onCorrelation?.({
        turnUserId: "user-1",
        turnAssistantId: "assistant-1",
      });
      this.reached("correlated");
      await this.held;
      if (this.outcome !== "completed") {
        return {
          state: "outcome_unknown",
          code: (this.outcome === "usage_limited"
            ? "CHATGPT_USAGE_LIMITED"
            : "LOST") as ChatGptReadonlyTaskResult["code"],
          deltaCount: 0,
          observedCharacters: 0,
          outputText: "",
          turnUserId: "user-1",
          turnAssistantId: "assistant-1",
        };
      }
      return this.answer("Submitted.");
    },
    observeReadonlyTask: async () => {
      this.observes += 1;
      if (this.outcome === "completed") return this.answer("Observed.");
      return {
        state: "outcome_unknown",
        code: "LOST" as ChatGptReadonlyTaskResult["code"],
        deltaCount: 0,
        observedCharacters: 0,
        outputText: "",
      };
    },
    currentConversationUrl: () => this.url,
    retainedConversationUrl: () => this.url,
    resetConversation: () => {
      this.reached("retiring");
      this.resets += 1;
      this.url = null;
    },
    dispose: () => undefined,
  };
}

const roots: string[] = [];
const owners: ContextOwner[] = [];
afterEach(async () => {
  await Promise.all(owners.splice(0).map((owner) => owner.close()));
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

async function product(pages: Record<string, Page>) {
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-context-owner-")),
  );
  roots.push(root);
  const core = path.join(root, "core");
  // Where the core keeps the launch root it shares with the connector.
  const launch = path.join(
    core,
    "state",
    "secure-mcp-connector",
    "computer-authority",
  );
  await fs.mkdir(core, { mode: 0o700 });
  const views = new Map<string, ProductTaskContext>();
  // One desktop process and its core; another call is the next start.
  const start = async () => {
    const owner = await openContextOwner(core, {
      summaryRoutes: {
        retained: (task) => pages[task.taskId]?.route ?? null,
        createFallback: () => {
          throw new Error("NO_FALLBACK");
        },
        forget: async () => true,
      },
      onContextView: (task, view) => void views.set(task, view),
    });
    owners.push(owner);
    return owner;
  };
  const fenced = async (): Promise<number> => {
    const names = await fs
      .readdir(path.join(launch, "execution-fence"))
      .catch(() => [] as string[]);
    return names.filter((name) => name.endsWith(".json")).length;
  };
  return { start, fenced, views, core };
}

const said = (role: "user" | "assistant", text: string) => ({
  type: "message",
  role,
  content: [{ type: role === "user" ? "input_text" : "output_text", text }],
});

const compact = (
  owner: ContextOwner,
  task = thread,
  turn = "turn-compact",
  input: unknown[] = [said("user", "Keep the constraint.")],
) =>
  owner.controller.continuity.compact({
    endpoint: "responses_compact",
    body: { model, input },
    metadataHeader: JSON.stringify({ thread_id: task, turn_id: turn }),
  });

const confirm = (owner: ContextOwner, task = thread, turn = "turn-compact") =>
  owner.controller.continuity.confirmHostCompaction({
    modelId: model,
    threadId: task,
    turnId: turn,
    itemId: null,
    signal: "thread_compacted",
  });

describe("a summary whose outcome is lost", () => {
  it.each(["lost", "usage_limited"] as const)(
    "stays unknown after %s, keeps the fence over a restart and is never sent again",
    async (outcome) => {
      const page = new Page();
      page.outcome = outcome;
      const { start, fenced, views } = await product({ [thread]: page });
      const first = await start();
      await expect(compact(first)).resolves.toMatchObject({
        ok: false,
        error: { code: "FAROL_COMPACTION_SUMMARY_OUTCOME_UNKNOWN" },
      });
      expect(await fenced()).toBe(1);
      await expect(compact(first)).resolves.toMatchObject({ ok: false });
      expect(page.submits).toBe(1);

      await first.close();
      const second = await start();
      const restored = await second.controller.restore([thread], true, model);
      expect(restored).toMatchObject({
        status: "done",
        value: { status: "reconciled", unresolved: 1 },
      });
      await expect(compact(second)).resolves.toMatchObject({ ok: false });
      expect(page.submits).toBe(1);
      expect(await fenced()).toBe(1);
      expect(views.get(thread)?.phase).not.toBe("active");
    },
  );
});

describe("a page that moves to another conversation", () => {
  it.each([
    ["preparing", "while the route gets ready"],
    ["noted", "between the granted note and the click"],
  ] as const)("gets no prompt when it moves %s, %s", async (moves, _name) => {
    const page = new Page();
    page.moves = moves;
    const { start, fenced, views } = await product({ [thread]: page });
    const owner = await start();
    await expect(compact(owner)).resolves.toMatchObject({
      ok: false,
      error: { code: "HOST_CHECKPOINT_NOT_FOUND" },
    });
    // Nothing was pressed and the newer conversation was not touched.
    expect([page.submits, page.resets, page.url]).toEqual([
      0,
      0,
      "https://chatgpt.com/c/other",
    ]);
    expect(await fenced()).toBe(0);
    await vi.waitFor(() => expect(views.get(thread)?.phase).toBe("active"));
  });
});

describe("a crash at each phase of a compaction", () => {
  // `again` is how often the prompt goes out in all, `ends` what the next
  // start finishes the compaction as.
  it.each([
    ["prepared", "with nothing sent", 1, "active"],
    ["sent", "after the send, before its turn is known", 1, "unknown"],
    ["correlated", "with its turn known", 1, "active"],
  ] as const)("cut at %s, %s", async (cut, _name, sent, ends) => {
    const page = new Page();
    const { start, fenced } = await product({ [thread]: page });
    const first = await start();
    page.cut = cut;
    page.crash = first.kill;
    await expect(compact(first)).resolves.toMatchObject({
      ok: false,
      error: { code: "FAROL_COMPACTION_STATE_FAILED" },
    });
    // The fence was up before the prompt could reach the page.
    expect(await fenced()).toBe(1);

    const second = await start();
    await second.controller.restore([thread], true, model);
    // A prompt that never left holds no fence; one that may have does.
    expect(await fenced()).toBe(cut === "prepared" ? 0 : 1);
    // The start took back an attempt that never left, so this one compacts.
    const result = await compact(second);
    if (ends === "unknown") {
      expect(result).toMatchObject({
        ok: false,
        error: { code: "FAROL_COMPACTION_SUMMARY_OUTCOME_UNKNOWN" },
      });
      expect(await fenced()).toBe(1);
    } else {
      expect(result).toMatchObject({ ok: true });
      await expect(confirm(second)).resolves.toEqual({ ok: true, value: null });
      expect(await fenced()).toBe(0);
    }
    expect(page.submits).toBe(sent);
  });

  it("cut once the handoff is offered", async () => {
    const page = new Page();
    const { start, views } = await product({ [thread]: page });
    const first = await start();
    const offered = await compact(first);
    expect(offered.ok).toBe(true);
    first.kill();

    const second = await start();
    await second.controller.restore([thread], true, model);
    await expect(compact(second)).resolves.toEqual(offered);
    await expect(confirm(second)).resolves.toEqual({ ok: true, value: null });
    await vi.waitFor(() =>
      expect(views.get(thread)).toMatchObject({ phase: "active", epoch: 2 }),
    );
    expect([page.submits, page.resets]).toEqual([1, 1]);
  });

  it("cut as the old conversation is left", async () => {
    const page = new Page();
    const { start, views } = await product({ [thread]: page });
    const first = await start();
    expect((await compact(first)).ok).toBe(true);
    page.cut = "retiring";
    page.crash = first.kill;
    await expect(confirm(first)).resolves.toMatchObject({ ok: false });

    const second = await start();
    await second.controller.restore([thread], true, model);
    await confirm(second);
    await vi.waitFor(() =>
      expect(views.get(thread)).toMatchObject({ phase: "active", epoch: 2 }),
    );
    expect(page.submits).toBe(1);
    expect(page.url).toBeNull();
  });
});

describe("compactions of two chats and across epochs", () => {
  it("runs two at once, each on its own page", async () => {
    const pages = { [thread]: new Page(), [other]: new Page() };
    pages[other]!.url = "https://chatgpt.com/c/context-b";
    let release = (): void => undefined;
    pages[thread]!.held = new Promise<void>((resolve) => (release = resolve));
    const { start, fenced } = await product(pages);
    const owner = await start();
    const first = compact(owner);
    await vi.waitFor(() => expect(pages[thread]!.submits).toBe(1));
    // The second chat is not held behind the first one.
    await expect(compact(owner, other)).resolves.toMatchObject({ ok: true });
    expect(await fenced()).toBe(1);
    release();
    await expect(first).resolves.toMatchObject({ ok: true });
    expect([pages[thread]!.submits, pages[other]!.submits]).toEqual([1, 1]);
    expect(await fenced()).toBe(0);
  });

  it("keeps what the host's record proves through three lossy summaries", async () => {
    const page = new Page();
    const { start, views } = await product({ [thread]: page });
    const owner = await start();
    let input: unknown[] = [
      said("user", "Keep the constraint."),
      { type: "function_call", call_id: "c1", name: "write", arguments: "{}" },
      said("user", "Continue."),
    ];
    for (const epoch of [1, 2, 3]) {
      page.url = `https://chatgpt.com/c/context-${epoch}`;
      const turn = `turn-epoch-${epoch}`;
      const result = await compact(owner, thread, turn, input);
      if (!result.ok || result.value.variant !== "unary_replacement_history") {
        throw new Error(JSON.stringify(result));
      }
      await expect(confirm(owner, thread, turn)).resolves.toMatchObject({
        ok: true,
      });
      input = [
        ...result.value.response.output,
        said("user", `Epoch ${epoch}.`),
      ];
    }
    await vi.waitFor(() =>
      expect(views.get(thread)).toMatchObject({ phase: "active", epoch: 4 }),
    );
    // The call whose result never arrived is still named as unknown.
    expect(JSON.stringify(input)).toContain("c1");
    expect(page.submits).toBe(3);
  });
});

describe("Quit and the task registry", () => {
  it("waits for the open summary and starts no other", async () => {
    const pages = { [thread]: new Page(), [other]: new Page() };
    let release = (): void => undefined;
    pages[thread]!.held = new Promise<void>((resolve) => (release = resolve));
    const { start } = await product(pages);
    const owner = await start();
    const open = compact(owner);
    await vi.waitFor(() => expect(pages[thread]!.submits).toBe(1));
    let drained = false;
    const drain = owner.controller.drain().then(() => (drained = true));
    await expect(compact(owner, other)).resolves.toMatchObject({
      ok: false,
      error: { code: "FAROL_COMPACTION_STATE_FAILED" },
    });
    expect([pages[other]!.submits, drained]).toEqual([0, false]);
    release();
    await drain;
    await expect(open).resolves.toMatchObject({ ok: true });
  });

  it("removes a closed task's context, also one the host never took, only once the registry was read", async () => {
    const page = new Page();
    const { start } = await product({ [thread]: page });
    const owner = await start();
    const restore = async (loaded: boolean) => {
      const answer = await owner.controller.restore([], loaded, model);
      return answer.status === "done" ? answer.value.swept : answer;
    };
    expect((await compact(owner)).ok).toBe(true);
    // Which tasks are closed is not known yet.
    await expect(restore(false)).resolves.toEqual([]);
    // No host is left to take what a closed task was offered.
    await expect(restore(true)).resolves.toEqual([{ task: thread }]);
    await expect(confirm(owner)).resolves.toMatchObject({ ok: false });
  });
});

// The state an earlier build keeps: the context store and the raised fences.
async function kept(core: string): Promise<Record<string, string>> {
  const state = path.join(core, "state");
  const roots = [
    "context-continuity",
    "secure-mcp-connector/computer-authority/execution-fence",
  ];
  const files: Record<string, string> = {};
  for (const root of roots) {
    const entries = await fs.readdir(path.join(state, root), {
      recursive: true,
      withFileTypes: true,
    });
    for (const entry of entries) {
      if (!entry.isFile()) continue;
      const file = path.join(entry.parentPath, entry.name);
      files[path.relative(state, file)] = await fs.readFile(file, "utf8");
    }
  }
  return files;
}

// A launch of the desktop over the core an earlier run left, with the model
// route off, as far as it goes for the context.
async function quietLaunch(root: string) {
  const core = await startContextCore(await contextExecutable(), root);
  const contextHost = createContextHost({
    contextOwnerId: "owner-desktop",
    contextProviderProfileId: "profile-isolated-farol",
    contextModel: model,
    owner: remoteOwner().owner,
    // An unread registry closes no task: the thread's stays open.
    tasksLoaded: () => false,
    liveTaskRoutes: new Map(),
    publishTasksState: () => undefined,
    observeLaunch: () => new LifetimeBridge(core).observe(),
    connectContextSession: (callbacks: ContextSessionCallbacks) =>
      new ContextSessionBridge(core, callbacks),
    createCodexContextController,
  } as unknown as ContextHostPorts);
  const relay = vi.fn(async () => undefined);
  const proceed = () => undefined;
  await startEngineContext({ contextHost }, {}, proceed);
  await startModelRoute(
    { contextHost, bridge: { initializeCallerRelay: relay } },
    {},
    proceed,
  );
  expect(relay).not.toHaveBeenCalled();
  return { core, contextHost };
}

// What a Computer read answers a member of that core.
async function read(core: Awaited<ReturnType<typeof startContextCore>>) {
  await core.request("computer.member.join", { digest: "a".repeat(64) });
  return core.request("computer.workspace.read", {});
}

const fencedRead = {
  status: "refused",
  code: "COMPUTER_SUMMARY_PHASE_ACTIVE",
};

describe("a launch with the model route off", () => {
  // Nothing of a summary cut at `prepared` left; one cut at `sent` may have.
  it.each([
    ["lowers the fence of a summary that never left", "prepared", 0],
    ["keeps the fence of a summary that may have left", "sent", 1],
  ] as const)("%s", async (_name, cut, fences) => {
    const page = new Page();
    const { start, fenced, core: root } = await product({ [thread]: page });
    const earlier = await start();
    page.cut = cut;
    page.crash = earlier.kill;
    await expect(compact(earlier)).resolves.toMatchObject({ ok: false });
    expect(await fenced()).toBe(1);

    const { core, contextHost } = await quietLaunch(root);
    try {
      expect(contextHost.recovery.get()).toEqual({
        status: "reconciled",
        unresolved: fences,
      });
      const answer = expect(await read(core));
      if (fences === 0) answer.not.toMatchObject(fencedRead);
      else answer.toMatchObject(fencedRead);
    } finally {
      await core.close();
    }
    expect(await fenced()).toBe(fences);
  });

  it("leaves a store without a record as it is, until its task is closed", async () => {
    const {
      start,
      fenced,
      core: root,
    } = await product({
      [thread]: new Page(),
    });
    const earlier = await start();
    expect((await compact(earlier)).ok).toBe(true);
    await earlier.close();
    expect(await fenced()).toBe(0);
    const before = stored(await kept(root));
    expect(Object.keys(before).length).toBeGreaterThan(0);

    const { core, contextHost } = await quietLaunch(root);
    try {
      expect(contextHost.recovery.get()).toEqual({ status: "untouched" });
      expect(contextHost.controller.get()).toBeNull();
      expect(stored(await kept(root))).toEqual(before);
      const controller = await contextHost.contextOfClosedTask();
      await expect(controller?.delete(thread, model)).resolves.toBe("deleted");
    } finally {
      await core.close();
    }
    expect(stored(await kept(root))).not.toEqual(before);
  });
});
