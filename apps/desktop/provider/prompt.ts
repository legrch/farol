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

const TYPED_THREADS = 256;
const TYPED_PER_THREAD = 64;

// The user messages, by the host's item id, that the ChatGPT conversation of a
// thread is known to hold. They belong to that conversation: in another one
// nothing is held. In memory: after a restart a message the host sends again is
// typed again.
export class TypedMessages {
  private readonly threads = new Map<
    string,
    Readonly<{ conversation: string; ids: Set<string> }>
  >();

  of(thread: string, conversation: string | null): ReadonlySet<string> {
    const held = this.threads.get(thread);
    return held && held.conversation === conversation ? held.ids : new Set();
  }

  confirm(
    thread: string,
    conversation: string | null,
    ids: readonly string[],
  ): void {
    if (conversation === null || ids.length === 0) return;
    const before = this.threads.get(thread);
    const held =
      before?.conversation === conversation
        ? before
        : { conversation, ids: new Set<string>() };
    // The least recently confirmed thread and message make room.
    this.threads.delete(thread);
    this.threads.set(thread, held);
    for (const id of ids) held.ids.add(id);
    for (const id of held.ids) {
      if (held.ids.size <= TYPED_PER_THREAD) break;
      held.ids.delete(id);
    }
    for (const name of this.threads.keys()) {
      if (this.threads.size <= TYPED_THREADS) break;
      this.threads.delete(name);
    }
  }
}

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
  // What the conversation already holds, and where to say what this prompt
  // carries, by the host's item ids.
  typed: Readonly<{
    held?: ReadonlySet<string>;
    carries?: (ids: readonly string[]) => void;
  }> = {},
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
  const pending = input.slice(turnStart).flatMap((item) => {
    if (!record(item) || item.type !== "message") return [];
    if (item.role !== "user") return [];
    const content = textFromContent(item.content);
    return content.length === 0 ||
      content.some((text) => text.includes(checkpointPrefix))
      ? []
      : [{ content, id: typeof item.id === "string" ? item.id : null }];
  });
  // A message of a failed turn comes again under its id. One the conversation
  // is known to hold is not typed twice; the newest is, when nothing else is
  // left.
  const unheld = pending.filter(
    ({ id }) => id === null || !typed.held?.has(id),
  );
  const own = unheld.length > 0 ? unheld : pending.slice(-1);
  const messages = own.map(({ content }) => content);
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
  if (prompt.length === 0 || prompt.length > MAX_PROMPT_CHARACTERS) return null;
  typed.carries?.(
    own.flatMap(({ id }, index) =>
      id !== null && kept.has(index) ? [id] : [],
    ),
  );
  return prompt;
}
