// When the setup step "sign in" is done, and what is said of it.
import { SIGN_IN_PAGE_NOT_READY } from "../../../../../src/ui/remedy";
import { signInPresentation } from "../../../../../src/ui/renderer/sign-in-presentation";
import { savedSettings, type StepCheck } from "../../checkpoint/model";
import { readStep } from "../../checkpoint/read";
import { tellStep } from "../../checkpoint/tell";
import { connectorVerificationInFlight } from "../../computer/connection/verifying";

export const signInStep: StepCheck = (
  snapshot,
  inputsChanged = false,
  local = [],
) => {
  const settings = savedSettings(snapshot);
  const observation = snapshot.signInObservation;
  // A page Farol sees signed out. Anything less sure says nothing.
  const signedOut = signInPresentation(snapshot).label === "Signed out";
  // Sign-in is a first-run setup step. Once setup is finished, a missing or
  // stale check is not a connection problem and must not be renewed.
  if (settings?.setup.journey.dismissed === true && !signedOut)
    return {
      state: "success",
      allowed: true,
      cause: "Signed in during setup.",
      waited: null,
      action: null,
      actionError: null,
      failures: [],
    };
  const unread = observation?.state === "unknown";
  const browserCheckRunning =
    unread && connectorVerificationInFlight(snapshot, local);
  const seen = readStep(snapshot, inputsChanged, local, {
    step: "signin",
    commands: ["chatgpt.verify", "chatgpt.open-sign-in"],
    confirming: ["chatgpt.verify"],
    fence: "chat",
    checked: Boolean(
      snapshot.setupSignInCheck || settings?.setup.chatgpt.verified,
    ),
    reading: observation?.pending === true || browserCheckRunning,
    undone: signedOut,
    unread,
  });
  const pageNotReady = seen.refusal?.code === "CHATGPT_ROUTE_UNAVAILABLE";
  return tellStep(seen, {
    label: "Sign-in",
    success:
      "Your ChatGPT sign-in is confirmed. Continue to choose workspaces.",
    stale:
      "Sign-in needs a fresh check in this window. Choose Check sign-in to continue.",
    unfinished: signedOut
      ? "ChatGPT is signed out. Choose Sign in, then return here."
      : null,
    unread:
      "Farol could not read your ChatGPT sign-in status. Choose Check again to read the current session.",
    reading: browserCheckRunning
      ? "The connection test is using ChatGPT. Sign-in will be checked again automatically when it finishes."
      : null,
    refused: pageNotReady ? SIGN_IN_PAGE_NOT_READY : null,
    failed:
      "Sign-in could not be checked. Try again; if it keeps failing, quit and reopen Farol.",
    leads: pageNotReady ? { kind: "chatgpt", label: "Open ChatGPT" } : null,
  });
};
