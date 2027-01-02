import type { UpdateState } from "../../../ipc/shell/state";
import { setupChecklist } from "../setup/checklist";
import { Group } from "../../kit/Group";
import { SupportGroup } from "./SupportGroup";
import { type PageProps } from "../../command/dispatch/actions";
import { codexNotice } from "./codex";

function updateMessage(update: NonNullable<UpdateState>): string {
  switch (update.state) {
    case "idle":
      return "Farol checks for updates every day.";
    case "checking":
      return "Checking for updates…";
    case "current":
      return "Farol is up to date.";
    case "ready":
      return `Farol ${update.version} is ready. It will install when you quit.`;
    case "failed":
      return "Farol couldn't check for updates. It will try again later.";
    case "blocked":
      return "Farol can't update from this folder. Move it to Applications and open it there.";
  }
}

export function General({ snapshot, settings, facade, actions }: PageProps) {
  const update = snapshot.updateState;
  const codex = codexNotice(settings);
  const checklist = setupChecklist(snapshot);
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
      <div className="setting-row settings-version">
        <span>Version</span>
        <span>
          {snapshot.installedVersion?.version ?? "Unavailable"}
          {snapshot.installedVersion?.buildVersion
            ? ` · ${snapshot.installedVersion.buildVersion}`
            : ""}
        </span>
      </div>
      {update && (
        <div className="setting-row settings-update">
          <span role="status">{updateMessage(update)}</span>
          {update.state !== "blocked" && (
            <button
              type="button"
              className="subtle"
              disabled={update.state === "checking" || snapshot.restarting}
              onClick={() =>
                void facade.update?.(
                  update.state === "ready" ? "restart" : "check",
                )
              }
            >
              {update.state === "ready"
                ? "Restart and Update"
                : "Check for Updates"}
            </button>
          )}
        </div>
      )}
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
