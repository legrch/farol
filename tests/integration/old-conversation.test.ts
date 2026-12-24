import { randomUUID } from "node:crypto";
import {
  mkdtempSync,
  mkdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterAll, describe, expect, it } from "vitest";

import { RetainedConversationBridge } from "../../apps/desktop/bridge/retained";
import { createRetainedConversation } from "../../apps/desktop/chat/retained";
import { createChatGptSession } from "../../apps/desktop/chat/session";
import { deepFixture } from "../support/deep-test-fixture";
import { startSettingsCore, stopSettingsCore } from "../support/rules";

// A conversation an earlier release left that no window can clear, read at the
// start by the real engine, and the Full check beside it. The page is scripted.
const directories: string[] = [];
afterAll(() => {
  for (const directory of directories)
    rmSync(directory, { recursive: true, force: true });
});

// The whole file as release 0.5.34 writes it: two spaces, a final newline, the
// folder and the file closed to others.
const written = `${JSON.stringify(
  {
    schema: 1,
    state: "unresolved",
    operationId: "7d9a9a52-5d7c-4d6b-9d1e-0c9c5a0f4a11",
    conversationUrl: null,
    reason: "CHATGPT_CONVERSATION_URL_UNAVAILABLE",
    updatedAt: "2026-11-24T10:00:00.123Z",
  },
  null,
  2,
)}\n`;

async function launch(record: string) {
  const state = mkdtempSync(path.join(os.tmpdir(), "farol-old-conversation-"));
  directories.push(state);
  const folder = path.join(state, "chatgpt-conversation");
  const file = path.join(folder, "chatgpt-conversation.json");
  mkdirSync(folder, { mode: 0o700 });
  writeFileSync(file, record, { mode: 0o600 });
  const core = await startSettingsCore(state);
  const bridge = new RetainedConversationBridge(core.client);
  const retained = createRetainedConversation(() => bridge);
  // What the start does before it opens the page.
  const address = await retained.recover(null);
  const session = createChatGptSession({
    retainedConversation: retained,
    goReadonlyConversation: () => null,
    directChatStart: () => null,
    configurationFailure: (error: string) => ({ ok: false, error }),
  } as never);
  return { core, file, retained, address, session };
}

describe.each([
  {
    name: "unresolved",
    record: written,
    view: "review_required",
    refusal: "CHATGPT_CONVERSATION_REVIEW_REQUIRED",
  },
  {
    name: "unreadable",
    record: "",
    view: "unavailable",
    refusal: "CHATGPT_CONVERSATION_STATE_FAILED",
  },
])("a $name conversation of an earlier release", (old) => {
  it("leaves the Full check to run and stays on disk", async () => {
    const started = await launch(old.record);
    try {
      expect(started.retained.view()).toBe(old.view);
      expect(started.address).toBeNull();
      // A task that would continue the conversation is still refused.
      expect(started.session.admissionFailure()).toEqual({
        ok: false,
        error: old.refusal,
      });
      const check = await deepFixture();
      expect(await check.run(randomUUID())).toMatchObject({
        ok: true,
        evidence: { state: "send_requested" },
      });
      expect(check.send).toHaveBeenCalledTimes(1);
      expect(readFileSync(started.file, "utf8")).toBe(old.record);
    } finally {
      await stopSettingsCore(started.core);
    }
  });
});
