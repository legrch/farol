import { describe, expect, it } from "vitest";
import { chatGptPreSubmitRemedy } from "../../../../../src/ui/remedy";
import type { Intent } from "../../../../../src/ui/renderer/contract";
import { clearOffered, fullCheckNotSent, fullCheckSaid } from "./fullcheck";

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

const intent = (state: Intent["state"], code: string | null = null) => ({
  id: "deep-test:run:1",
  state,
  code,
});

it("says of the last Full check what its intent and the clearing left", () => {
  expect(fullCheckSaid(undefined, undefined, false)).toBe("");
  expect(fullCheckSaid(intent("pending"), "kept", false)).toBe(
    "Preparing Full check…",
  );
  expect(fullCheckSaid(intent("unknown"), "cleared", false)).toContain(
    "Could not confirm",
  );
  expect(fullCheckSaid(intent("refused"), "cleared", false)).toContain(
    "is cleared",
  );
  expect(fullCheckSaid(intent("refused"), "kept", false)).toContain(
    "could not be cleared",
  );
  expect(
    fullCheckSaid(
      intent("refused", "CHATGPT_TASK_RESULT_UNREAD"),
      "clearing",
      false,
    ),
  ).toContain("never read");
  expect(fullCheckSaid(intent("applied"), undefined, false)).toBe(
    "Full check sent. View ChatGPT.",
  );
});

it("speaks of this chat only in the chat the Full check was asked in", () => {
  expect(fullCheckSaid(intent("unknown"), undefined, false)).toBe(
    "Could not confirm whether the Full check was sent. Check this chat; you can run it again.",
  );
  expect(fullCheckSaid(intent("unknown"), undefined, true)).toBe(
    "Could not confirm whether the Full check in another chat was sent. Open that chat to check it.",
  );
  expect(fullCheckSaid(intent("applied"), undefined, true)).toBe("");
  expect(fullCheckSaid(intent("pending"), undefined, true)).toBe(
    "Preparing Full check…",
  );
  expect(fullCheckSaid(intent("refused"), undefined, true)).toBe(
    fullCheckNotSent(null),
  );
});

it("offers to clear an earlier result for that refusal only, until answered", () => {
  const unread = intent("refused", "CHATGPT_TASK_RESULT_UNREAD");
  expect(clearOffered(unread, undefined)).toBe(true);
  expect(clearOffered(unread, "clearing")).toBe(true);
  expect(clearOffered(unread, "cleared")).toBe(false);
  expect(clearOffered(unread, "kept")).toBe(false);
  expect(
    clearOffered(intent("refused", "CHATGPT_TASK_IN_PROGRESS"), undefined),
  ).toBe(false);
  expect(clearOffered(undefined, undefined)).toBe(false);
});
