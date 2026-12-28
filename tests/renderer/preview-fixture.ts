import { vi } from "vitest";
import type { RendererFacade } from "../../apps/desktop/renderer/contract/facade";
import type { WindowSnapshot } from "../../apps/desktop/renderer/contract/snapshot";

export const workspaceId = "workspace";
export const prepareIntention = `chat-readonly:prepare:${workspaceId}:1:0`;
export const value = {
  kind: "chatgpt.readonly-task-preview",
  operationId: "operation",
  workspaceId,
  sendAvailable: true,
};
export const bound = `${prepareIntention}:operation`;

/** The retained preview, with the account in the given state. */
export const retained = (account?: "observed" | "approved") => ({
  prepareIntention,
  evidenceIntention: prepareIntention,
  buildId: "build",
  revision: 1,
  value: account
    ? { ...value, account: { state: account, confirmationId: "confirmation" } }
    : value,
});
export const applied = {
  [prepareIntention]: { id: prepareIntention, state: "applied" },
};

/** A window with one verified folder; it answers every command applied. */
export function previewFixture(over: object = {}) {
  let snapshot = {
    status: "current",
    buildId: "build",
    intents: {},
    evidence: null,
    readPreview: null,
    readConversation: null,
    configuration: {
      status: "ready",
      settings: {
        revision: 1,
        setup: {
          chatgpt: { verified: {} },
          computer: { verified: { workspaceId, configRevision: 1 } },
        },
        computer: {
          generation: 1,
          workspaces: [
            {
              workspaceId,
              access: "read",
              rootIdentity: { device: "1", inode: "2" },
              accessCheck: {
                buildId: "build",
                computerGeneration: 1,
                rootIdentity: { device: "1", inode: "2" },
              },
            },
          ],
        },
        connectors: { secureMcp: {} },
      },
    },
    ...over,
  } as unknown as WindowSnapshot;
  const log: string[] = [];
  const configure = vi.fn(async (_command: unknown, _intention: string) => {
    log.push("sent");
    return { id: "i", state: "applied" as const, code: null };
  });
  const facade = {
    getSnapshot: () => snapshot,
    configure,
  } as unknown as RendererFacade;
  return {
    facade,
    configure,
    log,
    sending: () => void log.push("sending"),
    become: (next: object) => {
      snapshot = { ...snapshot, ...next };
    },
  };
}
