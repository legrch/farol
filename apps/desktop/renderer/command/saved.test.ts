import { describe, expect, it } from "vitest";
import {
  ProductConfigurationCommandSchema,
  type ProductConfigurationCommand,
} from "../../../../src/pkg/product-settings/contract";
import { answeredByRead } from "./saved";

// Every command: whether a read of the saved settings answers a write of it
// that nobody confirmed, because what it left is in them.
const answers: Record<ProductConfigurationCommand["kind"], "read" | "held"> = {
  "general.update": "read",
  "chatgpt.open-sign-in": "held",
  "chatgpt.open-browser": "held",
  "chatgpt.present-browser": "held",
  "chatgpt.observe-sign-in": "held",
  "onboarding.open-help": "held",
  "chatgpt.verify": "held",
  "chatgpt.sign-in-return": "held",
  "chatgpt.verification-return": "held",
  "chatgpt.reset-conversation": "held",
  "support.export": "held",
  "host.select-codex": "read",
  "host.discover-codex": "held",
  "host.select-discovered-codex": "read",
  "host.verify-codex": "read",
  "host.clear-codex-tasks": "read",
  "host.remove-codex": "read",
  "connector.discover-client": "held",
  "connector.save-and-connect": "held",
  "connector.start": "held",
  "connector.repair": "held",
  "connector.stop": "held",
  "connector.check-attachment": "held",
  "connector.check-health": "held",
  "connector.verify-app": "held",
  "connector.test-connection": "held",
  "connector.verify-separate-app": "held",
  "connector.select-chatgpt-app": "read",
  "chatgpt.recover-task-result": "held",
  "chatgpt.run-deep-test": "held",
  "chatgpt.deep-test-status": "held",
  "chatgpt.ack-deep-test": "held",
  "chatgpt.inspect-chat-account": "held",
  "chatgpt.start-conversation": "held",
  "chatgpt.ack-task-result": "held",
  "chatgpt.prepare-readonly-task": "held",
  "chatgpt.submit-readonly-task": "held",
  "chatgpt.observe-readonly-conversation": "held",
  "chatgpt.ack-readonly-conversation": "held",
  "chatgpt.follow-readonly-conversation": "held",
  "chatgpt.inspect-readonly-account": "held",
  "chatgpt.approve-readonly-account": "held",
  "chatgpt.cancel-readonly-task": "held",
  "computer.rename": "read",
  "computer.choose-workspace": "held",
  "computer.add-workspace": "read",
  "computer.remove-workspace": "read",
  "computer.update-exclusions": "read",
  "computer.update-access": "read",
  "computer.update-git-history": "read",
  "computer.update-commands": "read",
  "computer.update-file-policy": "read",
  "computer.keep-settings": "read",
  "computer.check-folder": "held",
  "computer.verify-workspace": "held",
  "computer.list-workspace": "held",
  "computer.search-workspace": "held",
  "computer.prepare-workspace-edit": "held",
  "computer.apply-workspace-edit": "held",
  "computer.cancel-workspace-edit": "held",
  "computer.observe-workspace-edit": "held",
  "computer.ack-workspace-edit": "held",
  "setup.progress": "read",
  "model.rollback": "held",
};

describe("a write nobody confirmed", () => {
  it("is classified for every command there is", () => {
    expect(Object.keys(answers).sort()).toEqual(
      ProductConfigurationCommandSchema.options
        .map((option) => option.shape.kind.value)
        .sort(),
    );
  });

  it.each(Object.entries(answers))(
    "of %s is %s after a read",
    (kind, answer) => {
      for (const code of [
        "SETTINGS_WRITE_FAILED",
        "CONFIGURATION_OUTCOME_UNKNOWN",
      ])
        expect(
          answeredByRead({ id: `settings:${kind}:`, state: "unknown", code }),
          code,
        ).toBe(answer === "read");
    },
  );

  it("of a stop is answered by no read, whatever else is", () => {
    for (const code of ["CONNECTOR_STOP_UNCONFIRMED", "SETTINGS_WRITE_FAILED"])
      expect(
        answeredByRead({
          id: "settings:connector.stop:",
          state: "unknown",
          code,
        }),
      ).toBe(false);
  });
});
