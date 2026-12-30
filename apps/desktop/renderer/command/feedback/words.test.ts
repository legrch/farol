import { describe, expect, it } from "vitest";
import { STOP_UNCONFIRMED } from "./stop";
import { actionFeedback } from "./words";
import { connectRefusal } from "../../computer/connection/refusals";
import type { Intent } from "../../contract/intent";

const intent = (
  id: string,
  state: Intent["state"],
  code: string | null = null,
): Intent => ({ id, state, code });

it("warns against repeating an unconfirmed rollback", () => {
  const code = "MODEL_CONFIG_ROLLBACK_UNKNOWN";
  const result = intent("settings:model.rollback:", "unknown", code);
  expect(actionFeedback(result)).toContain("rollback is unknown");
});

describe("a connection that was not made", () => {
  const start = "settings:connector.start:";
  it("is not called a change that was not made", () => {
    const code = "AUTHORITY_CHANGE_IN_PROGRESS";
    expect(connectRefusal(intent(start, "refused", code))).toMatch(
      /^Not connected: another change/u,
    );
    for (const other of [
      intent(start, "unknown", code),
      intent(start, "refused", "CONNECTOR_START_FAILED"),
      intent("settings:connector.stop:", "refused", code),
    ])
      expect(connectRefusal(other)).toBeNull();
  });

  it("is told as the owner's own Disconnect only to the folder flow", () => {
    const refused = intent(start, "refused", "CONNECTOR_STOPPED_BY_OWNER");
    expect(actionFeedback({ ...refused, cancelled: true })).toBe(
      "Saved. This Mac stays disconnected, as you left it.",
    );
    expect(actionFeedback(refused)).toContain("could not be completed");
  });

  it.each(["settings:connector.repair:", "settings:chatgpt.open-browser:"])(
    "says that %s found the settings unusable",
    (id) => {
      expect(
        actionFeedback(intent(id, "refused", "SETTINGS_UNAVAILABLE")),
      ).toContain("Farol could not use its settings just now. Try again");
    },
  );
});

describe("actionFeedback", () => {
  const guide = {
    ...intent(
      "settings:computer.guide-folder:a",
      "unknown",
      "SETTINGS_WRITE_FAILED",
    ),
    guideOperationId: "op1",
  };
  it("offers observation for a lost reply and Disconnect for a lost Stop", () => {
    expect(actionFeedback(guide)).toContain("Refresh status");
    expect(
      actionFeedback({
        ...guide,
        guide: {
          operationId: "op1",
          state: "unknown",
          step: "stop",
          reconnected: false,
          leftStopped: false,
        },
      }),
    ).toBe(STOP_UNCONFIRMED);
  });
  it.each([
    ["SETTINGS_CHANGE_NOT_SAVED", "This change was not saved. Make it again."],
    [
      "SETTINGS_NOT_SAVED_FOLDER_SAVED",
      "The folder is saved, its check is not. Check it again.",
    ],
  ] as const)("uses the classified refusal for %s", (code, message) => {
    expect(
      actionFeedback({
        ...guide,
        state: "refused",
        code,
        guide: {
          operationId: "op1",
          state: "failed",
          step: code === "SETTINGS_CHANGE_NOT_SAVED" ? "access" : "verify",
          reconnected: false,
          leftStopped: false,
        },
      }),
    ).toBe(message);
  });

  it.each([
    [
      "failed",
      "check",
      "refused",
      "Full access is saved, but the folder check was not restored. Check the folder again.",
    ],
    [
      "unknown",
      "verify",
      "unknown",
      "Full access is saved, but Farol could not confirm the folder check. Refresh status to see it. Do not repeat it.",
    ],
    [
      "changed",
      "check",
      "refused",
      "Full access is saved, but the folders or settings changed, so the folder check was not restored. Check the folder again.",
    ],
    [
      "failed",
      "start",
      "refused",
      "Full access is saved, but the connection was not restored. Choose Connect.",
    ],
  ] as const)(
    "says that Full is saved after a %s %s",
    (state, step, outcome, message) => {
      const result = {
        ...guide,
        state: outcome,
        code: "SETTINGS_SAVED_NOT_RESTORED",
        guide: {
          operationId: "op1",
          state,
          step,
          reconnected: false,
          leftStopped: true,
        },
      };
      expect(actionFeedback(result)).toBe(message);
    },
  );

  it.each([
    [intent("a", "pending"), "Saving or checking…"],
    [intent("a", "unknown"), /could not confirm/],
    [
      intent("a", "applied", "SETTINGS_WRITE_FAILED"),
      "Farol could not confirm the last action, and reading the settings cannot show it. Do not repeat it.",
    ],
    [
      intent("settings:computer.rename:", "unknown", "SETTINGS_WRITE_FAILED"),
      "Farol could not confirm that this change was saved. Refresh status to see what is saved.",
    ],
    [
      intent("settings:computer.rename:", "refused", "SETTINGS_NOT_SAVED"),
      "Not saved: Farol could not write its settings, and the saved ones are as they were. Try again.",
    ],
    [
      intent("a", "unknown", "SUPPORT_EXPORT_OUTCOME_UNKNOWN"),
      /may already be there.*before saving again/,
    ],
    [intent("a", "refused"), /could not be completed/],
    [
      intent("a", "refused", "SETTINGS_CHANGE_NOT_SAVED"),
      "This change was not saved. Make it again.",
    ],
    [intent("a", "applied"), "Saved."],
    [
      intent(
        "settings:computer.remove-workspace:w",
        "refused",
        "AUTHORITY_CHANGE_IN_PROGRESS",
      ),
      "Not changed: another change in Farol is not finished. Try again later; if this stays, export a diagnostic for support.",
    ],
    [
      intent(
        "settings:computer.guide-folder:",
        "refused",
        "AUTHORITY_STOP_UNFINISHED",
      ),
      /Quit Farol, open it again and make the change.*export a diagnostic/,
    ],
    [
      intent(
        "settings:computer.rename:",
        "refused",
        "AUTHORITY_STOP_UNFINISHED",
      ),
      /Quit Farol, open it again/,
    ],
    [
      intent(
        "settings:connector.stop:",
        "refused",
        "AUTHORITY_STOP_UNFINISHED",
      ),
      /^Not disconnected:.*Quit Farol and open it again/,
    ],
    [
      intent(
        "settings:general.update:",
        "refused",
        "AUTHORITY_STOP_UNFINISHED",
      ),
      /could not be completed/,
    ],
  ] as const)("%j", (result, want) => {
    const text = actionFeedback(result);
    if (typeof want === "string") expect(text).toBe(want);
    else expect(text).toMatch(want);
  });
});
