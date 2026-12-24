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
  "[Farol: earlier messages that did not fit into this one were left out.]";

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
  const from = (first: number) =>
    [
      trustedContext,
      first > 0 ? LEFT_OUT : null,
      ...messages.slice(first).flat(),
    ]
      .filter((part): part is string => part !== null)
      .join("\n\n");
  // Codex keeps a message the conversation never answered, a refused one too,
  // and sends it again in front of the next. The newest always counts.
  let first = 0;
  while (
    first < messages.length - 1 &&
    from(first).length > MAX_PROMPT_CHARACTERS
  )
    first += 1;
  const prompt = from(first);
  return prompt.length > 0 && prompt.length <= MAX_PROMPT_CHARACTERS
    ? prompt
    : null;
}
