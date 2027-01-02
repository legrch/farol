// The sign-in step of Setup and Settings.
import { engineDown } from "../../../ipc/shell/runtime";
import { signInPresentation } from "./presentation";
import { retainedSetupIntents } from "../../command/feedback/feedback";
import { actionFeedback } from "../../command/feedback/words";
import { Command } from "../../command/controls/Command";
import { GateNotice } from "../../kit/GateNotice";
import { type PageProps } from "../../command/dispatch/actions";
import { signInStep } from "./step";

export function SignInStep({ snapshot, facade, actions }: PageProps) {
  const opened = snapshot.intents["settings:chatgpt.open-browser:"];
  const signIn = signInPresentation(snapshot);
  const order = (id: string) => snapshot.setupCheckOrder?.[id] ?? 0;
  const later = snapshot.intents["settings:chatgpt.open-sign-in:"];
  // An opening refused is old news once ChatGPT was reached since.
  const refused =
    opened?.state === "refused" &&
    !opened.cancelled &&
    !signIn.signedIn &&
    !signIn.pending &&
    !(later?.state === "applied" && order(later.id) > order(opened.id))
      ? opened
      : null;
  const verified = signInStep(
    snapshot,
    false,
    retainedSetupIntents(facade, snapshot),
  ).allowed;
  return (
    <section aria-label="ChatGPT sign-in">
      {verified || engineDown(snapshot.engine) ? null : (
        <>
          <p className="description">
            {signIn.pending
              ? "Checking sign-in…"
              : signIn.signedIn
                ? "You’re signed in. Check sign-in to continue."
                : "Sign in to your ChatGPT account, then return here."}
          </p>
          <Command
            actions={actions}
            className="primary"
            command={{
              kind: signIn.signedIn
                ? "chatgpt.verify"
                : signIn.unknown && !signIn.outcomeUnknown
                  ? "chatgpt.open-browser"
                  : "chatgpt.open-sign-in",
            }}
          >
            {signIn.signedIn
              ? "Check sign-in"
              : signIn.unknown && !signIn.outcomeUnknown
                ? "Open ChatGPT"
                : "Sign in"}
          </Command>
          {/* The step's gate reads checks and sign-ins, not this opening. */}
          {refused && (
            <GateNotice
              facade={facade}
              failures={[`${refused.id}#${order(refused.id)}`]}
              className="description"
            >
              {actionFeedback(refused)}
            </GateNotice>
          )}
        </>
      )}
    </section>
  );
}
