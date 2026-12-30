// When the setup step "add to ChatGPT" is done, and what is said of it.
import { savedSettings, type StepCheck } from "../../checkpoint/model";
import { readStep } from "../../checkpoint/read";
import { tellStep } from "../../checkpoint/tell";

export const attachmentStep: StepCheck = (
  snapshot,
  inputsChanged = false,
  local = [],
) => {
  const settings = savedSettings(snapshot);
  const seen = readStep(snapshot, inputsChanged, local, {
    step: "attachment",
    commands: ["connector.select-chatgpt-app"],
    confirming: [],
    fence: "computer",
    live: true,
    checked: settings?.connectors.secureMcp.confirmed != null,
  });
  return tellStep(seen, {
    label: "ChatGPT app",
    success: "ChatGPT called Farol and reached this Mac.",
    stale:
      "The selected app or connection changed. Check the current app before continuing.",
    failed:
      "The app name was not saved. Try again; if it keeps failing, quit and reopen Farol.",
  });
};
