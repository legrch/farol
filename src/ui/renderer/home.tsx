import { useEffect, useMemo, useState } from "react";
import { commandAllowed } from "./command-eligibility";
import { KEEP_SETTINGS } from "../../../apps/desktop/renderer/computer/settings/held";
import { everyStepRefusal } from "../../../apps/desktop/renderer/computer/settings/refusals";
import { folderRefusal } from "../../../apps/desktop/renderer/computer/folder/refusals";
import { writtenRefusal } from "../../../apps/desktop/renderer/intents";
import {
  connectionUnderWay,
  homeView,
  type Progress,
} from "../../../apps/desktop/renderer/pages/home/model";
import {
  recentGroups,
  taskDestination,
} from "../../../apps/desktop/renderer/pages/home/rows";
import { useSetupIntents, retainedSetupIntents } from "./settings";
import type { RendererFacade, WindowSnapshot } from "./contract";

type Props = { snapshot: WindowSnapshot; facade: RendererFacade };

function ConnectionProgress({
  progress,
  facade,
}: {
  progress: Progress;
  facade: RendererFacade;
}) {
  const { title, detail, slowDetail, action, waits } = progress;
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    if (waits) return;
    const timer = setTimeout(() => setSlow(true), 30_000);
    return () => clearTimeout(timer);
  }, [waits]);
  const displayedTitle = slow ? "Taking longer than expected" : title;
  return (
    <section
      className="home-status-card home-connection-progress"
      role="status"
      aria-live="polite"
      aria-busy="true"
      aria-label={displayedTitle}
    >
      <span className="home-progress-spinner" aria-hidden="true" />
      <div>
        <h2>{displayedTitle}</h2>
        <p>{slow ? slowDetail : detail}</p>
      </div>
      {action === "view" ? (
        <button
          onClick={() => facade.navigate({ area: "chatgpt", taskId: "" })}
        >
          View check
        </button>
      ) : action === "checking" ? (
        <button disabled>Checking…</button>
      ) : null}
    </section>
  );
}

