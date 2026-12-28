import type { RendererFacade } from "../contract/facade";
import type { WindowSnapshot } from "../contract/snapshot";
import { engineDown } from "../../../../src/pkg/ipc/runtime";
import { signInOpenSaid } from "../chat/session/words";

export function ChatBrowser({
  snapshot,
  facade,
}: {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
}) {
  // Nothing about the page can be told or done while the engine is down.
  if (engineDown(snapshot.engine)) return null;
  const intentions = [
    "chatgpt.present-browser",
    "chatgpt.open-browser",
    "chatgpt.open-sign-in",
  ] as const;
  const relevant = intentions
    .map((kind) => snapshot.intents[`settings:${kind}:`])
    .filter((intent) => intent && intent.state !== "applied");
  // Explicit navigation owns presentation; mounting this placeholder never
  // opens a browser. Retain pending and uncertain command outcomes separately
  // from the ambient route status.
  if (snapshot.route === "loaded" && relevant.length === 0) return null;
  const unknown = relevant.some((intent) => intent?.state === "unknown");
  const pending = relevant.some((intent) => intent?.state === "pending");
  const failed = snapshot.route === "failed" || relevant.length > 0;
  const signingIn =
    !unknown &&
    !pending &&
    relevant.some((intent) => intent?.code === "CHATGPT_SIGN_IN_IN_PROGRESS");
  const setupDone =
    snapshot.configuration?.status === "ready" &&
    snapshot.configuration.settings.setup.journey.dismissed;
  return (
    <div className="native-browser-placeholder">
      <p
        className="notice"
        role={unknown || (failed && !pending) ? "alert" : "status"}
      >
        {unknown
          ? "Opening ChatGPT is unconfirmed. Review Unresolved actions before repeating this action."
          : pending
            ? "Opening ChatGPT…"
            : signingIn
              ? signInOpenSaid(Boolean(setupDone))
              : failed
                ? snapshot.route === "failed"
                  ? "ChatGPT could not be opened. The page failed to load, crashed or stopped responding. Reload it, or check Connection in Setup."
                  : "ChatGPT could not be opened. Check Connection in Setup for details."
                : "ChatGPT page status has not been confirmed. Check Connection for details."}
      </p>
      {(unknown ||
        pending ||
        (!snapshot.setupSignInReturn && !(signingIn && setupDone))) && (
        <div className="control-row">
          <button
            onClick={() =>
              unknown || pending
                ? facade.overlay("unresolved-actions")
                : facade.navigate({
                    area: "setup",
                    setupStep: signingIn ? "signin" : "connection",
                  })
            }
          >
            {unknown || pending
              ? "Unresolved actions"
              : signingIn
                ? "Sign-in"
                : "Connection"}
          </button>
        </div>
      )}
      {!unknown && !pending && snapshot.route === "failed" && (
        <div className="control-row">
          <button
            onClick={() =>
              void facade.configure(
                { kind: "chatgpt.open-browser" },
                "settings:chatgpt.open-browser:",
              )
            }
          >
            Reload ChatGPT
          </button>
        </div>
      )}
    </div>
  );
}
