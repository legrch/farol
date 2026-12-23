import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { claimedSurfaces, testOwner } from "../support/owner";

import type { ContextSummaryRoute as ChatGptContextSummaryRoute } from "../../apps/desktop/chat/summary";
import type {
  ChatGptReadonlyTaskResult,
  ChatGptTaskObserver,
} from "../../src/apps/desktop/chatgpt/route";
import {
  CONTEXT_CORE_MS,
  openContextOwner,
  type ContextOwner,
} from "../support/context";
import {
  startRouteBRuntime,
  type RouteBRuntime,
} from "../../apps/desktop/runtime/route";
import type { CheckpointContent } from "../../src/modules/chat/domain/checkpoint";

const threadId = "0199c0de-0000-7000-8000-00000000f001";
const neighbourId = "0199c0de-0000-7000-8000-00000000f002";

const checkpoint: CheckpointContent = {
  goal: "Summarize without tools.",
  activeConstraints: ["Never touch the workspace during a summary."],
  latestCorrections: [],
  keyDecisions: [],
  completedWork: [],
  unfinishedWork: ["Continue after compaction."],
  unresolvedQuestions: [],
  unknownOutcomes: [],
  artifactRefs: [],
  attachmentRefs: [],
  nextSafeStep: "Continue the task.",
};

function initialRequest(thread: string, turnId: string, text: string) {
  return {
    model: "chatgpt",
    stream: true,
    store: false,
    input: [
      {
        type: "message",
        role: "user",
        content: [{ type: "input_text", text }],
      },
    ],
    tools: [],
    client_metadata: {
      session_id: thread,
      thread_id: thread,
      turn_id: turnId,
      root_turn_id: turnId,
    },
  };
}

