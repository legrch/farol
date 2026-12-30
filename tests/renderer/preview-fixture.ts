import { published } from "../fixtures/steps";
import { settings } from "./fixture";
import { guidedSettingsFixture } from "../fixtures/guided-onboarding";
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
  const saved = settings();
  const guided = guidedSettingsFixture();
  const folder = guided.computer.workspaces[0]!;
  folder.workspaceId = workspaceId;
  folder.accessCheck!.buildId = "build";
  saved.computer.workspaces = [folder];
  const verified = {
    ...guided.setup.computer.verified!,
    workspaceId,
    buildId: "build",
  };
  saved.setup.computer.verified = verified;
  saved.setup.computer.reachable = "reachable";
  saved.setup.chatgpt.verified = verified;
  saved.setup.chatgpt.reachable = "reachable";
  let snapshot = {
    status: "current",
    buildId: "build",
    intents: {},
    evidence: null,
    readPreview: null,
    readConversation: null,
    configuration: published(saved, "build"),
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
