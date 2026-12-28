import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { GoChatBrowserDriver } from "../../apps/desktop/browser/chat.ts";
import type {
  ChatGptPhysicalApi,
  PhysicalBinding,
} from "../../apps/desktop/physical/api.ts";
import {
  buildGoChatResponsesPeer,
  startGoChatResponsesFixture,
} from "./fixtures/go-chat-responses-process.ts";
import {
  validate,
  type BrowserCommand,
  type BrowserNextResult,
  type BrowserPrepare,
  type BrowserVerifySend,
  type Json,
} from "../../apps/desktop/bridge/wire.ts";

// Actual common framing and production Chat services. The physical browser and
// journal are controlled doubles; this does not qualify Electron or a provider.
describe("controlled real-Go Chat peer", () => {
  const directory = mkdtempSync(path.join(tmpdir(), "farol-go-responses-"));
  let executable = "";
  beforeAll(() => {
    executable = buildGoChatResponsesPeer(directory);
  }, 300_000);
  afterAll(() => rmSync(directory, { recursive: true, force: true }));

  it("delivers the first reciprocal Prepare through the strict TypeScript client", async () => {
    const peer = await startGoChatResponsesFixture(executable, "reciprocal");
    let sending: Promise<unknown> | undefined;
    try {
      const handle = await peer.chat.create({
        sessionId: "controlled-reciprocal-session",
        prompt: "Controlled browser transport question",
        selection: peer.selection,
        resolution: peer.resolution,
        required: peer.required,
      });
      const deadline = String(Date.now() + 3000);
      const next = peer.client.request(
        "chat.browser.next",
        { deadlineMillis: deadline },
        { timeoutMs: 4000 },
      );
      // The one progress step is the whole Send: it waits for the page, whose
      // answers arrive on the same pipe.
      sending = peer.chat
        .observe(handle.handleId, String(Date.now() + 10000))
        .catch((error: unknown) => error);
      const outcome = await next;
      expect(outcome.status).toBe("ok");
      expect(validate("BrowserNextResult", outcome.data)).toBe(true);
      const command = (outcome.data as unknown as BrowserNextResult).command!;
      expect(command.kind).toBe("prepare");
      expect(validate("BrowserPrepare", command.body)).toBe(true);
      const input = command.body as unknown as BrowserPrepare;
      const home: PhysicalBinding = {
        phase: "home",
        conversationId: null,
        url: "https://chatgpt.com/",
        viewId: "controlled-view",
        viewGeneration: 1,
        documentGeneration: 1,
        partition: "persist:farol-app-chatgpt",
      };
      const forbidden = async (): Promise<never> => {
        throw new Error("unexpected physical action");
      };
      const api: ChatGptPhysicalApi = {
        prepare: vi.fn<ChatGptPhysicalApi["prepare"]>(
          async (_request, guard) => {
            expect(guard(home)).toBe(true);
            return { state: "prepared", binding: home, readiness: "ready" };
          },
        ),
        verifySend: forbidden,
        send: forbidden,
        observe: forbidden,
        cancel: forbidden,
        dispose: forbidden,
      };
      const driver = new GoChatBrowserDriver({
        lookup: (lease) => ({ lease, api, partition: home.partition }),
        translations: [
          {
            version: "public-controls-v1",
            configSHA256: peer.resolution.configSHA256,
            translationId: peer.resolution.translationId,
            model: [{ value: "controlled-model", literal: "Test model" }],
            effort: [{ value: "low", literal: "Light" }],
            mode: [{ value: "standard", literal: "standard" }],
            connector: [],
          },
        ],
      });
      const preparedReply = await driver.prepare(input);
      const reply = await peer.client.request(
        "chat.browser.reply",
        {
          commandId: command.commandId,
          kind: command.kind,
          body: preparedReply as unknown as Json,
        },
        { operationId: command.commandId, timeoutMs: 3000 },
      );
      expect(reply.status).toBe("ok");
      // The reply was taken for this turn: its check of the Send comes next.
      const following = await peer.client.request(
        "chat.browser.next",
        { deadlineMillis: String(Date.now() + 3000) },
        { timeoutMs: 4000 },
      );
      expect(following.data).toMatchObject({
        command: {
          kind: "verify-send",
          body: {
            binding: {
              lease: {
                identity: { operationId: handle.binding.operationId },
              },
            },
          },
        },
      });
      // A check of another intent ends the call: nothing is sent.
      const check = (following.data as unknown as { command: BrowserCommand })
        .command;
      const asked = check.body as unknown as BrowserVerifySend;
      const unseen = { source: "unknown", value: "", literal: "" } as const;
      const refused = await peer.client.request(
        "chat.browser.reply",
        {
          commandId: check.commandId,
          kind: check.kind,
          body: {
            verification: {
              binding: asked.binding,
              pinned: asked.requested,
              required: asked.required,
              observed: {
                model: unseen,
                effort: unseen,
                mode: unseen,
                connector: unseen,
                observedAtMillis: String(Date.now()),
              },
              previousUserTurnId: asked.previousUserTurnId,
              previousReplyId: asked.previousReplyId,
              intentDigest: "0".repeat(64),
              evidenceId: "crossed",
            },
          } as unknown as Json,
        },
        { operationId: check.commandId, timeoutMs: 3000 },
      );
      expect(refused.status).toBe("ok");
      expect(await sending).toMatchObject({ state: "unknown" });
      expect(api.prepare).toHaveBeenCalledTimes(1);
    } finally {
      const receipt = await peer.close();
      await sending;
      expect(receipt.physicalSendAttempts).toBe(0);
    }
  });
  for (const scenario of ["text", "lost-send-reply"] as const) {
    it(`${scenario}: preserves Send meaning across the real typed bridge`, async () => {
      const peer = await startGoChatResponsesFixture(executable, scenario);
      try {
        const handle = await peer.chat.create({
          sessionId: "controlled-http-session",
          prompt: "Controlled transport question",
          selection: peer.selection,
          resolution: peer.resolution,
          required: peer.required,
        });
        const deadline = String(Date.now() + 10000);
        // The first progress sends, and only a later one looks at the page.
        await peer.chat.observe(handle.handleId, deadline);
        if (scenario === "text") {
          await peer.chat.observe(handle.handleId, deadline);
          await peer.chat.observe(handle.handleId, deadline);
          const { frames } = await peer.chat.events(handle.handleId, "0");
          expect(
            frames.some(
              (frame) =>
                frame.kind === "response.output_text.delta" &&
                JSON.stringify(frame.data).includes("First segment."),
            ),
          ).toBe(true);
          expect(
            frames.some((frame) => frame.kind === "response.completed"),
          ).toBe(false);
        } else {
          const { frames } = await peer.chat.events(handle.handleId, "0");
          expect(frames.some((frame) => frame.kind === "response.failed")).toBe(
            true,
          );
          expect(
            frames.some((frame) => frame.kind === "response.completed"),
          ).toBe(false);
          expect((await peer.chat.state(handle)).phase).toBe("unknown");
          await peer.chat.observe(handle.handleId, deadline);
        }
      } finally {
        const receipt = await peer.close();
        expect(receipt.serverEOF).toBe(true);
        expect(receipt.physicalSendAttempts).toBe(1);
        expect(receipt.acceptedSubmissions).toBe(1);
        expect(receipt.methods["chat.conversation.create"]).toEqual({
          attempts: 1,
          known: 1,
        });
        const steps = scenario === "text" ? 3 : 2;
        expect(receipt.methods["chat.conversation.observe"]).toEqual({
          attempts: steps,
          known: steps,
        });
        expect(receipt.commits.dispatch).toBe(1);
        expect(receipt.observations).toBe(scenario === "text" ? 2 : 0);
      }
    });
  }
});
