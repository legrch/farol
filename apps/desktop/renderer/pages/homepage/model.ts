// What Home says now: which card is shown, decided once, and the parts around
// it.
import { noneFound } from "../../command/controls/unavailable";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { heldCard, progressCard, statusCard, stepsCard } from "./cards";
import { readFacts, type Facts } from "./facts";
import type { Card } from "./kinds";
import { attentionRows, recentRows } from "./rows";
import { evidence, noSettings, problemCard } from "./trouble";

type Page = Readonly<{
  /** A check Home itself started has not answered. */
  checking: boolean;
  connectionPending: boolean;
  recent: Parameters<typeof recentRows>[0];
  keepResult: string;
}>;

// The one card under the notices: the first of these that applies.
function cardOf(
  facts: Facts,
  snapshot: WindowSnapshot,
  local: readonly Intent[],
  page: Page,
): Card {
  const { down } = facts;
  const limited = Boolean(snapshot.independentSession);
  if (!down && snapshot.configuration?.status === "error")
    return {
      kind: "problem",
      problem: noneFound(snapshot.configuration) ? noSettings : evidence,
    };
  if (facts.progress)
    return {
      kind: "progress",
      progress: progressCard(facts, snapshot, page),
    };
  if (!down && facts.problem && !page.checking && !limited)
    return {
      kind: "problem",
      problem: problemCard(facts, snapshot, facts.problem),
    };
  if (!down && !facts.checklist.completed && !page.checking)
    return { kind: "steps", steps: stepsCard(facts) };
  if (down || limited) return { kind: "none" };
  return {
    kind: "status",
    status: statusCard(facts, snapshot, local, page.checking),
  };
}

/** Everything Home shows below its title, but the result of a check. */
export function homeView(
  snapshot: WindowSnapshot,
  local: readonly Intent[],
  page: Page,
) {
  const facts = readFacts(snapshot, local, page);
  const { checklist, working, down, checkingFolders, signedOut } = facts;
  const rows = recentRows(page.recent);
  return {
    held: heldCard(snapshot, local, page.keepResult),
    /** A new session whose tools are limited. */
    limited: Boolean(snapshot.independentSession),
    card: cardOf(facts, snapshot, local, page),
    attention:
      !(facts.progress && facts.passing) &&
      !snapshot.independentSession &&
      (checklist.completed || working || down)
        ? attentionRows(snapshot, local, { down, checkingFolders, signedOut })
        : null,
    recent: working || rows.length > 0 ? rows : null,
  };
}
