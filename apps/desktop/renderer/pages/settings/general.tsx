import { useState } from "react";
import { setupChecklist } from "../setup/checklist";
import {
  automaticUpdateAvailable,
  automaticUpdateEnabled,
  checkResultSentence,
  preferenceNotice,
  updateCheckAllowed,
  updateCommandState,
} from "../../release/update/model";
import { Group } from "../../kit/group";
import { Command } from "../../command/controls/button";
import { type Actions, type PageProps } from "../../command/dispatch/actions";
import { codexNotice } from "./codex";

// Also shown where the settings were never read and no page can stand.
export function SupportGroup({ actions }: { actions: Actions }) {
  return (
    <Group title="Something wrong?">
      <p className="description">
        Save a support file and attach it to a GitHub issue. It holds no
        messages, keys or file contents.
      </p>
      <Command actions={actions} command={{ kind: "support.export" }}>
        Save support file…
      </Command>
    </Group>
  );
}

export function General({ snapshot, settings, facade, actions }: PageProps) {
  const codex = codexNotice(settings);
  const [checking, setChecking] = useState(false);
  const [updateMessage, setUpdateMessage] = useState("");
  const checklist = setupChecklist(snapshot);
  const notice = preferenceNotice(snapshot);
  return (
    <>
      <h2>General</h2>
      <section className="settings-setup-status" aria-label="Setup status">
        <div>
          <h3>
            {checklist.completed || checklist.ready
              ? "Farol is set up"
              : "Finish setting up Farol"}
          </h3>
          <p className="description">
            Sign-in, workspaces, connection and ChatGPT live in Setup.
          </p>
        </div>
        <button
          type="button"
          className="subtle"
          onClick={() =>
            facade.navigate({ area: "setup", setupStep: "overview" })
          }
        >
          Open Setup
        </button>
      </section>
      <div className="settings-update-controls">
        <Group title="Updates" showTitle={false}>
          <label className="setting-row">
            Install updates automatically
            <input
              type="checkbox"
              aria-label="Install updates automatically"
              checked={
                snapshot.environment === "preview" &&
                automaticUpdateEnabled(snapshot.update)
              }
              disabled={!automaticUpdateAvailable(snapshot)}
              onChange={(event) => {
                if (automaticUpdateAvailable(facade.getSnapshot()))
                  void facade.setAutomaticDownloads(
                    event.currentTarget.checked,
                  );
              }}
            />
          </label>
          {notice && (
            <p
              className="description"
              role={notice.status ? "status" : undefined}
            >
              {notice.text}
            </p>
          )}
          <div className="setting-row">
            <span>Version</span>
            <span>
              {snapshot.installedVersion?.version ?? "Unavailable"}
              {snapshot.installedVersion?.buildVersion
                ? ` · ${snapshot.installedVersion.buildVersion}`
                : ""}
            </span>
            <button
              type="button"
              className="text-button"
              disabled={
                checking ||
                snapshot.environment !== "preview" ||
                snapshot.status !== "current" ||
                snapshot.runtime !== "ready" ||
                !updateCheckAllowed(snapshot.update) ||
                updateCommandState(snapshot.intents) !== null
              }
              onClick={async () => {
                if (!updateCheckAllowed(facade.getSnapshot().update)) return;
                setChecking(true);
                try {
                  const result = await facade.update("check");
                  setUpdateMessage(
                    checkResultSentence(
                      result.state,
                      facade.getSnapshot().update,
                    ),
                  );
                } finally {
                  setChecking(false);
                }
              }}
            >
              {checking ? "Checking…" : "Check for updates"}
            </button>
            <button
              className="subtle"
              onClick={() => facade.overlay("update-recovery")}
            >
              Update recovery…
            </button>
          </div>
          {updateMessage && (
            <p className="description" role="status">
              {updateMessage}
            </p>
          )}
        </Group>
      </div>
      {codex && (
        <Group title="Codex">
          <p className="description" role="status">
            {codex}
          </p>
        </Group>
      )}
      <SupportGroup actions={actions} />
    </>
  );
}
