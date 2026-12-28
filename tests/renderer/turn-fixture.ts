import { vi } from "vitest";
import type { RendererFacade } from "../../apps/desktop/renderer/contract/facade";
import type { WindowSnapshot } from "../../apps/desktop/renderer/contract/snapshot";

export const turn = {
  handleId: "handle",
  cursor: "3",
  followReady: true,
  result: { resultId: "result", acknowledged: false },
};
export const turnBase = { operationId: "operation", handleId: "handle" };

/** A window that holds one conversation and answers every command applied. */
export function turnFixture(view: object = turn, over: object = {}) {
  const snapshot = {
    status: "current",
    buildId: "build",
    intents: {},
    configuration: {
      status: "ready",
      settings: {
        revision: 1,
        setup: { chatgpt: {} },
        computer: {},
        connectors: { secureMcp: {} },
      },
    },
    readConversation: {
      operationId: "operation",
      buildId: "build",
      revision: 1,
      turns: [{ view, text: "" }],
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
  const sending = () => void log.push("sending");
  return { facade, snapshot, configure, sending, log };
}
