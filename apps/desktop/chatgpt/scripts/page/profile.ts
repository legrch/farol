import { composerSelectors, selectedModelControlPredicate } from "../selectors";

// Connector checks must not inherit the owner's current conversation or model.
// These probes intentionally inspect provider controls instead of trusting a
// URL parameter or a saved ChatGPT preference as proof of the active mode.
// The provider includes its generation in the selected model label. Match
// only the whole Instant label, never a menu option or a Pro/Thinking label.
// The selected control can prefix that label with its "Thinking effort" heading.
export const instantModelLabelPattern =
  /^(?:(?:Thinking\s+effort|Reasoning\s+effort|Уровень\s+рассуждения|Уровень\s+усилий\s+рассуждения)\s+)?(?:(?:GPT[- ]?)?\d+(?:\.\d+)?\s+)?Instant$/iu;

// ChatGPT localizes accessibility labels and visible text, and its layout
// changes without notice (the header now offers a "Personalization" dropdown
// instead of Personalized/Unpersonalized buttons). A French or any other UI
// must work, so nothing below may be the only test of a safety property:
//   - Temporary chat is decided by the address (`temporary-chat=true`); the
//     badge or its label is never required.
//   - Personalization is optional. The legacy buttons are matched by their
//     text as a last resort, only to choose "Personalized" when they exist;
//     when they are absent or unrecognized the preparation goes on and says so.
//   - The model control is found by `data-testid`, its accessible name or a
//     menu button that shows a model name, and what it shows is read from its
//     selected value. "Instant" is a product name, not translated text.
// The label lists below are the last-resort fallback for those controls.
export const chatgptTemporaryToggleLabels = [
  "Turn off temporary chat",
  "Отключить временный чат",
  "Выключить временный чат",
  "Выйти из режима временного чата",
] as const;

const personalizedLabels = [
  "Personalized",
  "С персонализацией",
  "Персонализированный",
] as const;
const unpersonalizedLabels = ["Unpersonalized", "Без персонализации"] as const;

export const temporaryInstantProfileProbe = `(() => {
  const visible = (element) => {
    if (!(element instanceof HTMLElement)) return false;
    const style = getComputedStyle(element);
    const box = element.getBoundingClientRect();
    return style.display !== "none" && style.visibility !== "hidden" && box.width > 0 && box.height > 0;
  };
  const composer = [
    ${composerSelectors.map((selector) => `document.querySelector(${JSON.stringify(selector)})`).join(",\n    ")}
  ].find(visible);
  const draft = composer instanceof HTMLTextAreaElement
    ? composer.value
    : composer?.textContent || "";
  const controls = [...document.querySelectorAll("button")].filter(visible);
  // The address is the authority. A missing or renamed badge never decides it.
  const temporary = new URL(location.href).searchParams.get("temporary-chat") === "true";
  const personalized = controls.some((button) =>
    ${JSON.stringify(personalizedLabels)}.includes((button.textContent || "").trim()));
  const personalizationReady = controls.some((button) =>
    ${JSON.stringify([...personalizedLabels, ...unpersonalizedLabels])}.includes((button.textContent || "").trim()));
  const modelButtons = controls.filter((button) =>
    ${selectedModelControlPredicate}(button));
  const modelButton = modelButtons[0];
  const modelReady = modelButtons.length === 1 && !modelButton.disabled && modelButton.getAttribute("aria-disabled") !== "true";
  const instant = modelReady && new RegExp(${JSON.stringify(instantModelLabelPattern.source)}, "iu").test((modelButton.innerText || "").trim());
  // This is the selected public model control only. Retain a bounded label
  // solely when every token belongs to the known model vocabulary; redact
  // unrecognized text instead of emitting arbitrary provider content.
  const label = (modelButton?.innerText || "").trim();
  const visibleModelLabel = label.length <= 80 &&
    /(?:Instant|Thinking|Pro|Auto)/u.test(label) &&
    /^(?:(?:ChatGPT|GPT|Instant|Thinking|effort|Уровень|рассуждения|Pro|Auto|Fast)|[0-9.\\s\\p{Cf} -])+$/u.test(label) ? label : null;
  return { composerReady: !!composer, draftPresent: draft.trim().length > 0,
    temporary, personalized, personalizationReady, instant: !!instant, modelReady: !!modelReady, visibleModelLabel,
    modelControlCount: Math.min(modelButtons.length, 100),
    labelHasInstant: /Instant/u.test(label),
    labelHasThinkingEffort: /Thinking\\s*effort/iu.test(label),
    labelHasFormatMarks: /\\p{Cf}/u.test(label) };
})()`;

