import { manualDeepTestDraftGuard } from "./draft";
import { appSelectionPrelude } from "./selection";

const pluginSectionLabels = ["Plugins", "Плагины"] as const;
const filesSectionLabels = ["Files", "Файлы"] as const;

export function bindChatGptAppScript(
  appName: string,
  expectedHref: string,
  manualDeepTest = false,
): string {
  return `(async () => {
    const expectedHref = ${JSON.stringify(expectedHref)};
    if (location.href !== expectedHref) return { state: "navigated" };
    ${appSelectionPrelude(appName)}
    ${manualDeepTest ? manualDeepTestDraftGuard("", 'return { state: "blocked", reason: "draft_present" };') : ""}
    const input = findComposer();
    if (!(input instanceof HTMLElement)) return { state: "blocked", reason: "missing" };
    if (composerDraftText(input).trim().length > 0) {
      return { state: "blocked", reason: "draft_present" };
    }
    const current = appSelectionFor(input);
    if (current.state === "bound") return { state: "bound" };
    if (current.state === "ambiguous" || current.state === "conflict") {
      return { state: "blocked", reason: current.state };
    }
    const setComposerText = (value, inputType) => {
      if (input instanceof HTMLTextAreaElement) {
        const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")?.set;
        if (!setter) return false;
        setter.call(input, value);
      } else {
        input.replaceChildren(document.createTextNode(value));
      }
      input.dispatchEvent(new InputEvent("input", {
        bubbles: true,
        data: value,
        inputType
      }));
      return true;
    };
    input.focus();
    const pickerQuery = "@" + requiredAppName;
    const pickerInputAccepted = input instanceof HTMLTextAreaElement
      ? setComposerText(pickerQuery, "insertText")
      : typeof document.execCommand === "function" &&
        document.execCommand("insertText", false, pickerQuery);
    if (!pickerInputAccepted) {
      return { state: "blocked", reason: "missing" };
    }
    const pickerOptions = () => {
      const pickerRoots = [...document.querySelectorAll([
        '[role="listbox"]',
        '[role="menu"]',
        '[data-radix-menu-content]',
        '[data-testid*="mention"]',
        '[data-testid*="app-picker"]'
      ].join(","))].filter(appElementVisible);
      let optionCandidates = [...new Set(pickerRoots.flatMap((root) =>
        [...root.querySelectorAll('[role="option"],[role="menuitem"],button')]
      ))].filter(exactPickerOption);
      if (optionCandidates.length !== 0) return optionCandidates;
      // ChatGPT also renders the mention picker as plain divs. Only use
      // its visible Plugins section next to this composer; never click an
      // arbitrary matching title elsewhere in the conversation.
      const composerRect = input.getBoundingClientRect();
      const nearComposer = (element) => {
        if (!appElementVisible(element) || input.contains(element)) return false;
        const rect = element.getBoundingClientRect();
        return rect.right > composerRect.left && rect.left < composerRect.right &&
          rect.top > composerRect.top - 400 &&
          rect.bottom < composerRect.bottom + 450;
      };
      // The current ChatGPT picker exposes the app row as a plain button
      // without a menu/listbox root. Match that exact row near the composer;
      // never select a similarly named control inside a conversation.
      const buttonOptions = [...document.querySelectorAll('button,[role="option"],[role="menuitem"]')]
        .filter((element) => element instanceof HTMLElement &&
          nearComposer(element) &&
          !element.closest('[data-message-author-role],article,[role="article"]') &&
          exactPickerOption(element));
      if (buttonOptions.length !== 0) return buttonOptions;
      const labels = [...document.querySelectorAll("span,div,strong")]
        .filter((element) => element instanceof HTMLElement && nearComposer(element));
      const pickerRootFor = (element) => {
        if (element.closest('[data-message-author-role],article,[role="article"]')) {
          return null;
        }
        for (let parent = element.parentElement; parent && parent !== document.body;
          parent = parent.parentElement) {
          if (parent.matches?.('[data-message-author-role],article,[role="article"]')) {
            return null;
          }
          const position = getComputedStyle(parent).position;
          if (position !== "absolute" && position !== "fixed") continue;
          const box = parent.getBoundingClientRect();
          return appElementVisible(parent) && !parent.contains(input) &&
            box.width <= Math.max(720, composerRect.width * 1.25) && box.height <= 600
            ? parent : null;
        }
        return null;
      };
      const unclippedInPicker = (element, pickerRoot) => {
        const title = element.getBoundingClientRect();
        const clips = (overflow) => /^(auto|scroll|hidden|clip)$/u.test(overflow || "");
        for (let parent = element.parentElement; parent; parent = parent.parentElement) {
          const style = getComputedStyle(parent);
          const box = parent.getBoundingClientRect();
          if (clips(style.overflowY) &&
            (title.top < box.top || title.bottom > box.bottom)) return false;
          if (clips(style.overflowX) &&
            (title.left < box.left || title.right > box.right)) return false;
          if (parent === pickerRoot) return true;
        }
        return false;
      };
      const pluginHeadings = ${JSON.stringify([...pluginSectionLabels])};
      const fileSectionHeadings = ${JSON.stringify([...filesSectionLabels])};
      const headings = labels.filter((element) => pluginHeadings.includes(normalizedLabel(element)) &&
        pickerRootFor(element) !== null);
      const fileHeadings = labels.filter((element) =>
        fileSectionHeadings.includes(normalizedLabel(element)));
      optionCandidates = labels.filter((element) =>
        normalizedLabel(element) === requiredAppName &&
        ![...element.children].some((child) => normalizedLabel(child) === requiredAppName) &&
        headings.some((heading) => {
          const pickerRoot = pickerRootFor(heading);
          if (pickerRoot === null || pickerRootFor(element) !== pickerRoot ||
            !unclippedInPicker(element, pickerRoot)) return false;
          const header = heading.getBoundingClientRect();
          const title = element.getBoundingClientRect();
          const nextFilesTop = Math.min(...fileHeadings
            .filter((files) => pickerRootFor(files) === pickerRoot)
            .map((files) => files.getBoundingClientRect().top)
            .filter((top) => top > header.bottom), Infinity);
          const popup = pickerRoot.getBoundingClientRect();
          // Inspect the whole bounded Plugins section, including later rows.
          // A first-row cutoff misses both valid apps and duplicate exact names.
          return header.bottom <= title.top + 8 && title.bottom <= nextFilesTop &&
            title.top >= popup.top && title.bottom <= popup.bottom &&
            title.left >= popup.left && title.right <= popup.right &&
            Math.abs(title.left - header.left) <= 180;
        })
      );
      return optionCandidates;
    };
    let optionCandidates = [];
    for (let attempt = 0; attempt < 25; attempt += 1) {
      await new Promise((resolve) => setTimeout(resolve, 100));
      if (location.href !== expectedHref) return { state: "navigated" };
      if (appSelectionFor(input).state === "bound") return { state: "bound" };
      const draft = input instanceof HTMLTextAreaElement
        ? input.value
        : (input.innerText || input.textContent || "");
      if (draft.trim() !== pickerQuery) {
        return { state: "blocked", reason: "draft_present" };
      }
      optionCandidates = pickerOptions();
      if (optionCandidates.length > 0) break;
    }
    if (optionCandidates.length !== 1) {
      const draft = input instanceof HTMLTextAreaElement
        ? input.value
        : (input.innerText || input.textContent || "");
      if (draft.trim() === pickerQuery) setComposerText("", "deleteContentBackward");
      return {
        state: "blocked",
        reason: optionCandidates.length > 1 ? "ambiguous" : "missing"
      };
    }
    optionCandidates[0].click();
    for (let attempt = 0; attempt < 30; attempt += 1) {
      await new Promise((resolve) => setTimeout(resolve, 100));
      if (location.href !== expectedHref) return { state: "navigated" };
      const selected = appSelection();
      if (selected.state === "bound") return { state: "bound" };
      if (selected.state === "ambiguous" || selected.state === "conflict") {
        return { state: "blocked", reason: selected.state };
      }
    }
    const textAfterSelection = input instanceof HTMLTextAreaElement
      ? input.value
      : (input.innerText || input.textContent || "");
    if (textAfterSelection.trim() === "@" + requiredAppName) {
      setComposerText("", "deleteContentBackward");
    }
    return { state: "blocked", reason: "selection_not_observed" };
  })()`;
}

export function verifyChatGptAppScript(
  appName: string,
  expectedHref: string,
): string {
  return `(() => {
    const expectedHref = ${JSON.stringify(expectedHref)};
    if (location.href !== expectedHref) return { state: "navigated" };
    ${appSelectionPrelude(appName)}
    const selected = appSelection();
    return selected.state === "bound"
      ? { state: "bound" }
      : { state: "blocked", reason: selected.state };
  })()`;
}
