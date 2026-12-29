import { composerSelectorList } from "../selectors";
import { appSelectionPrelude } from "./selection";

// Read-only. "held" when the current composer holds anything the owner could
// lose by leaving the page: typed text, a staged attachment or file. A page
// without a composer, a signed-out one for instance, holds nothing, unless a
// composer that is not shown keeps a text or a file. Ping asks this before it
// navigates anywhere, and never types over or clears what it finds.
export function composerHoldsContentProbe(appName: string): string {
  return `(() => {
    ${appSelectionPrelude(appName)}
    if (!(findComposer() instanceof HTMLElement)) {
      const typed = [...document.querySelectorAll(${JSON.stringify(composerSelectorList)})]
        .some((element) => (element.value || element.textContent || '').trim() !== '');
      const staged = [...document.querySelectorAll('input[type="file"]')]
        .some((element) => element.files && element.files.length > 0);
      return typed || staged ? 'held' : 'clean';
    }
    ${draftGuard("", "return 'held';")}
    return 'clean';
  })()`;
}

// ChatGPT renames its composer controls, so a control that is not known is no
// draft. Text, files, attachments and pictures are.
export function draftGuard(
  expectedText: string,
  refusal = "return { draftPresent: true };",
  mode: "initial" | "exact" = "initial",
  expectedExpression?: string,
): string {
  return `
    const manualComposer = findComposer();
    const manualForm = manualComposer instanceof HTMLElement ? manualComposer.closest('form') : null;
    // The home composer may have no <form> and no file input.
    // Walk up to the toolbar that holds the add-files button and look there.
    const manualScope = manualForm || (manualComposer instanceof HTMLElement ? (() => {
      let node = manualComposer.parentElement;
      for (let depth = 0; node && depth < 8; depth += 1) {
        if (node.querySelector('button,input[type="file"]')) return node;
        node = node.parentElement;
      }
      return manualComposer.parentElement;
    })() : null);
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
    const manualUnknownImage = manualScope ? [...manualScope.querySelectorAll('img,video,audio')]
      .filter(manualVisible).some((element) => !element.closest(selectedSelector)) : true;
    let manualText = composerDraftText(manualComposer);
    if (manualText.trim() === composerPlaceholderText(manualComposer) && composerPlaceholderText(manualComposer) !== "") manualText = "";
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
    if (!(manualComposer instanceof HTMLElement) || !manualScope || manualComposers.length !== 1 || manualComposers[0] !== manualComposer || manualAttachments || manualUnknownImage ||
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
