// The page: a read-only landing with explicit local diagnostics on demand. It
// keeps the order of the cards and sends the few commands they offer.
import { useMemo, useState } from "react";
import { commandAllowed } from "../../command/admission/allowed";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { folderRefusal } from "../../computer/folder/refusals";
import { changeHeld } from "../../computer/settings/held";
import { everyStepRefusal } from "../../computer/settings/refusals";
import {
  retainedSetupIntents,
  useSetupIntents,
} from "../../command/feedback/feedback";
import { writtenRefusal } from "../../command/feedback/words";
import { Agents } from "./Agents";
import { NeedsAttention } from "./NeedsAttention";
import { HeldCard } from "./HeldCard";
import { connectionUnderWay } from "./facts";
import { homeView } from "./model";
import { ProblemCard } from "./ProblemCard";
import { ConnectionProgress } from "./ConnectionProgress";
import { RecentActivity } from "./RecentActivity";
import { recentGroups } from "./rows";
import { LimitedSession } from "./LimitedSession";
import { StatusCard } from "./StatusCard";
import { SetupSteps } from "./SetupSteps";

type Props = { snapshot: WindowSnapshot; facade: RendererFacade };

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
      )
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
    const latest = facade.getSnapshot();
    // The card may be of a change that is no longer held.
    if (
      !changeHeld(latest) ||
      !commandAllowed(
        latest,
        "computer.keep-settings",
        undefined,
        retainedSetupIntents(facade, latest),
      )
    )
      return;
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
      )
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
        <HeldCard held={held} onKeep={() => void keepSettings()} />
      ) : null}
      {view.limited ? <LimitedSession /> : null}
      {card.kind === "progress" ? (
        <ConnectionProgress
          key={card.progress.title}
          progress={card.progress}
        />
      ) : card.kind === "problem" ? (
        <ProblemCard
          problem={card.problem}
          connecting={connecting}
          onConnect={() => void connectNow()}
          facade={facade}
        />
      ) : card.kind === "steps" ? (
        <SetupSteps steps={card.steps} facade={facade} />
      ) : card.kind === "status" ? (
        <StatusCard
          status={card.status}
          onCheck={() => void checkNow()}
          facade={facade}
        />
      ) : null}
      {attention && <NeedsAttention attention={attention} facade={facade} />}
      {facade.agents &&
        snapshot.status === "current" &&
        snapshot.runtime === "ready" && <Agents ask={facade.agents} />}
      {view.recent && <RecentActivity rows={view.recent} facade={facade} />}
      {checkResult && (
        <p role="status" className="home-check-result">
          {checkResult}
        </p>
      )}
    </div>
  );
}
