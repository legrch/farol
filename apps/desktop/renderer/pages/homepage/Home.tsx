// The page: a read-only landing with explicit local diagnostics on demand. It
// keeps the order of the cards and hands their clicks to the commands.
import { useMemo } from "react";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { useSetupIntents } from "../../command/feedback/feedback";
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
import { useHomeActions } from "./actions";

type Props = { snapshot: WindowSnapshot; facade: RendererFacade };

/** A read-only landing page with explicit local diagnostics on demand. */
export function Home({ snapshot, facade }: Props) {
  const local = useSetupIntents(facade, snapshot);
  const {
    checking,
    checkResult,
    keepResult,
    connecting,
    checkNow,
    keepSettings,
    connectNow,
  } = useHomeActions(facade);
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
  const view = homeView(snapshot, local, {
    checking,
    connectionPending,
    recent,
    keepResult,
  });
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
