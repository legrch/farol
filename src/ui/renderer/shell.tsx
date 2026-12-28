import { ConnectionTestButton } from "../../../apps/desktop/renderer/computer/check/probe";
import { fullCheckNotSent } from "../../../apps/desktop/renderer/fullcheck";
import { ChatBrowser } from "../../../apps/desktop/renderer/browser";
import { PageNoticeBar } from "../../../apps/desktop/renderer/notice";
import { Activity } from "../../../apps/desktop/renderer/computer/activity/activity";
import type { ActivityFilter } from "../../../apps/desktop/renderer/computer/activity/model";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { CSSProperties } from "react";
import { isCompactShell, shellGeometry } from "../../pkg/shell-layout/geometry";
import { useRenderer } from "./services";
import {
  sidebarWidth,
  sidebarPreferenceKey,
} from "../../../apps/desktop/renderer/sidebar";
import { PanelBoundary } from "./boundary";
import { Settings } from "../../../apps/desktop/renderer/pages/settings/settings";
import { useSetupIntents } from "../../../apps/desktop/renderer/feedback";
import { UnresolvedSheet } from "../../../apps/desktop/renderer/unresolved";
import type { WindowSnapshot } from "./contract";
import { unresolvedActions } from "../../../apps/desktop/renderer/actions";
import { connectionPresentation } from "../../../apps/desktop/renderer/computer/connection/model";
import { TaskEditor } from "./task";
import { Home } from "../../../apps/desktop/renderer/pages/home/home";
import { DeepTestPrompt } from "./deep";
import { Setup } from "../../../apps/desktop/renderer/pages/setup/setup";
import { ChatDirect } from "../../../apps/desktop/renderer/chat/direct/direct";
import { ChatReadonly } from "../../../apps/desktop/renderer/chat/readonly/page";
import { RetiredReplies } from "../../../apps/desktop/renderer/chat/archive/retired";
import { SavedAnswers } from "../../../apps/desktop/renderer/chat/history/saved";
import { setupChecklist } from "../../../apps/desktop/renderer/pages/setup/checklist";
import { Icon } from "../../../apps/desktop/renderer/icon";
import { Overlay } from "../../../apps/desktop/renderer/overlay";
import { keepFocus } from "../../../apps/desktop/renderer/focus";
import { Update } from "../../../apps/desktop/renderer/release/update/sheet";
import { Search } from "../../../apps/desktop/renderer/search";
import { pages } from "../../../apps/desktop/renderer/pages";
import { title } from "../../../apps/desktop/renderer/heading";
import { EngineLine, EngineStopped } from "./notice";
import { UpdateNotice } from "../../../apps/desktop/renderer/release/update/notice";
import { engineDown } from "../../pkg/ipc/runtime";
import { updateVersionLabel } from "../../../apps/desktop/renderer/release/update/model";
export function Shell() {
  const { snapshot, facade } = useRenderer();
  const state = snapshot;
  const destination = state.destination;
  const deepTestIntent = Object.values(state.intents)
    .filter((intent) => intent.id.startsWith("deep-test:run:"))
    .at(-1);
  const [activityFilter, setActivityFilter] = useState<ActivityFilter>("all");
  const stage = useRef<HTMLElement>(null);
  const frame = useRef<HTMLDivElement>(null);
  useEffect(() => keepFocus(frame.current!), []);
  const deepTestMenuItem = useRef<HTMLButtonElement>(null);
  const deepTestBusy = useRef(false);
  // A Full check refused over an earlier task's unread result: reading it and
  // saying so is the owner's one step. Kept for that refusal only.
  const [earlierResult, setEarlierResult] = useState<{
    refusal: string;
    state: "clearing" | "cleared" | "kept";
  } | null>(null);
  const earlier =
    earlierResult?.refusal === deepTestIntent?.id ? earlierResult : null;
  const unreadResult =
    deepTestIntent?.state === "refused" &&
    deepTestIntent.code === "CHATGPT_TASK_RESULT_UNREAD";
  const clearEarlierResult = async (refusal: string) => {
    setEarlierResult({ refusal, state: "clearing" });
    let cleared = false;
    try {
      const read = await facade.configure(
        { kind: "chatgpt.recover-task-result" },
        `chat-task:recover:${crypto.randomUUID()}`,
      );
      if (read.state === "applied" && read.retainedTask) {
        const acknowledged = await facade.configure(
          {
            kind: "chatgpt.ack-task-result",
            operationId: read.retainedTask,
          },
          `chat-task:ack:${read.retainedTask}`,
        );
        cleared = acknowledged.state === "applied";
      }
    } catch {
      // Neither call is repeated by itself.
    }
    setEarlierResult({ refusal, state: cleared ? "cleared" : "kept" });
  };
  const activityHeading = useRef<HTMLHeadingElement>(null);
  const preferenceLoaded = useRef(false);
  const scrollPositions = useRef(
    new WeakMap<WindowSnapshot["destination"], { top: number; left: number }>(),
  );
  useLayoutEffect(() => {
    if (stage.current) {
      const saved = scrollPositions.current.get(destination);
      stage.current.scrollTop = saved?.top ?? 0;
      stage.current.scrollLeft = saved?.left ?? 0;
    }
  }, [destination]);
  const [compactWindow, setCompactWindow] = useState(() =>
    isCompactShell(window.innerWidth),
  );
  useEffect(() => {
    const resize = () => {
      setCompactWindow(isCompactShell(window.innerWidth));
      facade.presentation();
    };
    window.addEventListener("resize", resize);
    return () => window.removeEventListener("resize", resize);
  }, [facade]);
  const expanded = state.sidebar === "full" && !compactWindow;
  // Ignore the retired page-list width. This preference controls only labels.
  useEffect(() => {
    if (state.status !== "current") return;
    if (!preferenceLoaded.current) {
      preferenceLoaded.current = true;
      try {
        const saved = localStorage.getItem(sidebarPreferenceKey);
        if ((saved === "full" || saved === "rail") && saved !== state.sidebar) {
          facade.toggleSidebar(false);
          return;
        }
      } catch {
        /* Retain the active preference when storage is unavailable. */
      }
    }
    try {
      localStorage.setItem(sidebarPreferenceKey, state.sidebar);
    } catch {
      /* Storage does not grant authority. */
    }
  }, [facade, state.sidebar, state.status]);
  const settings = destination.area === "settings";
  const [setupInputsChanged, setSetupInputsChanged] = useState(false);
  const [versionDetailsPinned, setVersionDetailsPinned] = useState(false);
  const [versionDetailsDismissed, setVersionDetailsDismissed] = useState(false);
  const retained = useSetupIntents(facade, state);
  const setupProgress = setupChecklist(state, setupInputsChanged, retained);
  const setupEntries = setupProgress.entries;
  const setupReadyCount = setupEntries.filter(
    (entry) => entry.liveState === "verified",
  ).length;
  const connectionState = connectionPresentation(state, retained);
  const showSetupCount =
    !setupProgress.completed &&
    state.status === "current" &&
    state.runtime === "ready" &&
    state.configuration?.status === "ready" &&
    !connectionState.checking &&
    !setupEntries.some((entry) => entry.liveState === "pending") &&
    setupReadyCount < setupEntries.length;
  const connected = connectionState.connected;
  const down = engineDown(state.engine);
  const connectionLabel = connectionState.label;
  const version = state.installedVersion;
  const versionDetails = version
    ? [
        `Farol ${version.version}${state.environment === "dev" ? " · Dev" : state.environment === "owner-preview" ? " · Owner Preview" : ""}`,
        ...(version.buildVersion ? [`Build ${version.buildVersion}`] : []),
        `Built ${new Date(version.builtAt).toLocaleString("en-US")}`,
        `Source ${version.sourceCommit.slice(0, 12)}${version.sourceDirty ? " (dirty)" : ""}`,
        ...(state.buildId ? [`Build ID ${state.buildId}`] : []),
      ].join("\n")
    : null;
  const sidebarLabel = expanded ? "Collapse sidebar" : "Expand sidebar";
  const updateRailLabel =
    state.update.phase === "available"
      ? "Update available"
      : state.update.phase === "ready"
        ? state.update.deferred
          ? "Update downloaded, saved for later"
          : "Update ready"
        : state.update.phase === "failed"
          ? "Update needs attention"
          : state.update.phase === "downloading" ||
              state.update.phase === "applying"
            ? "Update in progress"
            : null;
  // The dot on the update button says this much without a word.
  const unseen =
    "notice" in state.update && state.update.notice && !state.update.notice.seen
      ? ", not seen yet"
      : "";
  useEffect(() => {
    const listener = (event: KeyboardEvent) => {
      if (event.isComposing || event.repeat) return;
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        facade.overlay("search");
      } else if (event.key === "Escape") {
        setVersionDetailsPinned(false);
        facade.dismissOverlay();
      }
    };
    window.addEventListener("keydown", listener);
    return () => {
      window.removeEventListener("keydown", listener);
    };
  }, [facade]);
  return (
    <div
      ref={frame}
      className="desktop"
      data-theme={state.appearance.theme}
      data-accent={state.appearance.accent}
      data-font={state.appearance.font}
      data-sidebar={expanded ? "full" : "rail"}
      data-window-active={state.window.focused}
      style={
        {
          "--rail-width": `${sidebarWidth(expanded, compactWindow)}px`,
          "--toolbar-height": `${shellGeometry.windowBar}px`,
        } as CSSProperties
      }
    >
      <header className="toolbar" data-window-drag-region="shell">
        <div className="navigation-chrome">
          <div className="traffic-light-space" />
          <button
            aria-label="Back"
            disabled={
              !(
                state.back ||
                (destination.area === "chatgpt" &&
                  state.browserHistory?.taskId === destination.taskId &&
                  state.browserHistory.back)
              )
            }
            onClick={() => facade.travel(-1)}
          >
            <Icon name="back" />
          </button>
          <button
            aria-label="Forward"
            disabled={
              !(
                state.forward ||
                (destination.area === "chatgpt" &&
                  state.browserHistory?.taskId === destination.taskId &&
                  state.browserHistory.forward)
              )
            }
            onClick={() => facade.travel(1)}
          >
            <Icon name="forward" />
          </button>
          <button
            title={`${sidebarLabel}${state.shortcuts.sidebar === "off" ? "" : ` (⌃⌘${state.shortcuts.sidebar.toUpperCase()})`}${compactWindow ? " — widen the window to show labels" : ""}`}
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
            <h1 ref={activityHeading} tabIndex={-1}>
              {title(state, activityFilter)}
            </h1>
          ) : (
            <strong>{title(state, activityFilter)}</strong>
          )}
          {destination.area === "chatgpt" && state.route === "failed" && (
            <small role="status">ChatGPT page load failed</small>
          )}
          <EngineLine state={state.engine} restarts={state.engineRestarts} />
          {state.environment === "dev" && <small>Development</small>}
          {state.environment === "owner-preview" && <small>Preview</small>}
        </div>
        {destination.area === "chatgpt" &&
          !destination.connectionCheckReturn &&
          state.setupSignInReturn && (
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
        {destination.area === "chatgpt" &&
          destination.connectionCheckReturn && (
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
          !state.setupSignInReturn &&
          !down && (
            <ConnectionTestButton
              facade={facade}
              toolbar
              manualFeedback={
                !deepTestIntent
                  ? ""
                  : deepTestIntent.state === "pending"
                    ? "Preparing Full check…"
                    : deepTestIntent.state === "unknown"
                      ? "Could not confirm whether the Full check was sent. Check this chat; you can run it again."
                      : earlier?.state === "cleared"
                        ? "The earlier result is cleared. Choose Full check again."
                        : earlier?.state === "kept"
                          ? "The earlier result could not be cleared. Quit and reopen Farol, then choose Full check again."
                          : deepTestIntent.state === "refused"
                            ? fullCheckNotSent(deepTestIntent.code)
                            : "Full check sent. View ChatGPT."
              }
              manualStep={
                unreadResult && (!earlier || earlier.state === "clearing")
                  ? {
                      label: "Clear earlier result",
                      run: () => {
                        if (!earlier)
                          void clearEarlierResult(deepTestIntent.id);
                      },
                    }
                  : undefined
              }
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
                    area === "setup" && showSetupCount
                      ? "setup-check-count"
                      : undefined
                  }
                  title={`${label} · ${detail}`}
                  aria-current={destination.area === area ? "page" : undefined}
                  onClick={() => facade.navigate({ area })}
                >
                  <Icon name={area} />
                  <span className="rail-label">{label}</span>
                  {area === "setup" && showSetupCount && (
                    <span
                      id="setup-check-count"
                      className="setup-count rail-label"
                    >
                      {setupReadyCount} of {setupEntries.length}
                    </span>
                  )}
                </button>
              );
            })}
          </>
        )}
        <div className="rail-footer">
          {updateRailLabel && (
            <button
              className="update-action"
              aria-label={`${updateRailLabel}${unseen}`}
              title={
                state.update.phase === "available" ||
                state.update.phase === "ready"
                  ? `${updateRailLabel}: ${updateVersionLabel(state.update.version)}${unseen}`
                  : `${updateRailLabel}${unseen}`
              }
              aria-description={
                state.update.phase === "available" ||
                state.update.phase === "ready"
                  ? `Version ${updateVersionLabel(state.update.version)}`
                  : undefined
              }
              onClick={() => facade.openUpdates()}
            >
              <Icon
                name={
                  state.update.phase === "failed" ? "attention" : "download"
                }
              />
              <span className="rail-label">
                {updateRailLabel}
                {(state.update.phase === "available" ||
                  state.update.phase === "ready") &&
                  ` · ${updateVersionLabel(state.update.version)}`}
              </span>
              {unseen && <span className="update-dot" aria-hidden="true" />}
            </button>
          )}
          <div
            className="rail-connection"
            data-connected={connected}
            data-attention={connectionState.attention}
            data-checking={connectionState.checking}
            role="status"
            aria-label={connectionLabel}
            title={connectionLabel}
            tabIndex={0}
          >
            <span className="connection-dot" aria-hidden="true" />
            <span className="rail-label">{connectionState.text}</span>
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
          {version && versionDetails && (
            <button
              type="button"
              className="rail-version"
              aria-label={`Farol ${version.version} build details`}
              aria-describedby="version-build-details"
              aria-expanded={versionDetailsPinned}
              data-dismissed={versionDetailsDismissed}
              onMouseEnter={() => setVersionDetailsDismissed(false)}
              onFocus={() => setVersionDetailsDismissed(false)}
              onClick={() => {
                setVersionDetailsPinned(!versionDetailsPinned);
                setVersionDetailsDismissed(versionDetailsPinned);
              }}
              onBlur={() => {
                setVersionDetailsPinned(false);
                setVersionDetailsDismissed(true);
              }}
              onKeyDown={(event) => {
                if (event.key === "Escape") {
                  setVersionDetailsPinned(false);
                  setVersionDetailsDismissed(true);
                }
              }}
            >
              <span className="rail-version-label">
                v{version.version}
                {state.environment === "dev" ? " · Dev" : ""}
              </span>
              <span className="rail-version-compact" aria-hidden="true">
                {version.version}
              </span>
              <span
                id="version-build-details"
                className="rail-version-tooltip"
                role="tooltip"
              >
                {versionDetails}
              </span>
            </button>
          )}
        </div>
      </nav>
      <main
        ref={stage}
        className="stage"
        inert={state.overlay !== "none"}
        onScrollCapture={(event) => {
          if (event.target !== event.currentTarget) return;
          // Save the displayed entry before navigation changes or clamps its DOM.
          scrollPositions.current.set(destination, {
            top: event.currentTarget.scrollTop,
            left: event.currentTarget.scrollLeft,
          });
        }}
      >
        {destination.area === "chatgpt" &&
          !destination.taskId &&
          state.pageNotice && (
            <PageNoticeBar
              notice={state.pageNotice}
              onAnswer={(action, id) => facade.answerPageNotice?.(action, id)}
            />
          )}
        <EngineStopped snapshot={state} facade={facade} />
        {/* The engine explains a stale window only when it was just read. */}
        {state.status !== "current" &&
          !(
            state.status === "stale" &&
            engineDown(state.engine) &&
            !state.readFailed
          ) && (
            <div className="notice" role="status">
              {state.status === "starting"
                ? "Connecting to Farol…"
                : state.status === "incompatible"
                  ? "This renderer and host could not agree on their schema."
                  : state.status === "unavailable"
                    ? "Farol state is unavailable."
                    : "State is stale. Observe current state before changing access."}
              <button onClick={() => void facade.refresh()}>
                Refresh state
              </button>
            </div>
          )}
        <PanelBoundary key={destination.area}>
          {destination.area === "home" ? (
            <Home snapshot={state} facade={facade} />
          ) : destination.area === "setup" ? (
            <Setup
              snapshot={state}
              facade={facade}
              onInputsChanged={setSetupInputsChanged}
            />
          ) : destination.area === "settings" ? (
            <Settings snapshot={state} facade={facade} />
          ) : destination.area === "activity" ? (
            <div className="activity-page">
              {unresolvedActions(state, retained).some(
                (action) => !action.inProgress,
              ) && (
                <button onClick={() => facade.overlay("unresolved-actions")}>
                  Review unresolved actions
                </button>
              )}
              <Activity
                snapshot={state}
                facade={facade}
                filter={activityFilter}
                onFilter={setActivityFilter}
                showList={true}
                heading={activityHeading}
              />
            </div>
          ) : (
            <ChatBrowser snapshot={state} facade={facade} />
          )}
        </PanelBoundary>
      </main>
      <UpdateNotice snapshot={state} facade={facade} />
      {state.overlay === "connection-tests" && (
        <Overlay
          title="Checks"
          className="connection-tests-menu"
          initialFocus={deepTestMenuItem}
          onClose={() => facade.overlay("none")}
        >
          <button
            ref={deepTestMenuItem}
            disabled={
              state.status !== "current" || Boolean(deepTestIntent?.inFlight)
            }
            onClick={() => {
              if (deepTestBusy.current) return;
              deepTestBusy.current = true;
              const operationId = crypto.randomUUID();
              const taskId = state.destination.taskId;
              facade.overlay("none");
              void facade
                .configure(
                  { kind: "chatgpt.run-deep-test", operationId, taskId },
                  `deep-test:run:${operationId}`,
                )
                .then((result) => {
                  // The toolbar now says how it ended, so the retained result
                  // is delivered. Left unacknowledged it would hold back an
                  // update until the owner found it.
                  if (!result.deepTestRetained) return;
                  void facade
                    .configure(
                      { kind: "chatgpt.ack-deep-test", operationId },
                      `deep-test:ack:${operationId}`,
                    )
                    .catch(() => undefined);
                })
                .catch(() => facade.markDeepTestUnconfirmed(operationId))
                .finally(() => {
                  deepTestBusy.current = false;
                });
            }}
          >
            Full check
          </button>
          <button disabled={down} onClick={() => facade.overlay("deep-test")}>
            Previous check results
          </button>
        </Overlay>
      )}
      {state.overlay === "deep-test" && (
        <Overlay
          title="Previous check results"
          className="deep-test-sheet"
          onClose={() => facade.overlay("none")}
        >
          <DeepTestPrompt snapshot={state} facade={facade} />
        </Overlay>
      )}
      {state.overlay === "chat-conversations" && (
        <Overlay
          title="Chat conversations"
          onClose={() => facade.overlay("none")}
        >
          <PanelBoundary>
            {destination.area === "chatgpt" &&
              state.tasks.tasks.some((task) => task.agent) && (
                <nav className="chat-work-list" aria-label="Farol work">
                  <h2>Farol work</h2>
                  {state.tasks.tasks
                    .filter((task) => task.agent)
                    .map((task) => (
                      <button
                        key={task.taskId}
                        aria-current={
                          destination.area === "chatgpt" &&
                          destination.taskId === task.taskId
                            ? "page"
                            : undefined
                        }
                        onClick={() => {
                          const latest = facade.getSnapshot();
                          const currentTask = latest.tasks.tasks.find(
                            (item) =>
                              item.taskId === task.taskId &&
                              item.sessionId === task.sessionId &&
                              item.turnId === task.turnId,
                          );
                          if (
                            latest.status !== "current" ||
                            latest.runtime !== "ready" ||
                            !currentTask?.agent ||
                            currentTask.agent.observation === "unavailable"
                          )
                            return;
                          facade.navigate({
                            area: "chatgpt",
                            taskId: currentTask.taskId,
                          });
                          const afterNavigation = facade.getSnapshot();
                          const activationTask =
                            afterNavigation.tasks.tasks.find(
                              (item) =>
                                item.taskId === currentTask.taskId &&
                                item.sessionId === currentTask.sessionId &&
                                item.turnId === currentTask.turnId,
                            );
                          if (
                            afterNavigation.status !== "current" ||
                            afterNavigation.runtime !== "ready" ||
                            !activationTask?.agent ||
                            activationTask.agent.observation === "unavailable"
                          )
                            return;
                          void facade.task(
                            {
                              kind: "task.activate",
                              taskId: activationTask.taskId,
                            },
                            `activate:${activationTask.taskId}`,
                          );
                        }}
                      >
                        <Icon name="chatgpt" />
                        <span>
                          {task.label}
                          <small>
                            {task.agent?.phase.replaceAll("_", " ")}
                          </small>
                        </span>
                      </button>
                    ))}
                </nav>
              )}
            <ChatDirect snapshot={state} facade={facade} />
            <ChatReadonly snapshot={state} facade={facade} />
            <SavedAnswers snapshot={state} facade={facade} />
            <RetiredReplies snapshot={state} facade={facade} />
          </PanelBoundary>
        </Overlay>
      )}
      {state.overlay === "activity" && (
        <Overlay title="Recorded event" onClose={() => facade.overlay("none")}>
          <Activity
            snapshot={state}
            facade={facade}
            filter={activityFilter}
            onFilter={setActivityFilter}
            showList={false}
            heading={activityHeading}
          />
        </Overlay>
      )}
      {state.overlay === "search" && (
        <Search snapshot={state} facade={facade} />
      )}{" "}
      {state.overlay === "update-recovery" && (
        <Update snapshot={state} facade={facade} />
      )}{" "}
      {state.overlay === "unresolved-actions" && (
        <Overlay
          title="Unresolved actions"
          className="unresolved-actions-sheet"
          onClose={() => facade.overlay("none")}
        >
          <UnresolvedSheet snapshot={state} facade={facade} />
        </Overlay>
      )}
      {state.overlay === "task" && (
        <Overlay title="Chat options" onClose={() => facade.overlay("none")}>
          <TaskEditor
            key={destination.taskId}
            snapshot={state}
            facade={facade}
          />
        </Overlay>
      )}
    </div>
  );
}
