// Sign-in in the commands that reach ChatGPT: the attempt one starts, the page it
// opens and the verification of the document that was seen signed in.
import type { ProductConfigurationCommand } from "../../../../../src/pkg/product-settings/contract";
import type { Destination } from "../../contract/destination";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Change } from "../../kit/change";
import { refused } from "../../kit/intent";
import type { Begin, Command } from "../../kit/steps";
import type { SignIn } from "./observation";

/** True when the destination is the setup sign-in step. */
export function onSetupSignIn(destination: Destination): boolean {
  return destination.area === "setup" && destination.setupStep === "signin";
}

/**
 * An owner sign-in attempt made from the setup sign-in step. It supersedes
 * the previous document's authenticated observation and verification.
 */
export function startsSignInAttempt(
  command: ProductConfigurationCommand,
  destination: Destination,
): boolean {
  return (
    (command.kind === "chatgpt.open-sign-in" ||
      command.kind === "chatgpt.open-browser") &&
    onSetupSignIn(destination)
  );
}

/**
 * The setup sign-in return a surface-opening command should record, or null
 * when it records none. An earlier return is kept if one exists.
 */
export function signInReturnTarget(
  command: ProductConfigurationCommand,
  requested: Destination,
): Destination | null {
  if (command.kind === "chatgpt.open-sign-in" || onSetupSignIn(requested))
    return {
      ...requested,
      area: "setup",
      page: "general",
      setupStep: "signin",
    } as Destination;
  return null;
}

/** Commands that can reveal a native surface, so navigation commits first. */
type SurfaceCommand = Command<
  | "chatgpt.open-sign-in"
  | "chatgpt.open-browser"
  | "connector.verify-app"
  | "connector.verify-separate-app"
>;

export type SurfacePorts = Readonly<{
  snapshot: () => WindowSnapshot;
  patch: (change: Change) => void;
  navigate: (destination: Partial<Destination>) => void;
  navigationRevision: () => number;
  signin: Pick<SignIn, "capture" | "startAttempt" | "recordReturnAttempt">;
}>;

export const openSurface =
  (window: SurfacePorts): Begin<SurfaceCommand> =>
  (command, intention, { destination: requested }) => {
    const attempt = startsSignInAttempt(command, requested)
      ? window.signin.capture()
      : null;
    return {
      prepare() {
        if (attempt) window.signin.startAttempt(attempt);
        const returnTarget = signInReturnTarget(command, requested);
        if (returnTarget)
          window.patch({
            setupSignInReturn:
              window.snapshot().setupSignInReturn ?? returnTarget,
          });
        // Commit renderer navigation before transport can reveal a native
        // surface. Host observations and late replies never own navigation.
        if (window.snapshot().destination !== requested) return null;
        const revision = window.navigationRevision();
        window.navigate({ area: "chatgpt", taskId: "" });
        const { destination, setupSignInReturn } = window.snapshot();
        if (
          attempt &&
          window.navigationRevision() === revision + 1 &&
          destination.area === "chatgpt" &&
          destination.taskId === "" &&
          setupSignInReturn
        )
          window.signin.recordReturnAttempt(setupSignInReturn, intention);
        return null;
      },
    };
  };

export const verify =
  (
    signin: Pick<
      SignIn,
      "capture" | "startVerification" | "settleVerification"
    >,
  ): Begin<Command<"chatgpt.verify">> =>
  () => {
    const asked = signin.capture();
    return {
      prepare() {
        signin.startVerification(asked);
        return null;
      },
      carries: (evidence) =>
        evidence.kind === "chatgpt.readiness"
          ? { chatGptReadiness: evidence }
          : {},
      settle(_answer, result) {
        signin.settleVerification(result, asked.observed);
        return null;
      },
    };
  };

/** Only the window's own bounded read observes sign-in. */
export const observeSignIn: Begin<Command<"chatgpt.observe-sign-in">> = (
  _command,
  intention,
) => ({
  instead: () =>
    Promise.resolve(refused(intention, "SIGN_IN_OBSERVATION_WINDOW_OWNED")),
});
