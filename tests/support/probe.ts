import { publicMarkdownBlock } from "../../apps/desktop/chatgpt/scripts/public/markdown";
import {
  readPublicAssistantMessages,
  publicContentVisible,
} from "../../apps/desktop/chatgpt/scripts/public/turn";
import {
  labelledSignInPattern,
  sendControlSelectors,
  stopControlSelectors,
} from "../../apps/desktop/chatgpt/scripts/selectors";

const chatGptUsageLimitPattern =
  /(?:usage|message|rate)\s+limit|limit\s+(?:has\s+been\s+)?reached|reached\s+(?:your|the)\s+(?:usage|message|rate)?\s*limit|too\s+many\s+requests/iu;

export function taskProbeScript(
  prompt: string,
  baselineMessageIds: readonly string[],
  output: Readonly<{
    semantic: boolean;
    userId: string | null;
    assistantId: string | null;
  }> = { semantic: false, userId: null, assistantId: null },
  requiredAppName?: string,
): string {
  return `(() => {
    const prompt = ${JSON.stringify(prompt)};
    const output = ${JSON.stringify(output)};
    const markdown = ${publicMarkdownBlock.toString()};
    const readMessages = ${readPublicAssistantMessages.toString()};
    const contentVisible = ${publicContentVisible.toString()};
    const baselineMessageIds = new Set(${JSON.stringify(baselineMessageIds)});
    const requiredAppName = ${JSON.stringify(requiredAppName ?? null)};
    const usageLimitPattern = new RegExp(${JSON.stringify(chatGptUsageLimitPattern.source)}, ${JSON.stringify(chatGptUsageLimitPattern.flags)});
    const visible = (element) => {
      if (!contentVisible(element)) return false;
      const box = element.getBoundingClientRect();
      return box.width > 0 && box.height > 0;
    };
    const messages = [...document.querySelectorAll('[data-message-author-role="user"],[data-message-author-role="assistant"]')];
    const assistants = messages.filter((element) => element.getAttribute('data-message-author-role') === 'assistant');
    const messageId = (element) => element?.closest('[data-message-id]')?.getAttribute('data-message-id') ?? null;
    const users = messages.filter((element) => element.getAttribute('data-message-author-role') === 'user');
    const candidates = users.filter((element) => {
      const id = messageId(element);
      if (!(output.semantic ? contentVisible(element) : visible(element)) || id === null) return false;
      // A retained identity wins over repeated text during resumed observation.
      // Before correlation, preserve onboarding's exact app-prefixed prompt form.
      if (output.userId !== null) return id === output.userId;
      if (baselineMessageIds.has(id)) return false;
      const rendered = (element.innerText || '').trim();
      if (rendered === prompt.trim()) return true;
      // App chips may be represented differently in textContent and innerText.
      // This extra form is scoped to the exact app required by this route.
      const appRendered = (element.textContent || rendered).trim();
      return requiredAppName !== null && appRendered.startsWith(requiredAppName) &&
        appRendered.slice(requiredAppName.length).trim() === prompt.trim();
    });
    if (candidates.length > 1) throw new Error("CHATGPT_PUBLIC_USER_AMBIGUOUS");
    const currentUser = candidates[0] ?? null;
    const turnUserId = messageId(currentUser);
    let currentAssistant = null;
    const turnAssistants = [];
    if (currentUser && turnUserId !== null) {
      const userIndex = messages.indexOf(currentUser);
      for (const element of messages.slice(userIndex + 1)) {
        const role = element.getAttribute('data-message-author-role');
        if (role === 'user') break;
        if (role !== 'assistant' || !(output.semantic ? contentVisible(element) : visible(element))) continue;
        const id = messageId(element);
        if (id === null) {
          if (output.semantic) throw new Error("CHATGPT_PUBLIC_SOURCE_UNANCHORED");
          continue;
        }
        const parentId = element.closest('[data-parent-message-id]')?.getAttribute('data-parent-message-id') ?? null;
        if (!output.semantic && parentId !== null && parentId !== turnUserId) continue;
        turnAssistants.push(element);
        currentAssistant ??= element;
      }
    }
    const turnAssistantId = turnUserId === null ? null : (output.semantic ? output.assistantId ?? messageId(currentAssistant) : messageId(currentAssistant));
    const explicitSignIn = [
      document.querySelector('[data-testid="login-button"]'),
      document.querySelector('a[href*="/auth/login"]'),
      document.querySelector('button[name="login"]')
    ].some(visible);
    const labelledSignIn = [...document.querySelectorAll("a,button")]
      .some((element) => visible(element) && ${labelledSignInPattern}.test((element.textContent || "").trim()));
    const busy = ${JSON.stringify([...stopControlSelectors])}
      .map((selector) => document.querySelector(selector)).some(visible);
    const sendVisible = ${JSON.stringify(sendControlSelectors)}.map((selector) => document.querySelector(selector)).some(visible);
    const errors = [
      document.querySelector('[data-testid="conversation-turn-error"]'),
      document.querySelector('[data-testid="network-error"]'),
      document.querySelector('[data-testid="usage-limit-message"]'),
      document.querySelector('[data-testid="rate-limit-error"]'),
      ...document.querySelectorAll('[role="alert"]')
    ].filter(visible);
    const usageLimited = errors.some((element) =>
      usageLimitPattern.test((element.textContent || "").trim())
    );
    const errorVisible = errors.length > 0;
    const publicMessages = output.semantic && currentUser ? readMessages(turnAssistants, contentVisible, markdown, visible) : null;
    const assistantText = !output.semantic && currentAssistant instanceof HTMLElement ? currentAssistant.innerText : "";
    return {
      ...(publicMessages ? {publicFrame: {
        userId: turnUserId,
        messages: publicMessages,
        terminal: publicMessages.length > 0 && publicMessages.every((message) => message.complete) &&
          publicMessages.at(-1).channel === "answer" && !busy && sendVisible
      }} : {}),
      assistantCount: assistants.length,
      assistantCharacters: assistantText.length,
      assistantText,
      userCount: document.querySelectorAll('[data-message-author-role="user"]').length,
      turnUserId,
      turnAssistantId,
      busy,
      sendVisible,
      signInVisible: explicitSignIn || labelledSignIn,
      errorVisible,
      errorKind: usageLimited ? "usage_limited" : errorVisible ? "generic" : "none"
    };
  })()`;
}
