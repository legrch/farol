import {
  composerSelectors,
  selectedModelControlPredicate,
  sendControlSelectors,
  stopControlSelectorList,
} from "../selectors";
import { manualDeepTestDraftGuard } from "./draft";
import {
  chatgptTemporaryToggleLabels as temporaryToggleLabels,
  instantModelLabelPattern,
} from "./profile";
import { appSelectionPrelude } from "./selection";

export const MAX_PREPARED_COMPOSER_CHARACTERS = 128 * 1_024;

// Both submission scripts take the page identity the caller validated and
// compare it against the page's own location as their first act: the main
// process cannot check anything between dispatching a script and the script
// running, so the last check before typing or clicking happens in-page.
// Exported for the in-page navigation-guard tests (S35-H2-4), which
// evaluate these exact source strings in `node:vm` against a stub page:
// the guard has to be proven on the bytes that are dispatched, not on a
// paraphrase of them.

export function prepareTaskScript(
  prompt: string,
  expectedHref: string,
  requiredAppName?: string,
  guard?: Readonly<{ deadlineAt: number; budgetMs: number }>,
  manualDeepTest = false,
  relaxUnknownControls = false,
): string {
  // Two bounds, and the script refuses when either is reached. The wall
  // instant (main's Date.now at dispatch plus the time left) also counts the
  // time the script waited in the page's queue before it ran; the budget, a
  // duration on the page's own monotonic clock from the instant the script
  // starts, still holds when the page's wall clock steps backwards while it
  // runs. A forward wall step can only make the script refuse early, which
  // leaves the composer untouched.
  if (
    guard !== undefined &&
    (!Number.isSafeInteger(guard.deadlineAt) ||
      guard.deadlineAt <= 0 ||
      !Number.isFinite(guard.budgetMs) ||
      guard.budgetMs < 0)
  )
    throw new Error("Invalid task preparation deadline");
  const expired = (): string =>
    guard === undefined
      ? ""
      : `if (Date.now() >= ${guard.deadlineAt} || performance.now() - preparationStartedAt >= ${guard.budgetMs}) return { ready: false };`;
  return `(() => {
    ${guard === undefined ? "" : `const preparationStartedAt = performance.now(); ${expired()}`}
    const expectedHref = ${JSON.stringify(expectedHref)};
    if (location.href !== expectedHref) return { navigated: true };
    const prompt = ${JSON.stringify(prompt)};
    ${requiredAppName ? appSelectionPrelude(requiredAppName) : ""}
    ${requiredAppName ? 'if (appSelection().state !== "bound") return { appSelectionLost: true };' : ""}
    ${manualDeepTest && requiredAppName ? manualDeepTestDraftGuard("", undefined, "initial", undefined, relaxUnknownControls) : ""}
    ${
      manualDeepTest && requiredAppName
        ? `const manualInitialText = manualText;
    if (manualInitialText.length + prompt.length > ${MAX_PREPARED_COMPOSER_CHARACTERS}) return { draftPresent: true };`
        : ""
    }
    const visible = (element) => {
      if (!(element instanceof HTMLElement)) return false;
      const style = getComputedStyle(element);
      const box = element.getBoundingClientRect();
      return style.display !== "none" && style.visibility !== "hidden" && box.width > 0 && box.height > 0;
    };
    const composer = [
      ${composerSelectors.map((selector) => `document.querySelector(${JSON.stringify(selector)})`).join(",\n      ")}
    ].find(visible);
    const baselineAssistantCount = document.querySelectorAll('[data-message-author-role="assistant"]').length;
    const baselineUserCount = document.querySelectorAll('[data-message-author-role="user"]').length;
    const baselineMessageIds = [...new Set(
      [...document.querySelectorAll('[data-message-author-role="user"],[data-message-author-role="assistant"]')]
        .map((element) => element.closest('[data-message-id]')?.getAttribute('data-message-id') ?? null)
        .filter((value) => typeof value === 'string' && value.length > 0 && value.length <= 256)
    )].slice(-512);
    if (!(composer instanceof HTMLElement)) {
      return { ready: false, baselineAssistantCount, baselineUserCount, baselineMessageIds };
    }
    ${requiredAppName ? "if (composerDraftText(composer).trim().length > 0) return { draftPresent: true };" : ""}
    ${expired()}
    composer.focus();
    if (composer instanceof HTMLTextAreaElement) {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")?.set;
      if (!setter) return { ready: false, baselineAssistantCount, baselineUserCount };
      setter.call(composer, prompt);
      composer.dispatchEvent(new InputEvent("input", {
        bubbles: true,
        data: prompt,
        inputType: "insertText"
      }));
    } else {
      ${
        requiredAppName
          ? `
      // Editing a live ChatGPT composer by appending a DOM node bypasses its
      // editor state and can detach the selected app on the next render.
      const range = document.createRange();
      const selection = document.getSelection();
      if (!selection || typeof document.execCommand !== "function") {
        return { ready: false, baselineAssistantCount, baselineUserCount, baselineMessageIds };
      }
      range.selectNodeContents(composer);
      range.collapse(false);
      selection.removeAllRanges();
      selection.addRange(range);
      if (!document.execCommand("insertText", false, prompt)) {
        return { ready: false, baselineAssistantCount, baselineUserCount, baselineMessageIds };
      }
      `
          : `
      composer.replaceChildren(document.createTextNode(prompt));
      composer.dispatchEvent(new InputEvent("input", {
        bubbles: true,
        data: prompt,
        inputType: "insertText"
      }));`
      }
    }
    ${
      manualDeepTest && requiredAppName
        ? `{
      if (appSelection().state !== "bound") return { appSelectionLost: true };
      ${manualDeepTestDraftGuard("", undefined, "exact", "manualInitialText + prompt", relaxUnknownControls)}
      return { ready: true, baselineAssistantCount, baselineUserCount, baselineMessageIds, preparedComposerText: manualText };
    }`
        : ""
    }
    return { ready: true, baselineAssistantCount, baselineUserCount, baselineMessageIds };
  })()`;
}

