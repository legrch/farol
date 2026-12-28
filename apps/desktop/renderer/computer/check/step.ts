// When the setup step "add to ChatGPT" is done, and what is said of it.
import { chatGptPreSubmitRemedy } from "../../../../../src/ui/remedy";
import { savedSettings, type StepCheck } from "../../checkpoint/model";
import { readStep } from "../../checkpoint/read";
import { tellStep } from "../../checkpoint/tell";

/** The actions whose goal the passing step proves. */
export const provenByCheck = [
  "connector.verify-app",
  "connector.verify-separate-app",
  "connector.check-attachment",
] as const;

export const attachmentStep: StepCheck = (
  snapshot,
  inputsChanged = false,
  local = [],
) => {
  const seen = readStep(snapshot, inputsChanged, local, {
    step: "attachment",
    commands: [
      "connector.select-chatgpt-app",
      "connector.verify-app",
      "connector.verify-separate-app",
      "connector.check-attachment",
    ],
    confirming: [
      "connector.verify-app",
      "connector.verify-separate-app",
      "connector.check-attachment",
    ],
    fence: "attachment",
    live: true,
    checked: savedSettings(snapshot)?.connectors.secureMcp.attachment != null,
    settled: (intent) =>
      [
        "settings:connector.verify-app:",
        "settings:connector.verify-separate-app:",
      ].includes(intent.id) &&
      intent.code === "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
  });
  return tellStep(seen, {
    label: "ChatGPT app",
    success:
      "ChatGPT reached this Mac and confirmed the approved workspace access.",
    stale:
      "The selected app or connection changed. Check the current app before continuing.",
    refused: chatGptPreSubmitRemedy(seen.refusal?.code ?? null),
    failed:
      "The ChatGPT check did not finish. Run it again; if it keeps failing, quit and reopen Farol.",
  });
};
