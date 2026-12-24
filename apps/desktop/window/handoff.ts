import {
  HandoffCommandSchema,
  type HandoffRefusal,
  type HandoffReply,
  type HandoffView,
} from "../../../src/pkg/ipc/handoff.ts";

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
  /** `task.handoff.stop`, once, under a new operation ID. */
  stop(taskId: string, dispatchId: string): Promise<HandoffRefusal | null>;
}>;

/** Nothing serves coding tasks yet, so the window shows none of it. */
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
