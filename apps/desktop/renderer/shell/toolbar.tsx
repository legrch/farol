import type { RefObject } from "react";
import { engineDown } from "../../../../src/pkg/ipc/runtime";
import type {
  RendererFacade,
  WindowSnapshot,
} from "../../../../src/ui/renderer/contract";
import type { useFullCheck } from "../computer/check/full";
import { ConnectionTestButton } from "../computer/check/probe";
import type { ActivityFilter } from "../computer/activity/model";
import { Icon } from "../icon";
import { EngineLine } from "./engine";
import { title } from "./heading";
import { travelAllowed } from "./model";

export function Toolbar({
  snapshot,
  facade,
  expanded,
  compact,
  filter,
  heading,
  fullCheck,
}: Readonly<{
  snapshot: WindowSnapshot;
  facade: RendererFacade;
  expanded: boolean;
  compact: boolean;
  filter: ActivityFilter;
  /** The heading of the activity page, which takes the focus. */
  heading: RefObject<HTMLHeadingElement | null>;
  fullCheck: ReturnType<typeof useFullCheck>;
}>) {
  const destination = snapshot.destination;
  const settings = destination.area === "settings";
  const down = engineDown(snapshot.engine);
  const travel = travelAllowed(snapshot);
  const sidebarLabel = expanded ? "Collapse sidebar" : "Expand sidebar";
  return (
    <header className="toolbar" data-window-drag-region="shell">
      <div className="navigation-chrome">
        <div className="traffic-light-space" />
        <button
          aria-label="Back"
          disabled={!travel.back}
          onClick={() => facade.travel(-1)}
        >
          <Icon name="back" />
        </button>
        <button
          aria-label="Forward"
          disabled={!travel.forward}
          onClick={() => facade.travel(1)}
        >
          <Icon name="forward" />
        </button>
        <button
          title={`${sidebarLabel}${snapshot.shortcuts.sidebar === "off" ? "" : ` (⌃⌘${snapshot.shortcuts.sidebar.toUpperCase()})`}${compact ? " — widen the window to show labels" : ""}`}
          aria-label={sidebarLabel}
          aria-expanded={expanded}
          aria-controls="main-sidebar"
          onClick={() => facade.toggleSidebar(false)}
        >
          <Icon name="sidebar" />
        </button>
      </div>
      <div className="toolbar-title">
        {(settings || destination.area === "setup") && (
          <span>
            {settings
              ? "Settings"
              : destination.area === "setup"
                ? "Setup"
                : "Home"}{" "}
            <span className="separator">/</span>
          </span>
        )}
        {destination.area === "activity" ? (
          <h1 ref={heading} tabIndex={-1}>
            {title(snapshot, filter)}
          </h1>
        ) : (
          <strong>{title(snapshot, filter)}</strong>
        )}
        {destination.area === "chatgpt" && snapshot.route === "failed" && (
          <small role="status">ChatGPT page load failed</small>
        )}
        <EngineLine
          state={snapshot.engine}
          restarts={snapshot.engineRestarts}
        />
        {snapshot.environment === "dev" && <small>Development</small>}
        {snapshot.environment === "owner-preview" && <small>Preview</small>}
      </div>
      {destination.area === "chatgpt" &&
        !destination.connectionCheckReturn &&
        snapshot.setupSignInReturn && (
          <div className="sign-in-context" aria-label="Setup sign-in">
            <span>Setup · Sign in</span>
            <button
              className="connection-check-return"
              onClick={() => facade.returnToSetup()}
            >
              <Icon name="back" /> Back to setup
            </button>
          </div>
        )}
      {destination.area === "chatgpt" && destination.connectionCheckReturn && (
        <button
          className="connection-check-return"
          onClick={() =>
            facade.navigate({ area: "setup", setupStep: "attachment" })
          }
        >
          <Icon name="back" /> Back to setup
        </button>
      )}
      <button
        aria-label="Find a page"
        className="search-trigger"
        onClick={() => facade.overlay("search")}
      >
        <Icon name="search" />
        <span>Find a page</span>
        <kbd>⌘ K</kbd>
      </button>
      {destination.area === "chatgpt" &&
        !snapshot.setupSignInReturn &&
        !down && (
          <ConnectionTestButton
            facade={facade}
            toolbar
            manualFeedback={fullCheck.said}
            manualStep={fullCheck.step}
          />
        )}
      {destination.area === "chatgpt" && destination.taskId && !down && (
        <button
          aria-label="Chat options"
          onClick={() => {
            facade.overlay("task");
          }}
        >
          <Icon name="settings" />
        </button>
      )}
    </header>
  );
}
