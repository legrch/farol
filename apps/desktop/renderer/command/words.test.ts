import { describe, expect, it } from "vitest";
import { actionFeedback } from "./words";
import { connectRefusal } from "../computer/connection/refusals";
import type { Intent } from "../contract/intent";

const intent = (
  id: string,
  state: Intent["state"],
  code: string | null = null,
): Intent => ({ id, state, code });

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
        "CODEX_HOST_TASK_IN_PROGRESS",
      ),
      "Not changed: an agent task is working with your folders. Try again when it has ended.",
    ],
    [
      intent(
        "settings:computer.update-access:w",
        "refused",
        "AUTHORITY_CHANGE_IN_PROGRESS",
      ),
      /another change in Farol is not finished/,
    ],
    [
      intent(
        "settings:computer.update-commands:",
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
