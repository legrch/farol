// ChatGPT's home composer is still one visible text box, but it is no longer
// always #prompt-textarea inside a <form> that owns input[type=file].
export const composerSelectors = [
  "#prompt-textarea",
  '[data-testid="prompt-textarea"]',
  '[contenteditable="true"][data-virtualkeyboard="true"]',
  '[contenteditable="true"][role="textbox"]',
] as const;
export const composerSelectorList = composerSelectors.join(",");
export const sendControlSelectors = [
  '[data-testid="send-button"]',
  'button[aria-label="Send prompt"]',
  'button[aria-label="Send message"]',
  'button[aria-label="Send"]',
  'button[aria-label="Отправить"]',
  'button[aria-label="Отправить сообщение"]',
  'button[aria-label="Отправить запрос"]',
] as const;
export const stopControlSelectors = [
  '[data-testid="stop-button"]',
  'button[aria-label="Stop generating"]',
  'button[aria-label="Stop"]',
  'button[aria-label="Остановить генерацию"]',
  'button[aria-label="Остановить"]',
] as const;
export const labelledSignInPattern =
  /^(log in|sign in|sign up|войти|войти в аккаунт|регистрация)$/iu;

export const stopControlSelectorList = stopControlSelectors.join(",");
export const selectedModelControlPredicate = `((button) => {
  const label = (button.innerText || "").trim();
  const aria = button.getAttribute("aria-label");
  return aria === "Select ChatGPT model" || aria === "Выбрать модель ChatGPT" ||
    aria === "Thinking effort" || aria === "Reasoning effort" ||
    aria === "Уровень рассуждения" || aria === "Уровень усилий рассуждения" ||
    button.getAttribute("data-testid") === "model-switcher-dropdown-button" ||
    (button.getAttribute("aria-haspopup") === "menu" &&
      /^(?:(?:Thinking\\s+effort|Reasoning\\s+effort|Уровень\\s+рассуждения|Уровень\\s+усилий\\s+рассуждения)\\s+)?(?:(?:GPT[- ]?)?\\d+(?:\\.\\d+)?\\s+)?(?:Instant|Thinking|Medium|High|Extra High|Pro(?: Standard| Extended)?)$/iu.test(label));
})`;