/** A read-only landing page with explicit local diagnostics on demand. */
export function Home({ snapshot, facade }: Props) {
  const local = useSetupIntents(facade, snapshot);
  const [checking, setChecking] = useState(false);
  const [checkResult, setCheckResult] = useState<string | null>(null);
  // The log holds up to 20000 rows: gone through when it changes, and not
  // whenever something else in the window does.
  const recent = useMemo(
    () => recentGroups(snapshot.activity),
    [snapshot.activity],
  );
  const connectionPending = useMemo(
    () => connectionUnderWay(snapshot.activity),
    [snapshot.activity],
  );
  const [keepResult, setKeepResult] = useState("");
  const view = homeView(snapshot, local, {
    checking,
    connectionPending,
    recent,
    keepResult,
  });
  async function checkNow() {
    const latest = facade.getSnapshot();
    if (
      checking ||
      !commandAllowed(
        latest,
        "connector.check-health",
        undefined,
        retainedSetupIntents(facade, latest),
      ) ||
      latest.update.phase === "applying"
    )
      return;
    setChecking(true);
    try {
      const result = await facade.configure(
        { kind: "connector.check-health" },
        "settings:connector.check-health:",
      );
      setCheckResult(
        result.state === "applied"
          ? `Connection check finished at ${new Date().toLocaleTimeString()}.`
          : result.state === "unknown"
            ? "The check has no confirmed result. Review Unresolved actions."
            : (everyStepRefusal(result) ??
              writtenRefusal(result) ??
              "The check could not finish. Review Setup."),
      );
    } finally {
      setChecking(false);
    }
  }
  async function keepSettings() {
    setKeepResult("");
    const result = await facade.configure(
      { kind: "computer.keep-settings" },
      "settings:computer.keep-settings:",
    );
    if (result.state === "applied") return;
    setKeepResult(
      result.state === "unknown"
        ? "Farol could not confirm that."
        : (everyStepRefusal(result) ??
            folderRefusal(result) ??
            "Farol did not take that. Open Setup and look at the folders."),
    );
  }
  const [connecting, setConnecting] = useState(false);
  // The one step where Farol will not connect by itself: a repair of what was
  // saved. A step that cannot be taken here opens the page that says why.
  async function connectNow() {
    const latest = facade.getSnapshot();
    const review = () =>
      facade.navigate({ area: "setup", setupStep: "connection" });
    if (
      !commandAllowed(
        latest,
        "connector.repair",
        undefined,
        retainedSetupIntents(facade, latest),
      ) ||
      latest.update.phase === "applying"
    )
      return review();
    setConnecting(true);
    try {
      const result = await facade.configure(
        { kind: "connector.repair" },
        "settings:connector.repair:",
      );
      if (result.state !== "applied") review();
    } finally {
      setConnecting(false);
    }
  }
  const { held, card, attention } = view;
  return (
    <div className="home-candidate" data-home-view="overview">
      <h1>Home</h1>
      {held ? (
        <section
          className="home-status-card home-health-warning"
          role="status"
          aria-label="Access change not recorded"
        >
          <div>
            <h2>{held.title}</h2>
            <p>{held.said}</p>
            {held.result ? <p>{held.result}</p> : null}
          </div>
          {held.keep ? (
            <button
              disabled={held.keep.disabled}
              onClick={() => void keepSettings()}
            >
              {KEEP_SETTINGS}
            </button>
          ) : null}
        </section>
      ) : null}
      {view.limited ? (
        <section
          className="home-status-card home-health-warning"
          role="status"
          aria-label="New session with limited tools"
        >
          <div>
            <h2>New session · tools limited</h2>
            <p>
              Your setup and previous activity are saved. File changes and
              commands are paused until their current resources can be confirmed
              safe.
            </p>
          </div>
        </section>
      ) : null}
      {card.kind === "progress" ? (
        <ConnectionProgress
          key={card.progress.title}
          progress={card.progress}
          facade={facade}
        />
      ) : card.kind === "problem" ? (
        <section
          className="home-status-card home-health-warning"
          aria-label={card.problem.label}
          role="status"
        >
          <div>
            <h2>{card.problem.title}</h2>
            <p>
              {card.problem.detail}
              {card.problem.cause}
            </p>
          </div>
          <button
            className={
              card.problem.action === "connect" ? "primary" : undefined
            }
            disabled={card.problem.action === "connect" && connecting}
            onClick={() => {
              const { action } = card.problem;
              if (action === "connect") void connectNow();
              else if (action === "refresh") void facade.refresh();
              else facade.navigate({ area: "setup", setupStep: action });
            }}
          >
            {card.problem.button}
          </button>
        </section>
      ) : card.kind === "steps" ? (
        <section className="home-setup-card" aria-labelledby="home-setup-title">
          <h2 id="home-setup-title">Finish setup</h2>
          <p>Complete these four steps to connect ChatGPT to this Mac.</p>
          <ol className="home-setup-steps">
            {card.steps.entries.map((entry) => (
              <li
                key={entry.step}
                data-state={entry.state}
                aria-current={entry.current ? "step" : undefined}
              >
                <span className="home-step-number" aria-hidden="true">
                  {entry.mark}
                </span>
                <span>
                  {entry.label}
                  <small>{entry.note}</small>
                </span>
              </li>
            ))}
          </ol>
          <button
            className="primary"
            onClick={() =>
              facade.navigate({ area: "setup", setupStep: card.steps.next })
            }
          >
            Continue setup
          </button>
        </section>
      ) : card.kind === "status" ? (
        <section className="home-status-card" aria-label="Connection status">
          <span
            className="home-working-mark"
            data-attention={card.status.attention || undefined}
            aria-hidden="true"
          >
            {card.status.mark}
          </span>
          <div>
            <h2>{card.status.title}</h2>
            <p>
              {"said" in card.status.text ? (
                card.status.text.said
              ) : (
                <>
                  {card.status.text.summary} · {card.status.text.workspaces}{" "}
                  {card.status.text.noun}
                </>
              )}
            </p>
            <details className="home-connection-details">
              <summary>Connection details</summary>
              <p>Local connection checked {card.status.checked}.</p>
              {card.status.verification && (
                <p>
                  {card.status.verification.name}:{" "}
                  {card.status.verification.when}
                </p>
              )}
              {card.status.check && (
                <button
                  disabled={card.status.check.disabled}
                  onClick={() => void checkNow()}
                >
                  Check local connection
                </button>
              )}
            </details>
          </div>
          {card.status.review && (
            <button
              onClick={() =>
                facade.navigate({
                  area: "setup",
                  setupStep: card.status.review!.step,
                })
              }
            >
              {card.status.review.label}
            </button>
          )}
        </section>
      ) : null}
      {attention && (
        <section
          className="home-attention"
          aria-labelledby="home-attention-title"
        >
          <h2 id="home-attention-title">Needs attention</h2>
          {attention.actionable.map((item) => (
            <button
              className="home-row"
              key={item.key}
              onClick={() => facade.overlay("unresolved-actions")}
            >
              <span className="home-row-label">
                {item.label}
                <small>{item.note}</small>
              </span>
              <span className="home-link">Review</span>
            </button>
          ))}
          {attention.signedOut && (
            <button
              className="home-row"
              onClick={() =>
                facade.navigate({ area: "setup", setupStep: "signin" })
              }
            >
              <span className="home-row-label">
                ChatGPT is signed out
                <small>Farol needs it for its tasks and checks.</small>
              </span>
              <span className="home-link">Sign in</span>
            </button>
          )}
          {attention.tasks.map((task) => (
            <button
              className="home-row"
              key={task.key}
              onClick={() =>
                facade.navigate(taskDestination(facade.getSnapshot(), task))
              }
            >
              <span className="home-row-label">
                {task.label}
                <small>{task.note}</small>
              </span>
              <span className="home-link">Review</span>
            </button>
          ))}
          {attention.refused.map((row) => (
            <button
              className="home-row"
              key={row.key}
              onClick={() => facade.navigate(row.destination)}
            >
              <span className="home-row-label">
                {row.title}
                <small>{row.note}</small>
              </span>
              <span className="home-link">Review</span>
            </button>
          ))}
        </section>
      )}
      {view.recent && (
        <section className="home-recent" aria-labelledby="home-recent-title">
          <div className="home-section-title">
            <h2 id="home-recent-title">Recent activity</h2>
            <button onClick={() => facade.navigate({ area: "activity" })}>
              Show all
            </button>
          </div>
          {view.recent.map((event) => (
            <button
              className="home-row"
              key={event.id}
              onClick={() =>
                facade.navigate({ area: "activity", activityId: event.id })
              }
            >
              <time>{event.time}</time>
              <span className="home-row-label">{event.label}</span>
              <span className="home-event-state">{event.state}</span>
            </button>
          ))}
          {!view.recent.length && (
            <p className="description">
              Activity will appear here as you use Farol.
            </p>
          )}
        </section>
      )}
      {checkResult && (
        <p role="status" className="home-check-result">
          {checkResult}
        </p>
      )}
    </div>
  );
}
