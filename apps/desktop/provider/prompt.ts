import { record } from "./shape";

// What a Codex request may ask the provider to type into the task's ChatGPT
// conversation: the user messages of this turn only, behind any trusted
// context, within the prompt budget. The host's checkpoint marker is lent by
// the caller, so this reads nothing from the chat module.

export const MAX_PROMPT_CHARACTERS = 128 * 1_024;

// An image or a file has no text to type. The conversation is told, so that it
// does not answer as if it had seen it.
const UNDELIVERED =
  "[Farol: an attachment of this message was not delivered. Only its text reached this conversation.]";
const LEFT_OUT =
  "[Farol: an earlier message did not fit into this turn and was left out here.]";

function textFromContent(content: unknown): string[] {
  if (typeof content === "string") return [content];
  if (!Array.isArray(content)) return [];
  const texts = content.flatMap((part) => {
    if (!record(part) || typeof part.text !== "string") return [];
    return [part.text];
  });
  return texts.length < content.length ? [...texts, UNDELIVERED] : texts;
}

export function promptFromInput(
  input: string | readonly unknown[],
  trustedContext: string | null,
  checkpointPrefix: string,
): string | null {
  if (typeof input === "string") {
    const prompt = trustedContext ? `${trustedContext}\n\n${input}` : input;
    return prompt.length <= MAX_PROMPT_CHARACTERS ? prompt : null;
  }
  // The host resends its whole history with every turn, while the task's
  // ChatGPT conversation already holds everything a previous turn sent. Only
  // the user messages after the last item the conversation produced (an
  // answer, a tool call or a compaction) are this turn's own.
  let turnStart = input.length;
  while (turnStart > 0) {
    const item = input[turnStart - 1];
    if (!record(item) || item.type !== "message" || item.role !== "user") {
      break;
    }
    turnStart -= 1;
  }
  const messages = input.slice(turnStart).flatMap((item) => {
    if (!record(item) || item.type !== "message") return [];
    if (item.role !== "user") return [];
    const content = textFromContent(item.content);
    return content.length === 0 ||
      content.some((text) => text.includes(checkpointPrefix))
      ? []
      : [content];
  });
  // One note stands where a run of messages was left out.
  const render = (kept: ReadonlySet<number>) =>
    [
      trustedContext,
      ...messages.flatMap((message, index) => {
        if (kept.has(index)) return message;
        return index === 0 || kept.has(index - 1) ? [LEFT_OUT] : [];
      }),
    ]
      .filter((part): part is string => part !== null)
      .join("\n\n");
  // Codex keeps a message the conversation never answered, a refused one too,
  // and sends it again in front of the next. The newest always counts; each
  // earlier one, newest first, is kept if it still fits.
  const kept = new Set([messages.length - 1]);
  for (let index = messages.length - 2; index >= 0; index -= 1) {
    kept.add(index);
    if (render(kept).length > MAX_PROMPT_CHARACTERS) kept.delete(index);
  }
  const prompt = render(kept);
  return prompt.length > 0 && prompt.length <= MAX_PROMPT_CHARACTERS
    ? prompt
    : null;
}
