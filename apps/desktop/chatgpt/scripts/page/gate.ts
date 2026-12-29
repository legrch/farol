import { sendControlSelectors, stopControlSelectorList } from "../selectors";
import { appSelectionPrelude } from "./selection";

export function installManualAppGateScript(appName: string): string {
  return `(() => {
    ${appSelectionPrelude(appName)}
    const showBlockedNotice = (reason) => {
      const noticeId = "farol-dev-app-submit-blocked";
      let notice = document.getElementById(noticeId);
      if (!(notice instanceof HTMLElement)) {
        notice = document.createElement("div");
        notice.id = noticeId;
        notice.setAttribute("role", "alert");
        notice.style.cssText = "position:fixed;right:16px;bottom:16px;z-index:2147483647;max-width:360px;padding:12px 14px;background:#241b0f;color:#fff4df;border:1px solid #b98230;border-radius:10px;font:13px -apple-system,BlinkMacSystemFont,sans-serif;box-shadow:0 4px 16px rgba(0,0,0,.35)";
        document.documentElement.appendChild(notice);
      }
      notice.textContent = reason === "ambiguous"
        ? "Message blocked before send. Keep exactly one @" + requiredAppName + " app chip, then try again."
        : reason === "conflict"
          ? "Message blocked before send. Remove the other selected app and select @" + requiredAppName + "."
          : "Message blocked before send. Select exactly one @" + requiredAppName + " app, then try again.";
      setTimeout(() => notice?.remove(), 6000);
    };
    const blockUnlessBound = (event, composer) => {
      const selection = appSelectionFor(composer);
      if (selection.state === "bound") return;
      event.preventDefault();
      event.stopImmediatePropagation();
      showBlockedNotice(selection.state);
    };
    const fallbackComposerSelector = [
      "textarea",
      '[contenteditable="true"]',
      '[role="textbox"][aria-multiline="true"]'
    ].join(",");
    const fallbackComposerIn = (root) =>
      [...root.querySelectorAll(fallbackComposerSelector)].find(appElementVisible);
    const submissionComposerIn = (root) => {
      const input = findComposer();
      if (input instanceof HTMLElement && root.contains(input)) return input;
      return fallbackComposerIn(root);
    };
    const allowDirectFormSubmission = (form) => {
      const composer = submissionComposerIn(form);
      if (!(composer instanceof HTMLElement)) return true;
      const selection = appSelectionFor(composer);
      if (selection.state === "bound") return true;
      showBlockedNotice(selection.state);
      return false;
    };
    const originalSubmit = HTMLFormElement.prototype.submit;
    HTMLFormElement.prototype.submit = function (...args) {
      if (!allowDirectFormSubmission(this)) return undefined;
      return Reflect.apply(originalSubmit, this, args);
    };
    const originalRequestSubmit = HTMLFormElement.prototype.requestSubmit;
    if (typeof originalRequestSubmit === "function") {
      HTMLFormElement.prototype.requestSubmit = function (...args) {
        if (!allowDirectFormSubmission(this)) return undefined;
        return Reflect.apply(originalRequestSubmit, this, args);
      };
    }
    document.addEventListener("click", (event) => {
      const target = event.target;
      if (!(target instanceof Element)) return;
      const button = target.closest("button");
      const form = button?.closest("form");
      const knownSend = target.closest(${JSON.stringify(sendControlSelectors.join(","))});
      const knownCancel = target.closest(${JSON.stringify(stopControlSelectorList)});
      const formComposer = form instanceof HTMLFormElement
        ? submissionComposerIn(form)
        : null;
      const formButton =
        form instanceof HTMLFormElement &&
        button instanceof HTMLButtonElement &&
        form.contains(button) &&
        formComposer instanceof HTMLElement;
      const pickerChoice = target.closest('[role="option"],[role="menuitem"]');
      const exactRequiredAppChoice =
        pickerChoice instanceof HTMLElement &&
        exactPickerOption(pickerChoice);
      const appChipRepair = target.closest(selectedSelector);
      if (
        knownCancel ||
        exactRequiredAppChoice ||
        (appChipRepair instanceof HTMLElement && !knownSend)
      ) {
        return;
      }
      if (knownSend || formButton) {
        blockUnlessBound(
          event,
          form instanceof HTMLFormElement ? formComposer : findComposer()
        );
      }
    }, true);
    document.addEventListener("submit", (event) => {
      const form = event.target;
      if (!(form instanceof HTMLFormElement)) return;
      const composer = submissionComposerIn(form);
      if (composer instanceof HTMLElement) {
        blockUnlessBound(event, composer);
      }
    }, true);
    document.addEventListener("keydown", (event) => {
      if (event.key !== "Enter" || event.shiftKey || event.isComposing) return;
      const input = findComposer();
      const target = event.target instanceof Element
        ? event.target
        : event.target instanceof Node && event.target.parentElement instanceof Element
          ? event.target.parentElement
          : null;
      const form = target?.closest("form");
      const fallbackInput = form instanceof HTMLFormElement
        ? submissionComposerIn(form)
        : target?.closest(fallbackComposerSelector);
      if (event.target instanceof Node) {
        const submissionInput = input && input.contains(event.target)
          ? input
          : fallbackInput instanceof HTMLElement && fallbackInput.contains(event.target)
            ? fallbackInput
            : null;
        if (submissionInput instanceof HTMLElement) {
          blockUnlessBound(event, submissionInput);
        }
      }
    }, true);
    // Deliberately install again after each observed navigation. A marker in
    // the provider page's own global object could be forged before Farol's
    // first injection and turn idempotence into a send bypass. Duplicate
    // capture guards are fail-closed: the first refusal stops later handlers,
    // while a bound submission passes every identical check.
    return true;
  })()`;
}
