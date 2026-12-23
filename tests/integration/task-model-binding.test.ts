import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { randomUUID } from "node:crypto";
import { describe, expect, it } from "vitest";
import { ProductSettingsStore } from "../../apps/desktop/configuration/product";
import { RuledConfigurationService as ProductConfigurationService } from "../support/rules";
import { resolveOwnerTaskModel } from "../../apps/desktop/configuration/owner";
import {
  PersistentCodexHandoff,
  type HandoffHost,
  type HandoffWorkspace,
} from "../../src/modules/chat/app/service/codex";
import { Sha256HandoffRequestDigester } from "../../src/modules/chat/infra/native/sha256-handoff-request-digester";
import { PrivateCodexHandoffJournal } from "../../src/modules/chat/infra/repo/journal";
import { taskPolicy } from "../fixtures/task-policy";
import { catalogueModel } from "../fixtures/codex-model-catalogue";
import { modelBoundHandoff } from "../support/handoff";

const workspace: HandoffWorkspace = {
  root: "/fixture/writer",
  device: "4",
  inode: "11",
  gitCommonDirectory: "/fixture/repo/.git",
  project: {
    root: "/fixture/repo",
    device: "4",
    inode: "12",
    gitCommonDirectory: "/fixture/repo/.git",
  },
  execution: { sandbox: "read-only", approvalPolicy: "on-request" },
};

