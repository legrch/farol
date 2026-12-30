import { setupChecklist } from "../setup/checklist";
import { Group } from "../../kit/group";
import { SupportGroup } from "./support";
import { type PageProps } from "../../command/dispatch/actions";
import { codexNotice } from "./codex";

export function General({ snapshot, settings, facade, actions }: PageProps) {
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