export const openInstantPowerPickerScript = `(() => {
  const visible = (element) => {
    if (!(element instanceof HTMLElement)) return false;
    const style = getComputedStyle(element);
    const box = element.getBoundingClientRect();
    return style.display !== "none" && style.visibility !== "hidden" && box.width > 0 && box.height > 0;
  };
  const buttons = [...document.querySelectorAll("button")].filter((button) =>
    ${selectedModelControlPredicate}(button) && visible(button));
  if (buttons.length !== 1 || buttons[0].disabled || buttons[0].getAttribute("aria-disabled") === "true") return false;
  buttons[0].click();
  return true;
})()`;

export const openTemporaryPersonalizationScript = `(() => {
  const buttons = [...document.querySelectorAll("button")].filter((candidate) =>
    ${JSON.stringify(unpersonalizedLabels)}.includes((candidate.textContent || "").trim()) &&
    candidate.getClientRects().length > 0 && !candidate.disabled);
  if (buttons.length !== 1) return false;
  buttons[0].click();
  return true;
})()`;

export const selectTemporaryPersonalizationScript = `(() => {
  const options = [...document.querySelectorAll('[role="menuitemradio"],[role="menuitem"],[role="option"]')]
    .filter((candidate) => ${JSON.stringify(personalizedLabels)}.some((label) =>
      (candidate.textContent || "").trim().startsWith(label)) &&
      candidate.getClientRects().length > 0);
  if (options.length !== 1) return false;
  options[0].click();
  return true;
})()`;

export const focusInstantPowerSliderScript = `(() => {
  const slider = [...document.querySelectorAll('[role="slider"],input[type="range"]')]
    .find((element) => element.getClientRects().length > 0);
  if (!(slider instanceof HTMLElement)) return { ready: false };
  const minimum = Number(slider.getAttribute("aria-valuemin") ?? (slider instanceof HTMLInputElement ? slider.min : ""));
  const current = Number(slider.getAttribute("aria-valuenow") ?? (slider instanceof HTMLInputElement ? slider.value : ""));
  if (!Number.isFinite(minimum) || !Number.isFinite(current)) return { ready: false };
  slider.focus();
  return { ready: true, atMinimum: current === minimum };
})()`;

// Native sendInputEvent requires an active BrowserWindow. Connection checks
// also run in background views, so address the page's own keyboard handlers.
// Neither acknowledgement is model proof: the caller rereads the slider and
// visible Instant label on the original document before preparing any message.
export const lowerInstantPowerSliderScript = `(() => {
  const sliders = [...document.querySelectorAll('[role="slider"],input[type="range"]')]
    .filter((element) => element.getClientRects().length > 0);
  if (sliders.length !== 1) return false;
  const slider = sliders[0];
  if (!(slider instanceof HTMLElement)) return false;
  slider.focus();
  slider.dispatchEvent(new KeyboardEvent("keydown", {
    key: "ArrowLeft", code: "ArrowLeft", bubbles: true, cancelable: true
  }));
  slider.dispatchEvent(new KeyboardEvent("keyup", {
    key: "ArrowLeft", code: "ArrowLeft", bubbles: true, cancelable: true
  }));
  return true;
})()`;

export const dismissInstantPowerPickerScript = `(() => {
  document.dispatchEvent(new KeyboardEvent("keydown", {
    key: "Escape", code: "Escape", bubbles: true, cancelable: true
  }));
  return true;
})()`;