export function activateTaskScript(
  expectedHref: string,
  requiredAppName?: string,
  requireTemporaryInstant = false,
  requireOrdinaryInstant = false,
  manualDeepTestPrompt?: string,
  explicitConnectionCheck = false,
): string {
  return `(() => {
    const expectedHref = ${JSON.stringify(expectedHref)};
    if (location.href !== expectedHref) return { navigated: true };
    ${
      requireTemporaryInstant
        ? `if (new URL(location.href).searchParams.get("temporary-chat") !== "true" ||
      // Exactly one model control, showing Instant. The ordinary task routes
      // refuse a page without one; the connection check does not use this.
      ((models) => models.length !== 1 ||
        !new RegExp(${JSON.stringify(instantModelLabelPattern.source)}, "iu").test((models[0].innerText || "").trim()))(
        [...document.querySelectorAll("button")].filter((button) =>
          ${selectedModelControlPredicate}(button) && button.getClientRects().length > 0)))
      return { profileLost: true };`
        : ""
    }
    ${
      requireOrdinaryInstant
        ? `if (new URL(location.href).searchParams.has("temporary-chat") ||
      [...document.querySelectorAll("button")].some((button) =>
        ${JSON.stringify(temporaryToggleLabels)}.includes(button.getAttribute("aria-label")) && button.getClientRects().length > 0) ||
      ((models) => models.length !== 1 ||
        !new RegExp(${JSON.stringify(instantModelLabelPattern.source)}, "iu").test((models[0].innerText || "").trim()))(
        [...document.querySelectorAll("button")].filter((button) =>
          ${selectedModelControlPredicate}(button) && button.getClientRects().length > 0)))
      return { profileLost: true };`
        : ""
    }
    ${requiredAppName ? appSelectionPrelude(requiredAppName) : ""}
    ${requiredAppName ? 'if (appSelection().state !== "bound") return { appSelectionLost: true };' : ""}
    ${manualDeepTestPrompt !== undefined && requiredAppName ? manualDeepTestDraftGuard(manualDeepTestPrompt, undefined, "exact", undefined, explicitConnectionCheck) : ""}
    const visible = (element) => {
      if (!(element instanceof HTMLElement)) return false;
      const style = getComputedStyle(element);
      const box = element.getBoundingClientRect();
      return style.display !== "none" && style.visibility !== "hidden" && box.width > 0 && box.height > 0;
    };
    const send = ${JSON.stringify(sendControlSelectors)}.map((selector) => document.querySelector(selector))
      .find((element) => visible(element) && element instanceof HTMLButtonElement && !element.disabled);
    if (!(send instanceof HTMLButtonElement)) return { activated: false };
    ${manualDeepTestPrompt !== undefined && requiredAppName ? "if (send.form !== manualForm) return { draftPresent: true };" : ""}
    ${explicitConnectionCheck ? `if ([...document.querySelectorAll(${JSON.stringify(stopControlSelectorList)})].some(visible)) return { activated: false };` : ""}
    send.click();
    return { activated: true };
  })()`;
}
