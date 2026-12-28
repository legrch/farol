import { Icon } from "../icon";
import { connectionPresentation } from "../computer/connection/model";
import type { useSetupIntents } from "../feedback";
import { setupChecklist } from "../pages/setup/checklist";
import type {
  RendererFacade,
  WindowSnapshot,
} from "../../../../src/ui/renderer/contract";
import { setupCount, updateButton } from "./model";
import { pages } from "./pages";
import { Version } from "./version";

export function Rail({
  snapshot,
  facade,
  retained,
  inputsChanged,
}: Readonly<{
  snapshot: WindowSnapshot;
  facade: RendererFacade;
  retained: ReturnType<typeof useSetupIntents>;
  /** Whether the setup page holds inputs that were not saved. */
  inputsChanged: boolean;
}>) {
  const destination = snapshot.destination;
  const settings = destination.area === "settings";
  const connection = connectionPresentation(snapshot, retained);
  const count = setupCount(
    snapshot,
    setupChecklist(snapshot, inputsChanged, retained),
    connection,
  );
  const update = updateButton(snapshot.update);
  return (
    <nav
      id="main-sidebar"
      className="rail"
      aria-label={settings ? "Settings navigation" : "Sections"}
    >
      {settings ? (
        <>
          <button
            onClick={() => facade.navigate({ area: "home" })}
            aria-label="Back to Farol"
          >
            <Icon name="back" />
            <span className="rail-label">Back to Farol</span>
          </button>
          {pages.map(([page, label]) => (
            <button
              key={page}
              aria-label={label}
              aria-current={destination.page === page ? "page" : undefined}
              onClick={() => facade.navigate({ area: "settings", page })}
            >
              <Icon name={page} />
              <span className="rail-label">{label}</span>
            </button>
          ))}
        </>
      ) : (
        <>
          {(["home", "chatgpt", "activity", "setup"] as const).map((area) => {
            const label = {
              home: "Home",
              chatgpt: "ChatGPT",
              activity: "Activity",
              setup: "Setup",
            }[area];
            const detail =
              destination.area === area ? "Current page" : "Open page";
            return (
              <button
                key={area}
                aria-label={label}
                aria-describedby={
                  area === "setup" && count.shown
                    ? "setup-check-count"
                    : undefined
                }
                title={`${label} · ${detail}`}
                aria-current={destination.area === area ? "page" : undefined}
                onClick={() => facade.navigate({ area })}
              >
                <Icon name={area} />
                <span className="rail-label">{label}</span>
                {area === "setup" && count.shown && (
                  <span
                    id="setup-check-count"
                    className="setup-count rail-label"
                  >
                    {count.ready} of {count.total}
                  </span>
                )}
              </button>
            );
          })}
        </>
      )}
      <div className="rail-footer">
        {update && (
          <button
            className="update-action"
            aria-label={update.name}
            title={update.title}
            aria-description={update.description}
            onClick={() => facade.openUpdates()}
          >
            <Icon name={update.icon} />
            <span className="rail-label">
              {update.label}
              {update.version !== null && ` · ${update.version}`}
            </span>
            {update.unseen && (
              <span className="update-dot" aria-hidden="true" />
            )}
          </button>
        )}
        <div
          className="rail-connection"
          data-connected={connection.connected}
          data-attention={connection.attention}
          data-checking={connection.checking}
          role="status"
          aria-label={connection.label}
          title={connection.label}
          tabIndex={0}
        >
          <span className="connection-dot" aria-hidden="true" />
          <span className="rail-label">{connection.text}</span>
        </div>
        {!settings && (
          <button
            className="rail-bottom"
            aria-label="Settings"
            title={`Settings · ${settings ? "Current page" : "Open page"}`}
            aria-current={settings ? "page" : undefined}
            onClick={() =>
              facade.navigate({ area: "settings", page: "general" })
            }
          >
            <Icon name="settings" />
            <span className="rail-label">Settings</span>
          </button>
        )}
        <Version snapshot={snapshot} />
      </div>
    </nav>
  );
}
