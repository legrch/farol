import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { scriptedLink } from "../../../tests/support/link";
import type { ContextLink, ContextSessionCallbacks } from "../bridge/session";
import type { ChatSessionAsk } from "../bridge/wire";
import { TaskMutationGate } from "./gate";
import { assembleTaskThread, type ThreadAssemblyPorts } from "./thread";

// The thread side over fake owners: building it starts nothing, and each
// owner answers through the others.

const folders: string[] = [];
afterEach(() =>
  Promise.all(
    folders
      .splice(0)
      .map((folder) => fs.rm(folder, { recursive: true, force: true })),
  ),
);

function fixture(owner: object = {}, agentInputs = "/nonexistent") {
  // The page of a summary, which runs until the test ends it.
  let endPage!: () => void;
  const page = new Promise<unknown>((resolve) => {
    endPage = () =>
      resolve({ state: "outcome_unknown", code: "CHATGPT_TASK_ERROR" });
  });
  const route = {
    runReadonlyTask: vi.fn(() => page),
    currentConversationUrl: () => null,
    retainedConversationUrl: () => null,
    admitRouteBTurn: vi.fn(),
    pageTurnEpoch: () => 1,
    dispose: vi.fn(),
  };
  const callerRelay = vi.fn(() => null);
  const links: ReturnType<typeof scriptedLink>[] = [];
  const connectRouteTurns = vi.fn(() => {
    links.push(scriptedLink());
    return links.at(-1)!.link;
  });
  // Go's context owner of each core, as far as a page is asked for by it.
  const sessions: ContextSessionCallbacks[] = [];
  const connectContextSession = (callbacks: ContextSessionCallbacks) => {
    sessions.push(callbacks);
    return {
      poll: async () => undefined,
      open: async () => ({
        status: "done",
        value: { maximumCheckpointContentBytes: 1024 },
      }),
      delete: async () => ({ status: "done", value: { status: "done" } }),
    };
  };
  const thread = assembleTaskThread({
    contextOwnerId: "owner",
    contextProviderProfileId: "profile",
    contextModel: "model",
    owner,
    taskMutations: new TaskMutationGate(),
    liveTaskRegistry: { get: () => null },
    liveTaskRoutes: new Map([["task", route]]),
    liveTaskConversationUrls: new Map(),
    callerRelay,
    agentInputs: () => agentInputs,
    connectRouteTurns,
    connectContextSession,
  } as unknown as ThreadAssemblyPorts);
  return {
    thread,
    route,
    endPage,
    callerRelay,
    connectRouteTurns,
    links,
    sessions,
  };
}

describe("task thread assembly", () => {
  it("builds with no runtime, controller or relay read", () => {
    const { thread, callerRelay } = fixture();
    expect(thread.contextHost.routeB.get()).toBeNull();
    expect(thread.contextHost.controller.get()).toBeNull();
    expect(callerRelay).not.toHaveBeenCalled();
  });

  it("leaves Route B unstarted without a context controller", async () => {
    const { thread, callerRelay } = fixture();
    await thread.contextHost.initializeRouteBRuntime();
    expect(thread.contextHost.routeB.get()).toBeNull();
    expect(callerRelay).not.toHaveBeenCalled();
  });

  it("deletes a closed task's context from a store this launch left alone", async () => {
    const answered = async (value: unknown) => ({ status: "done", value });
    const { thread, sessions } = fixture({
      ref: () => ({}),
      steps: () => answered(["remove", "context", "route"]),
      close: () => answered(null),
    });
    thread.contextHost.leaveContextStore();

    await expect(
      thread.routeBTaskLifecycle.close("task", {
        closed: false,
        demo: false,
        pending: false,
        writable: true,
      }),
    ).resolves.toEqual({
      ok: true,
      contextDeletion: "deleted",
    });
    expect(sessions).toHaveLength(1);
  });

  it.each([
    ["is proven", "done", null],
    ["is not proven", "unknown", "input"],
    ["is refused", "refused", "input"],
  ])(
    "removes an earlier version's Agent input only where the removal %s",
    async (_name, status, left) => {
      const inputs = await fs.mkdtemp(path.join(os.tmpdir(), "farol-inputs-"));
      folders.push(inputs);
      const digest = createHash("sha256").update("task").digest("hex");
      const file = path.join(inputs, `${digest}.json`);
      await fs.writeFile(file, "input", { mode: 0o600 });
      const { thread } = fixture(
        {
          ref: () => ({}),
          steps: async () => ({
            status: "done",
            value: ["remove", "context", "route"],
          }),
          close: async () => ({
            status,
            value: null,
            code: "TASK_STATE_UNAVAILABLE",
          }),
        },
        inputs,
      );
      thread.contextHost.leaveContextStore();
      await expect(
        thread.routeBTaskLifecycle.close("task", {
          closed: false,
          demo: false,
          pending: false,
          writable: true,
        }),
      ).resolves.toMatchObject({ ok: status === "done" });
      expect(await fs.readFile(file, "utf8").catch(() => null)).toBe(left);
    },
  );

  it("moves the turns to another Go core through the context host", () => {
    const { thread, connectRouteTurns } = fixture();
    const owner = thread.routeTurns.owner();
    thread.contextHost.replaceRouteTurns();
    expect(connectRouteTurns).toHaveBeenCalledTimes(2);
    expect(thread.routeTurns.owner()).toBe(owner);
  });

  it("holds a thread for the summary page of a Go core that is gone", async () => {
    const { thread, route, endPage, links, sessions } = fixture();
    const { contextHost } = thread;
    const owner = thread.routeTurns.owner();
    await contextHost.initializeCodexContextController();
    await owner.summarize("task");
    const ask = (kind: string) =>
      sessions[0]!.ask(
        {
          kind,
          operation: "operation",
          task: "task",
          source: "retained_agent",
        } as ChatSessionAsk,
        {
          history: async () => [],
          note: async () => true,
        } as unknown as ContextLink,
      );
    await ask("open");
    const summary = ask("submit");
    await vi.waitFor(() => expect(route.runReadonlyTask).toHaveBeenCalled());

    // The core ends and the compaction gives up; then the steps of the next.
    links[0]!.hold("summarized")({ status: "lost", code: "lost" });
    await owner.summarized("task").catch(() => undefined);
    await contextHost.initializeCodexContextController();
    contextHost.replaceRouteTurns();
    expect(owner.held("task")).toBe(true);
    expect(thread.routeTurns.turn("task")).toBe("left");
    endPage();
    await summary;
    expect(owner.held("task")).toBe(false);
  });
});
