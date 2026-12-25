import { describe, expect, it } from "vitest";
import { chatGptPreSubmitRemedy } from "../../../src/ui/remedy";
import { fullCheckNotSent } from "./fullcheck";

describe("fullCheckNotSent", () => {
  it("explains a busy ChatGPT task", () => {
    expect(fullCheckNotSent("CHATGPT_TASK_IN_PROGRESS")).toContain(
      "another ChatGPT task or check is still running",
    );
  });
  it.each([
    ["CONNECTION_CHECK_RUNTIME_NOT_RUNNING", "Connect this Mac in Setup"],
    ["CONNECTION_CHECK_CONNECTOR_NOT_SET_UP", "Connect this Mac in Setup"],
    ["CONNECTOR_APP_TARGET_REQUIRED", "Add your app in Setup"],
    ["CONNECTION_CHECK_SETUP_UNRESOLVED", "Resolve it in Setup"],
    ["CHATGPT_ROUTE_UNAVAILABLE", "Open the ChatGPT page"],
    ["CONNECTOR_APP_VERIFICATION_STATE_CHANGED", "Choose Full check again"],
    ["CHATGPT_TASK_JOURNAL_FAILED", "Quit and reopen Farol"],
    ["SETTINGS_UNAVAILABLE", "Quit and reopen Farol"],
    ["CONNECTION_CHECK_HOST_NOT_READY", "Try again in a moment"],
    ["CONNECTION_CHECK_ALREADY_ATTEMPTED", "choose Disconnect, then Connect"],
    ["CONNECTION_CHECK_OWNER_CHANGED", "choose Disconnect, then Connect"],
  ])("says what stopped it and the next step for %s", (code, step) => {
    const message = fullCheckNotSent(code);
    expect(message).toMatch(/^Full check was not sent/u);
    expect(message).toContain(step);
    expect(message).not.toContain("Ping");
  });
  it("appends the pre-submit remedy when one exists", () => {
    const code = "CHATGPT_SIGN_IN_REQUIRED";
    expect(fullCheckNotSent(code)).toBe(
      `Full check was not sent. ${chatGptPreSubmitRemedy(code)}`,
    );
  });
  it("falls back to a generic retry message", () => {
    for (const code of [null, undefined, "SOMETHING_ELSE"])
      expect(fullCheckNotSent(code)).toBe(
        "Full check was not sent. You can try again.",
      );
  });
});

it("names the unread earlier result and the step that clears it", () => {
  expect(fullCheckNotSent("CHATGPT_TASK_RESULT_UNREAD")).toBe(
    "Full check was not sent: the result of an earlier ChatGPT task was never read. Clear it, then choose Full check again.",
  );
});
