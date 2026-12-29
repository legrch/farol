import type { Ref } from "react";
import { Command } from "../../command/controls/button";
import { type Actions } from "../../command/dispatch/actions";
import { SetupWalkthrough } from "../../checkpoint/walkthrough";
import type { CheckPage } from "./model";

/** The app's section: how to add it, and what to type into ChatGPT. */
export function AppSection({
  app,
  actions,
  tunnelId,
  appName,
  checking,
  details,
  onName,
  onSave,
}: {
  app: CheckPage["app"];
  actions: Actions;
  tunnelId: string | null;
  appName: string;
  checking: boolean;
  details: Ref<HTMLDListElement>;
  onName(name: string): void;
  onSave(): void;
}) {
  return (
    <section aria-label="Create the ChatGPT app">
      <h3>{app.heading}</h3>

      <p className="description">{app.description}</p>
      <SetupWalkthrough
        kind="chatgpt"
        openLink={
          <Command
            className="text-button"
            actions={actions}
            command={{ kind: "onboarding.open-help", destination: "chatgpt" }}
          >
            Open ChatGPT Apps
          </Command>
        }
      />
      <p className="description setup-connection-hint">
        Use this Mac’s tunnel ID in ChatGPT. A matching app name does not
        guarantee that the app connects to this Mac.
      </p>
      <dl
        className="setup-app-values"
        ref={details}
        tabIndex={-1}
        aria-label="Connection details for this Mac"
      >
        <div>
          <dt>Name</dt>
          <dd>
            <input
              className="field"
              aria-label="ChatGPT app name"
              aria-invalid={!app.nameValid || undefined}
              aria-describedby={
                app.nameValid
                  ? "chatgpt-app-name-hint"
                  : "chatgpt-app-name-hint chatgpt-app-name-error"
              }
              value={appName}
              maxLength={64}
              disabled={
                checking || !actions.allowed("connector.select-chatgpt-app")
              }
              onChange={(event) => onName(event.currentTarget.value)}
            />
            <p className="description" id="chatgpt-app-name-hint">
              Use the exact name shown in ChatGPT. For a separate test app, use
              Farol Dev.
            </p>
            {app.offerSave && (
              <button
                type="button"
                className="subtle"
                disabled={
                  !app.nameValid ||
                  !actions.allowed("connector.select-chatgpt-app")
                }
                onClick={onSave}
              >
                Save app name
              </button>
            )}
            {!app.nameValid && (
              <p
                className="description"
                id="chatgpt-app-name-error"
                role="status"
              >
                Enter 1–64 letters, numbers, spaces, periods, underscores or
                hyphens. Start with a letter or number.
              </p>
            )}
          </dd>
        </div>
        <div>
          <dt>Connection</dt>
          <dd>Tunnel · {tunnelId ?? "Connect this Mac first"}</dd>
        </div>
        <div>
          <dt>App authentication</dt>
          <dd>
            No additional sign-in
            <p className="description">
              Choose None in the app’s authentication settings. Your ChatGPT
              account stays signed in separately.
            </p>
          </dd>
        </div>
      </dl>
    </section>
  );
}