/** Real settings store and journal; the provider is in memory. */
describe("settings edit to the resolved task model", () => {
  it.each(["luna", "simple", "luna.v2"])(
    "reloads model data without changing the exact issued %s binding",
    async (initialAlias) => {
      const root = await fs.realpath(
        await fs.mkdtemp(path.join(os.tmpdir(), "farol-model-dispatch-")),
      );
      try {
        const store = new ProductSettingsStore({
          root: path.join(root, "settings"),
        });
        const configuration = new ProductConfigurationService(store);
        await configuration.initialize();
        const snapshot = configuration.snapshot();
        if (snapshot.status !== "ready")
          throw new Error("fixture setup failed");
        const tasks = taskPolicy();
        tasks.harnesses.codex!.models["luna.v2"] = {
          model: "fixture-dotted-alias",
          defaultEffort: "high",
        };
        tasks.harnesses.codex!.defaultModel = initialAlias;
        const originalModel =
          tasks.harnesses.codex!.models[initialAlias]!.model;
        const originalEffort =
          tasks.harnesses.codex!.models[initialAlias]!.defaultEffort;
        await configuration.seed({ ...snapshot.settings, tasks });
        const journal = new PrivateCodexHandoffJournal(
          path.join(root, "handoffs"),
        );
        const authority = {
          async resolve() {
            return workspace;
          },
        };
        const calls: Array<{
          method: string;
          params: Record<string, unknown>;
        }> = [];
        const threads = new Map<
          string,
          { model: string; turns: Array<{ id: string; status: string }> }
        >();
        let sequence = 0;
        const host: HandoffHost = {
          async request(method, raw) {
            const params = raw as Record<string, unknown>;
            calls.push({ method, params });
            if (method === "model/list")
              return {
                data: [
                  catalogueModel(
                    originalModel,
                    originalEffort === undefined ? [] : [originalEffort],
                  ),
                  catalogueModel("replacement-from-json", ["xhigh"]),
                ],
                nextCursor: null,
              };
            if (method === "project/list")
              return {
                data: [
                  { id: "project", roots: [{ path: workspace.project.root }] },
                ],
                nextCursor: null,
              };
            if (method === "thread/start") {
              expect(params.allowProviderModelFallback).toBe(false);
              const id = "thread-" + ++sequence;
              threads.set(id, { model: params.model as string, turns: [] });
              return {
                cwd: workspace.root,
                model: params.model,
                approvalPolicy: "on-request",
                sandbox: { type: "readOnly" },
                thread: { id, projectId: "project" },
              };
            }
            const threadId = params.threadId as string;
            const thread = threads.get(threadId);
            if (!thread) throw new Error("unknown fixture thread");
            if (method === "thread/read")
              return {
                thread: {
                  id: threadId,
                  model: thread.model,
                  projectId: "project",
                  cwd: workspace.root,
                },
              };
            if (method === "turn/start") {
              const turn = { id: "turn-" + ++sequence, status: "completed" };
              thread.turns.unshift(turn);
              return { turn };
            }
            if (method === "thread/turns/list")
              return {
                data: thread.turns.slice(0, params.limit as number),
                nextCursor: null,
              };
            throw new Error("unexpected fixture method: " + method);
          },
        };
        // Admission and service deadlines must use the same injected clock.
        const now = () => 1000;
        const service = new PersistentCodexHandoff(
          authority,
          host,
          journal,
          new Sha256HandoffRequestDigester(),
          2000,
          {
            run: async (preflight, effect) => {
              await preflight();
              return effect();
            },
          },
          now,
        );
        async function connect() {
          const loaded = (await store.loadExisting())!;
          const resolved = resolveOwnerTaskModel(loaded, { harness: "codex" });
          if (resolved.status !== "ready")
            throw new Error("model selection unavailable");
          return modelBoundHandoff(service, resolved);
        }
        const original = await connect();
        expect(await original.models()).toMatchObject({
          harness: "codex",
          catalogue: { status: "ready", source: "model/list" },
          configured: expect.arrayContaining([
            {
              alias: initialAlias,
              model: originalModel,
              ...(originalEffort === undefined
                ? {}
                : { defaultEffort: originalEffort }),
              available: "yes",
              effortAvailable: true,
            },
          ]),
        });
        expect(calls.every((call) => call.method === "model/list")).toBe(true);
        const firstKey = randomUUID();
        expect(
          await original.create({
            key: firstKey,
            workspaceId: "workspace",
            projectId: "project",
            message: "First fixture task",
          }),
        ).toMatchObject({ status: "dispatched", dispatchId: firstKey });
        const first = await journal.read(firstKey);
        expect(first?.modelBinding?.selection).toMatchObject({
          harness: "codex",
          modelAlias: initialAlias,
          model: originalModel,
        });

        // Same executable code, new persisted config. No rebuild or provider call here.
        tasks.harnesses.codex!.models[initialAlias] = {
          model: "replacement-from-json",
          defaultEffort: "xhigh",
        };
        await configuration.seed({ ...snapshot.settings, tasks });
        const edited = await connect();
        const secondKey = randomUUID();
        expect(
          await edited.create({
            key: secondKey,
            workspaceId: "workspace",
            projectId: "project",
            message: "Next fixture task",
          }),
        ).toMatchObject({ status: "dispatched", dispatchId: secondKey });
        const second = await journal.read(secondKey);
        expect(second).toMatchObject({
          model: "replacement-from-json",
          reasoningEffort: "xhigh",
        });
        expect(second?.modelBinding?.configSha256).not.toBe(
          first?.modelBinding?.configSha256,
        );

        expect(await service.status(firstKey)).toMatchObject({
          status: "known",
          dispatchId: firstKey,
          turnStatus: "completed",
        });
        expect((await journal.read(firstKey))?.modelBinding).toEqual(
          first?.modelBinding,
        );
        const continuationKey = randomUUID();
        const continuationRequest = {
          key: continuationKey,
          dispatchId: firstKey,
          message: "Continue original fixture task",
        };
        const continued = await edited.continue(continuationRequest);
        expect(continued).toMatchObject({
          status: "dispatched",
          dispatchId: continuationKey,
        });
        expect(await edited.continue(continuationRequest)).toEqual(continued);
        const continuation = await journal.read(continuationKey);
        expect(continuation?.continuedFrom).toBe(firstKey);
        expect(continuation?.continuationVerified).toBe(true);
        expect(continuation?.threadId).toBe(first?.threadId);
        expect(continuation?.modelBinding).toEqual(first?.modelBinding);
        expect(await service.status(continuationKey)).toMatchObject({
          status: "known",
          dispatchId: continuationKey,
          turnStatus: "completed",
        });
        const turns = calls.filter((call) => call.method === "turn/start");
        expect(turns).toHaveLength(3);
        expect(turns[0]?.params.model).toBe(originalModel);
        expect(turns[1]?.params.model).toBe("replacement-from-json");
        if (originalEffort === undefined) {
          expect(turns[0]?.params).not.toHaveProperty("effort");
        } else {
          expect(turns[0]?.params.effort).toBe(originalEffort);
        }
        expect(turns[1]?.params.effort).toBe("xhigh");
        expect(turns[2]?.params.threadId).toBe(first?.threadId);
        expect(turns[2]?.params.model).toBe(originalModel);
        if (originalEffort === undefined) {
          expect(turns[2]?.params).not.toHaveProperty("effort");
        } else {
          expect(turns[2]?.params.effort).toBe(originalEffort);
        }
        expect(
          calls.filter((call) => call.method === "thread/start"),
        ).toHaveLength(2);
      } finally {
        await fs.rm(root, { recursive: true, force: true });
      }
    },
  );
});
