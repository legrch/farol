import { composerSelectorList } from "../selectors";
import { appSelectionPrelude } from "./selection";

// Read-only. "held" when the current composer holds anything the owner could
// lose by leaving the page (typed text, a staged attachment or file), or cannot
// be read as empty; "clean" otherwise. The connection check asks this before
// it navigates anywhere, and never again types over or clears what it finds.
export function composerHoldsContentProbe(appName: string): string {
  return `(() => {
    ${appSelectionPrelude(appName)}
    ${manualDeepTestDraftGuard("", "return 'held';", "initial", undefined, true)}
    return 'clean';
  })()`;
}

export function manualDeepTestDraftGuard(
  expectedText: string,
  refusal = "return { draftPresent: true };",
  mode: "initial" | "exact" = "initial",
  expectedExpression?: string,
  // Connection Ping must survive ChatGPT renaming composer chrome. Draft text,
  // attachments and a missing composer still refuse. Deep test stays strict.
  relaxUnknownControls = false,
): string {
  return `
    const manualComposer = findComposer();
    const manualForm = manualComposer instanceof HTMLElement ? manualComposer.closest('form') : null;
    // Ping may run on the home composer, which has no <form> and no file input.
    // Walk up to the toolbar that holds the add-files button and look there.
    const manualShell = manualForm || ${
      relaxUnknownControls
        ? `(manualComposer instanceof HTMLElement ? (() => {
      let node = manualComposer.parentElement;
      for (let depth = 0; node && depth < 8; depth += 1) {
        if (node.querySelector('button,input[type="file"]')) return node;
        node = node.parentElement;
      }
      return manualComposer.parentElement;
    })() : null)`
        : "null"
    };
    const manualScope = ${relaxUnknownControls ? "manualShell" : "manualForm"};
    const manualVisible = (element) => {
      if (!(element instanceof HTMLElement)) return false;
      const style = getComputedStyle(element), box = element.getBoundingClientRect();
      return style.display !== 'none' && style.visibility !== 'hidden' && box.width > 0 && box.height > 0;
    };
    const manualInputs = manualScope ? [...document.querySelectorAll('input[type="file"]')]
      .filter((element) => manualScope.contains(element) || element.form === manualForm) : [];
    const manualComposers = [...new Set(document.querySelectorAll(${JSON.stringify(composerSelectorList)}))].filter(manualVisible);
    const manualAttachments = manualScope ? [...manualScope.querySelectorAll(
      '[data-testid="attachment-preview"],[data-testid="composer-attachment"],[data-testid*="file-chip"],[data-testid*="attachment-chip"]'
    )].some(manualVisible) || [...manualScope.querySelectorAll('[aria-label]')].some((element) =>
      manualVisible(element) && /remove file|remove attachment|удалить файл|удалить вложение/iu.test(element.getAttribute('aria-label') || '')) : true;
    const manualAllowedLabels = new Set(['Add files', 'Add files and more', 'Select ChatGPT model', 'Thinking effort', 'Reasoning effort', 'Dictate', 'Start Voice', 'Start voice mode', 'Start Voice Mode', 'Start voice conversation', 'Expand', 'Send prompt', 'Send message', 'Send', 'Добавить файлы', 'Добавить файлы и другое', 'Выбрать модель ChatGPT', 'Уровень рассуждения', 'Уровень усилий рассуждения', 'Диктовка', 'Диктовать', 'Начать голосовой режим', 'Начать голосовой разговор', 'Развернуть', 'Отправить', 'Отправить сообщение', 'Отправить запрос']);
    const manualControlSelector = 'button,[role="button"],input[type="button"],input[type="submit"]';
    const manualUnknownControls = ${
      relaxUnknownControls
        ? "false"
        : `manualForm ? [...new Set([
      ...manualForm.querySelectorAll(manualControlSelector),
      ...[...document.querySelectorAll(manualControlSelector)].filter((element) => element.form === manualForm)
    ])]
      .filter(manualVisible).some((element) =>
        !element.closest(selectedSelector) &&
        element.getAttribute('data-testid') !== 'send-button' &&
        !manualAllowedLabels.has(element.getAttribute('aria-label'))) : true`
    };
    const manualUnknownImage = manualScope ? [...manualScope.querySelectorAll('img,video,audio')]
      .filter(manualVisible).some((element) => !element.closest(selectedSelector)) : true;
    let manualText = composerDraftText(manualComposer);
    ${
      relaxUnknownControls
        ? `if (manualText.trim() === composerPlaceholderText(manualComposer) && composerPlaceholderText(manualComposer) !== "") manualText = "";`
        : ""
    }
    const manualExpected = ${expectedExpression ?? JSON.stringify(expectedText)};
    if (manualComposer instanceof HTMLElement && !(manualComposer instanceof HTMLTextAreaElement) &&
        appSelectionFor(manualComposer).state === 'bound') {
      const liveLinks = [...manualComposer.querySelectorAll('a[href*="/plugins/plugin_asdk_app_"]')]
        .filter((link) => appElementVisible(link) && normalizedLabel(link) === requiredAppName);
      if (liveLinks.length === 1) {
        const clone = manualComposer.cloneNode(true);
        if (clone instanceof HTMLElement) {
          for (const marker of clone.querySelectorAll(selectedSelector)) marker.remove();
          const clonedLinks = [...clone.querySelectorAll('a[href*="/plugins/plugin_asdk_app_"]')]
            .filter((link) => normalizedLabel(link) === requiredAppName);
          if (clonedLinks.length === 1) clonedLinks[0].remove();
          if (clonedLinks.length <= 1) manualText = clone.innerText || clone.textContent || '';
        }
      }
    }
    if (!(manualComposer instanceof HTMLElement) || !manualScope || manualComposers.length !== 1 || manualComposers[0] !== manualComposer || ${relaxUnknownControls ? "false" : "manualInputs.length === 0"} || manualAttachments || manualUnknownControls || manualUnknownImage ||
        manualInputs.some((input) => !(input instanceof HTMLInputElement) || !input.files || input.files.length > 0) ||
        ${
          mode === "initial"
            ? `!(manualText === '' || (
          manualComposer instanceof HTMLElement && !(manualComposer instanceof HTMLTextAreaElement) &&
          appSelectionFor(manualComposer).state === 'bound' &&
          [...manualComposer.querySelectorAll(selectedSelector + ',a[href*="/plugins/plugin_asdk_app_"]')]
            .some((element) => appElementVisible(element)) && manualText.trim() === ''
        ))`
            : "manualText !== manualExpected"
        })
      ${refusal}
  `;
}