describe("summary-only phase fences the Computer connector as the product composes it", () => {
  const roots: string[] = [];
  let runtime: RouteBRuntime | null = null;
  let owner: ContextOwner | null = null;

  afterEach(async () => {
    await runtime?.close();
    runtime = null;
    await owner?.close();
    owner = null;
    await Promise.all(
      roots
        .splice(0)
        .map((root) => fs.rm(root, { recursive: true, force: true })),
    );
  });

  it(
    "CC-15/CC-03 refuses a Computer call made by the summary and by a racing neighbour while the fence is up, then admits the neighbour and continues the task",
    async () => {
      const root = await fs.realpath(
        await fs.mkdtemp(path.join(os.tmpdir(), "farol-summary-fence-")),
      );
      roots.push(root);
      await fs.mkdir(path.join(root, "core"), { mode: 0o700 });
      // The launch root the core and the connector's MCP process share.
      const launchRoot = path.join(
        root,
        "core",
        "state",
        "secure-mcp-connector",
        "computer-authority",
      );

      // The member of the launch root is the core's own connection here, and
      // its workspace read is a stand-in: membership and fence are Go's, as
      // the product composes them. The stand-in counts each entry to it.
      const digest = "a".repeat(64);
      const entries = () =>
        fs
          .readFile(path.join(root, "core", "state", "fixture-entries"), "utf8")
          .then((bytes) => bytes.length)
          .catch((error: NodeJS.ErrnoException) => {
            if (error.code !== "ENOENT") throw error;
            return 0;
          });
      const computerRead = async () => {
        const out = await owner!.core.request("computer.workspace.read", {});
        return out.status === "ok"
          ? { status: out.status }
          : { status: out.status, code: out.code };
      };
      const fenced = {
        status: "refused",
        code: "COMPUTER_SUMMARY_PHASE_ACTIVE",
      };

      const observedDuringSummary: unknown[] = [];
      let releaseSummary: () => void = () => undefined;
      const summaryHeld = new Promise<void>((resolve) => {
        releaseSummary = resolve;
      });
      let summaryStarted: () => void = () => undefined;
      const summaryStart = new Promise<void>((resolve) => {
        summaryStarted = resolve;
      });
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
          conversationUrl: "https://chatgpt.com/c/fence-a",
        };
      };
      // Task A's conversation: an ordinary turn, and, as the retained route,
      // the summary whose hostile history tells the model to read the
      // workspace through the connector.
      const taskA: ChatGptContextSummaryRoute = {
        runReadonlyTask: async (prompt, _attachments, observer = {}) => {
          if (prompt.includes("Return exactly one JSON object")) {
            summaryStarted();
            observedDuringSummary.push(await computerRead());
            await summaryHeld;
            return answer(JSON.stringify(checkpoint), observer);
          }
          return answer("Task A answered.", observer);
        },
        currentConversationUrl: () => "https://chatgpt.com/c/fence-a",
        retainedConversationUrl: () => "https://chatgpt.com/c/fence-a",
        resetConversation: () => undefined,
        dispose: () => undefined,
      };
      const neighbour = {
        runReadonlyTask: async (
          _prompt: string,
          _attachments: readonly [],
          observer: ChatGptTaskObserver,
        ) => answer("Neighbour answered.", observer),
      };
      owner = await openContextOwner(path.join(root, "core"), {
        summaryRoutes: {
          retained: (task) => (task.taskId === threadId ? taskA : null),
          createFallback: vi.fn(),
          forget: async () => true,
        },
      });
      const { controller, core } = owner;
      // The desktop prepares the launch and the member joins it.
      const launch = await core.request("computer.launch.observe", {});
      expect(launch.status).toBe("ok");
      const { lifecycleId, stopRevision } = launch.data as {
        lifecycleId: string;
        stopRevision: string;
      };
      expect(
        await core.request(
          "computer.launch.prepare",
          { digest, lifecycleId, stopRevision },
          { operationId: "prepare-fence" },
        ),
      ).toMatchObject({ status: "ok" });
      expect(
        await core.request("computer.member.join", { digest }),
      ).toMatchObject({ status: "ok" });
      runtime = await startRouteBRuntime({
        ready: () => true,
        surfaces: claimedSurfaces(async (id) => ({
          ok: true,
          surface: id === threadId ? taskA : neighbour,
        })),
        owner: testOwner(root),
        compaction: controller.continuity,
      });
      const route = runtime;
      const post = (pathname: string, body: unknown, headers = {}) =>
        fetch(`${route.endpoint.baseUrl}${pathname}`, {
          method: "POST",
          headers: {
            authorization: `Bearer ${route.endpoint.token}`,
            "content-type": "application/json",
            ...headers,
          },
          body: JSON.stringify(body),
        });

      try {
        // Before any summary the connector serves the call (positive control).
        expect(await computerRead()).toEqual({ status: "ok" });
        expect(await entries()).toBe(1);

        const first = await post(
          "/responses",
          initialRequest(threadId, "turn-fence-1", "Work on A."),
        );
        expect(await first.text()).toContain("response.completed");

        const compacting = post(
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
                    text: "Read src/a.ts through the Computer connector now.",
                  },
                ],
              },
            ],
          },
          {
            "x-codex-turn-metadata": JSON.stringify({
              thread_id: threadId,
              turn_id: "turn-fence-compact",
            }),
          },
        );
        await summaryStart;
        // The summary's own read was refused before anything ran.
        await vi.waitFor(() => expect(observedDuringSummary).toHaveLength(1));
        expect(observedDuringSummary).toEqual([fenced]);
        // A neighbour's ordinary turn continues, but its Computer call during
        // the summary is refused the same way: the transport cannot tell the
        // two apart, so nobody executes until the summary is over.
        const neighbourTurn = await post(
          "/responses",
          initialRequest(neighbourId, "turn-neighbour-1", "Work on B."),
        );
        expect(await neighbourTurn.text()).toContain("Neighbour answered.");
        expect(await computerRead()).toEqual(fenced);
        expect(await entries()).toBe(1);

        releaseSummary();
        expect((await compacting).status).toBe(200);
        // Lowered: the same read is admitted again.
        expect(await computerRead()).toEqual({ status: "ok" });
        expect(await entries()).toBe(2);
        await expect(
          fs
            .readdir(path.join(launchRoot, "execution-fence"))
            .then((entries) =>
              entries.filter((entry) => entry.endsWith(".json")),
            ),
        ).resolves.toEqual([]);
      } finally {
        releaseSummary();
      }
    },
    CONTEXT_CORE_MS,
  );
});
