import type { CallLoss, SettingsDocuments, SettingsReply } from "./settings.ts";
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

type Reply = CallLoss &
  SettingsReply &
  Readonly<{ answer?: FolderGuideAnswer }>;
const unknown: Reply = { status: "unknown" };
const foregroundMillis = 180_000;

/** Submit once. After the deadline only an explicit refresh follows the operation. */
export async function followGuide(
  link: Link,
  request: FolderGuideRequest,
): Promise<Reply> {
  const { operationId } = request;
  let expired = false;
  let timer: ReturnType<typeof setTimeout>;
  const timeout = new Promise<Reply>((resolve) => {
    timer = setTimeout(() => {
      expired = true;
      resolve(unknown);
    }, foregroundMillis);
  });

  async function follow(): Promise<Reply> {
    try {
      let reply = await link.ask<FolderGuideAnswer>(
        "computer.folder.guide",
        request as unknown as Json,
        start,
        { effect: true, operationId, timeoutMs: 30_000 },
      );
      if (!reply.answer && reply.status === "refused") return reply;
      if (
        !expired &&
        !reply.answer &&
        reply.status === "unknown" &&
        !reply.gone
      )
        reply = await readGuide(link, operationId);
      while (
        !expired &&
        reply.status === "done" &&
        reply.answer?.operationId === operationId
      ) {
        if (reply.answer.state !== "running") return reply;
        await new Promise<void>((resolve) => setTimeout(resolve, waitMillis));
        if (!expired) reply = await readGuide(link, operationId);
      }
      return unknown;
    } finally {
      // A lost answer may still have left a saved change.
      await link.refresh();
    }
  }

  try {
    return await Promise.race([follow(), timeout]);
  } catch {
    return unknown;
  } finally {
    clearTimeout(timer!);
  }
}
