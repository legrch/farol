import { randomUUID } from "node:crypto";
import {
  HandoffCommandSchema,
  HandoffViewSchema,
  type HandoffRefusal,
  type HandoffReply,
  type HandoffView,
} from "../../../src/pkg/ipc/handoff.ts";
import type { Client } from "../bridge/client.ts";
import { notSent } from "../bridge/errors.ts";
import { validate, type TaskHandoffOwnedList } from "../bridge/wire.ts";

/**
 * What the window needs of the engine and the settings for the coding tasks
 * ChatGPT starts. A change answers null when it was made, or why it was not; a
 * change that throws has an unknown outcome and is never sent again here.
 */
export type HandoffPort = Readonly<{
  view(): Promise<HandoffView>;
  /** Saves the route with the right to control, for 12 hours, replacing any other. */
  allow(workspaceId: string): Promise<HandoffRefusal | null>;
  revoke(): Promise<HandoffRefusal | null>;
  /** `task.owner.stop`, once, under a new operation ID. */
  stop(taskId: string, dispatchId: string): Promise<HandoffRefusal | null>;
}>;

/** The permission of a folder: the engine has no method for it yet. */
export type HandoffSwitches = Readonly<{
  allowed(): Promise<HandoffView["allowed"]>;
  allow: HandoffPort["allow"];
  revoke: HandoffPort["revoke"];
}>;

// The engine's execution of a stop ends before this; the call waits longer.
const stopMillis = 15_000;

/** The port over the engine's owner methods, which ask no switch or grant. */
export function engineHandoff(
  engine: Pick<Client, "request">,
  switches: HandoffSwitches,
): HandoffPort {
  return {
    allow: (workspaceId) => switches.allow(workspaceId),
    revoke: () => switches.revoke(),
    async view() {
      const answer = await engine.request(
        "task.owner.list",
        {},
        { timeoutMs: 5_000 },
      );
      if (
        answer.status !== "ok" ||
        !validate("TaskHandoffOwnedList", answer.data)
      )
        throw new Error("coding tasks could not be read");
      return HandoffViewSchema.parse({
        allowed: await switches.allowed(),
        tasks: (answer.data as unknown as TaskHandoffOwnedList).rows,
      });
    },
    async stop(taskId, dispatchId) {
      let answer;
      try {
        answer = await engine.request(
          "task.owner.stop",
          {
            deadlineMillis: String(Date.now() + stopMillis),
            taskId,
            dispatchId,
          },
          {
            operationId: randomUUID(),
            timeoutMs: stopMillis + 5_000,
            // A slow stop ends this call, never the connection to the engine.
            late: () => {},
          },
        );
      } catch (error) {
        // Nothing was written to the engine.
        if (notSent(error)) return "HANDOFF_REFUSED";
        throw error;
      }
      if (answer.status === "ok") return null;
      if (answer.status === "refused") return "HANDOFF_REFUSED";
      if (answer.status === "unavailable") return "HANDOFF_CODEX_UNAVAILABLE";
      throw new Error("the outcome of the stop is unknown");
    },
  };
}

/** No build lends a port yet, so the window shows none of it. */
export const noHandoff = (): HandoffPort | null => null;

export async function runHandoffCommand(
  port: () => HandoffPort | null,
  accepting: () => boolean,
  value: unknown,
): Promise<HandoffReply> {
  const parsed = HandoffCommandSchema.safeParse(value);
  const selected = port();
  if (!parsed.success || !selected)
    return { ok: false, code: "HANDOFF_UNAVAILABLE" };
  const command = parsed.data;
  // Turning off and stopping only narrow what runs, so they pass at any time.
  if (command.kind === "allow" && !accepting())
    return { ok: false, code: "HANDOFF_REFUSED" };
  if (command.kind !== "read") {
    let refusal: HandoffRefusal | null;
    try {
      refusal = await (command.kind === "allow"
        ? selected.allow(command.workspaceId)
        : command.kind === "revoke"
          ? selected.revoke()
          : selected.stop(command.taskId, command.dispatchId));
    } catch {
      return { ok: false, code: "HANDOFF_OUTCOME_UNKNOWN" };
    }
    if (refusal) return { ok: false, code: refusal };
  }
  try {
    return { ok: true, view: await selected.view() };
  } catch {
    return { ok: false, code: "HANDOFF_UNREAD" };
  }
}
