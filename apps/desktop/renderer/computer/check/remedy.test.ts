import { describe, expect, it } from "vitest";
import { chatGptPreSubmitRemedy } from "./remedy";

describe("ChatGPT pre-submit remedies for the owner-selected app", () => {
  it.each([
    "CHATGPT_APP_SELECTION_MISSING",
    "CHATGPT_APP_SELECTION_AMBIGUOUS",
    "CHATGPT_APP_SELECTION_CONFLICT",
    "CHATGPT_APP_SELECTION_LOST",
  ])("does not redirect %s to a hard-coded Dev app", (code) => {
    const message = chatGptPreSubmitRemedy(code);
    expect(message).toContain("app chosen in Setup");
    expect(message).not.toContain("Farol Dev");
    expect(message).not.toContain("@Farol");
    expect(message).toMatch(/before send|Nothing was sent/u);
  });

  it("preserves the draft and does not suggest an automatic app switch", () => {
    expect(chatGptPreSubmitRemedy("CHATGPT_COMPOSER_DRAFT_PRESENT")).toContain(
      "Your draft was preserved",
    );
    expect(chatGptPreSubmitRemedy("CHATGPT_APP_SELECTION_CONFLICT")).toContain(
      "Farol did not switch apps automatically",
    );
  });

  it("says nothing was sent and what to wait for when no Temporary Chat was confirmed", () => {
    const message = chatGptPreSubmitRemedy("CHATGPT_TEMPORARY_CHAT_REQUIRED");
    expect(message).toMatch(/^Nothing was sent\./u);
    expect(message).toContain("Temporary Chat");
    expect(message).toContain("history and draft were left unchanged");
    expect(message).toContain("could not confirm the Temporary Chat");
    expect(message).toContain("If ChatGPT is still loading");
  });

  it("keeps Ping prerequisites about the ChatGPT page, not folder access", () => {
    const message = chatGptPreSubmitRemedy(
      "CONNECTION_CHECK_PREREQUISITES_REQUIRED",
    );
    expect(message).toContain("ChatGPT page");
    expect(message).toContain("Folder access problems do not block Ping");
  });

  it.each([
    ["CHATGPT_SIGN_IN_REQUIRED", "Sign in on the ChatGPT page"],
    ["CHATGPT_ROUTE_UNAVAILABLE", "let it finish loading"],
    ["CHATGPT_PAGE_UNREACHABLE", "let it finish loading"],
    ["CHATGPT_TASK_IN_PROGRESS", "when it finishes"],
    ["CONNECTOR_APP_TARGET_REQUIRED", "under Add to ChatGPT"],
    ["CONNECTION_CHECK_OWNER_CHANGED", "choose Disconnect, then Connect"],
    ["CHATGPT_SUBMIT_UNAVAILABLE", "run the check again"],
    ["CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT", "run the check again"],
  ])("says nothing was sent and the one next step for %s", (code, step) => {
    const message = chatGptPreSubmitRemedy(code);
    expect(message).toContain("Nothing was sent");
    expect(message).toContain(step);
  });

  it.each([
    null,
    "CHATGPT_TASK_OUTCOME_UNKNOWN",
    "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    "CHATGPT_UNKNOWN_ERROR",
  ])("does not give a pre-submit retry remedy for %s", (code) => {
    expect(chatGptPreSubmitRemedy(code)).toBeNull();
  });
});
