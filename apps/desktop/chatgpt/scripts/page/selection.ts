import {
  composerSelectors,
  sendControlSelectors,
  stopControlSelectors,
} from "../selectors";

export function appSelectionPrelude(appName: string): string {
  return `
    const requiredAppName = ${JSON.stringify(appName)};
    const appElementVisible = (element) => {
      if (!(element instanceof HTMLElement)) return false;
      const style = getComputedStyle(element);
      const box = element.getBoundingClientRect();
      return style.display !== "none" && style.visibility !== "hidden" && box.width > 0 && box.height > 0;
    };
    // ChatGPT may keep a hidden composer beside the one in use.
    const findComposer = () => ${JSON.stringify(composerSelectors)}
      .flatMap((selector) => [...document.querySelectorAll(selector)])
      .find(appElementVisible);
    const selectedSelector = [
      '[data-testid="composer-app-chip"]',
      '[data-testid*="app-mention"]',
      '[data-testid*="connector-chip"]',
      '[data-prompt-link-href^="app://asdk_app_"]'
    ].join(",");
    const normalizedLabel = (element) => {
      const raw = (
        element.getAttribute("data-app-name") ||
        element.getAttribute("aria-label") ||
        element.textContent ||
        ""
      ).trim();
      return raw
        .replace(/^(?:remove|удалить)\\s+/iu, "")
        .replace(/^app:\\s*/iu, "")
        .replace(/^@/u, "")
        .replace(/\\s+button$/iu, "")
        .trim();
    };
    const exactPickerOption = (option) => {
      if (!(option instanceof HTMLElement) || !appElementVisible(option)) return false;
      // An app may be named like the Send button.
      if (option.closest(${JSON.stringify([...sendControlSelectors, ...stopControlSelectors, '[type="submit"]'].join(","))})) return false;
      if (normalizedLabel(option) === requiredAppName) return true;
      // ChatGPT's picker puts the app description in the option's text.
      // Require a separately rendered exact title, never a text prefix.
      return [...option.querySelectorAll("[data-app-name],[aria-label],span,div,strong")]
        .some((part) => appElementVisible(part) && normalizedLabel(part) === requiredAppName);
    };
    const appSelectionFor = (input) => {
      if (!(input instanceof HTMLElement)) return { state: "missing" };
      const root = input.closest("form") || input.parentElement || input;
      const pluginIdentity = (element) => {
        const promptLink = element.getAttribute("data-prompt-link-href") || "";
        const promptMatch = /^app:\\/\\/(asdk_app_[A-Za-z0-9]+)$/u.exec(promptLink);
        if (promptMatch) return "plugin_" + promptMatch[1];
        const marked = element.getAttribute("data-plugin-id") ||
          element.getAttribute("data-app-id");
        if (marked && /^plugin_asdk_app_[A-Za-z0-9]+$/u.test(marked)) return marked;
        const href = element.getAttribute("href") || "";
        // ChatGPT can change the chip's origin query after the picker closes.
        // Its exact plugin path inside the composer is the durable identity;
        // the query describes how the details page was opened, not selection.
        const match = /^\\/plugins\\/(plugin_asdk_app_[A-Za-z0-9]+)(?:[?#]|$)/u.exec(href);
        return match?.[1] ?? null;
      };
      const selectedLinks = [...input.querySelectorAll('a[href*="/plugins/plugin_asdk_app_"]')]
        .filter((link) => pluginIdentity(link) !== null && appElementVisible(link));
      const markerCandidates = [...root.querySelectorAll(selectedSelector)]
        .filter((element) => appElementVisible(element) &&
          (element.getAttribute("data-prompt-link-href") === null ||
            pluginIdentity(element) !== null));
      const raw = [...new Set([...markerCandidates, ...selectedLinks])];
      const markers = raw.filter((candidate, index) =>
        !raw.some((other, otherIndex) => {
          if (other === candidate) return false;
          if (other.contains(candidate)) return true;
          const crossRepresentation =
            (markerCandidates.includes(candidate) && selectedLinks.includes(other)) ||
            (selectedLinks.includes(candidate) && markerCandidates.includes(other));
          const identity = pluginIdentity(candidate);
          return otherIndex < index && crossRepresentation && identity !== null &&
            identity === pluginIdentity(other);
        })
      );
      const labels = markers.map(normalizedLabel).filter(Boolean);
      const targetCount = labels.filter((label) => label === requiredAppName).length;
      if (targetCount === 1 && labels.length === 1) return { state: "bound" };
      if (targetCount > 1 || labels.length > 1) return { state: "ambiguous" };
      if (labels.length === 1) return { state: "conflict" };
      return { state: "missing" };
    };
    const appSelection = () => appSelectionFor(findComposer());
    const composerDraftText = (input) => {
      if (!(input instanceof HTMLElement)) return "";
      if (input instanceof HTMLTextAreaElement) return input.value;
      const clone = input.cloneNode(true);
      if (!(clone instanceof HTMLElement)) return "";
      for (const marker of clone.querySelectorAll(selectedSelector)) marker.remove();
      const text = clone.innerText || clone.textContent || "";
      // ChatGPT can render the selected app as a plugin link inside the
      // contenteditable while keeping its selection marker beside it. The
      // link alone is not an owner draft; any additional text still blocks.
      if (text.trim() === requiredAppName && appSelectionFor(input).state === "bound") {
        const exactLinks = [...input.querySelectorAll('a[href*="/plugins/plugin_asdk_app_"]')]
          .filter((link) => appElementVisible(link) && normalizedLabel(link) === requiredAppName);
        if (exactLinks.length === 1) return "";
      }
      return text;
    };
    const composerPlaceholderText = (input) => {
      if (!(input instanceof HTMLElement)) return "";
      return (
        input.getAttribute("placeholder") ||
        input.getAttribute("aria-placeholder") ||
        input.querySelector("[data-placeholder]")?.getAttribute("data-placeholder") ||
        ""
      ).trim();
    };
  `;
}
