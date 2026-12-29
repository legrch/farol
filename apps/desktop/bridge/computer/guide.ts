import type { SettingsDocuments, SettingsReply } from "./settings.ts";
import type { FolderGuideAnswer, FolderGuideRequest, Json } from "../wire.ts";

type Link = Pick<SettingsDocuments, "ask" | "refresh">;

const start = { body: "FolderGuideRequest", answer: "FolderGuideAnswer" };
const observe = {
  body: "FolderObserveGuideRequest",
  answer: "FolderGuideAnswer",
};
const waitMillis = 250;

/** A single observation. A missing reply proves nothing about the operation. */
export function readGuide(link: Link, operationId: string) {
  return link.ask<FolderGuideAnswer>(
    "computer.folder.guide.observe",
    { operationId },
    observe,
    { effect: false, timeoutMs: 15_000 },
  );
}

/** Submit once. Progress belongs to this core, even if the first answer was lost. */
export async function followGuide(
  link: Link,
  request: FolderGuideRequest,
): Promise<SettingsReply & Readonly<{ answer?: FolderGuideAnswer }>> {
  const { operationId } = request;
  const read = () => readGuide(link, operationId);
  try {
    let reply = await link.ask<FolderGuideAnswer>(
      "computer.folder.guide",
      request as unknown as Json,
      start,
      { effect: true, operationId, timeoutMs: 30_000 },
    );
    if (!reply.answer && reply.status === "refused") return reply;
    if (!reply.answer && reply.status === "unknown" && !reply.gone)
      reply = await read();
    for (;;) {
      const { answer } = reply;
      if (
        reply.status !== "done" ||
        !answer ||
        answer.operationId !== operationId
      )
        break;
      if (answer.state !== "running") return reply;
      await new Promise<void>((resolve) => setTimeout(resolve, waitMillis));
      reply = await read();
    }
    return {
      status: "unknown",
      answer: {
        status: "unknown",
        state: "unknown",
        operationId,
        reconnected: false,
        leftStopped: false,
      },
    };
  } finally {
    // The operation may have saved a change even when its answer was lost.
    await link.refresh();
  }
}
