// What the activity page decides without drawing.
import type { ActivityEntry } from "./entry";
import type { WindowSnapshot } from "../../contract/snapshot";

export type ActivityFilter = "all" | "attention";
export function activityItems(
  snapshot: WindowSnapshot,
  filter: ActivityFilter,
) {
  return [...snapshot.activity]
    .reverse()
    .filter((event) => filter === "all" || event.phase === "outcome_unknown");
}
export function activitySelection(
  snapshot: WindowSnapshot,
  filter: ActivityFilter,
) {
  const items = activityItems(snapshot, filter);
  const selected = snapshot.destination.activityId
    ? snapshot.activity.find(
        (event) => event.id === snapshot.destination.activityId,
      )
    : items[0];
  const missing = Boolean(snapshot.destination.activityId && !selected);
  const filtered = Boolean(
    selected && !items.some((event) => event.id === selected.id),
  );
  return { items, selected, missing, filtered };
}
export function activityTitle(
  snapshot: WindowSnapshot,
  filter: ActivityFilter,
) {
  if (snapshot.activityDiagnostics !== undefined) return "Activity";
  const { selected, filtered } = activitySelection(snapshot, filter);
  return selected && !filtered ? selected.label : "Activity";
}
export function activityPhase(event: WindowSnapshot["activity"][number]) {
  return event.phase?.replaceAll("_", " ") ?? "Phase not recorded";
}
/** What the older record says of an event: its name and what it establishes. */
export function activitySummary(event: ActivityEntry) {
  const outcome =
    event.phase === "outcome_unknown"
      ? "There is no confirmed successful or failed result."
      : event.kind === "turn.terminal" && event.phase === "completed"
        ? "A completed result was recorded."
        : "This event does not establish successful task completion.";
  const summary =
    event.phase === "outcome_unknown"
      ? "Outcome not confirmed"
      : event.kind === "computer.requested"
        ? "Computer operation requested"
        : event.kind === "turn.terminal" && event.phase === "cancelled"
          ? "Work cancelled"
          : event.kind === "turn.terminal" && event.phase === "completed"
            ? "Completed event"
            : "Recorded event";
  return { summary, outcome };
}

export function activityCategory(row: ActivityEntry): "requests" | "system" {
  return row.source === "Setup" &&
    (row.kind === "connection.health" || row.kind === "connection.lifecycle")
    ? "system"
    : "requests";
}

export function activityResult(row: ActivityEntry): {
  text: string;
  outcome: string;
  issue: boolean;
} {
  if (row.code === "CHATGPT_SEND_REQUESTED" && row.outcome === "done")
    return { text: "Send requested", outcome: "done", issue: false };
  if (row.kind === "computer.process.terminal") {
    const exit = row.exit;
    const issue = Boolean(
      row.executionFacts?.timedOut ||
      row.executionFacts?.authorityLost ||
      row.outcome === "unknown" ||
      row.outcome === "failed" ||
      row.outcome === "refused" ||
      (exit && (exit.kind === "signal" || exit.value !== 0)),
    );
    const text = row.executionFacts?.timedOut
      ? "Timed out"
      : row.executionFacts?.authorityLost
        ? "Authority lost"
        : exit
          ? exit.kind === "code"
            ? `Exit ${exit.value}`
            : `Signal ${exit.value}`
          : "Observation recorded";
    return {
      text,
      outcome: issue ? "failed" : exit ? (row.outcome ?? "unknown") : "unknown",
      issue,
    };
  }
  return {
    text: row.outcome ?? row.phase ?? "recorded",
    outcome: row.outcome ?? row.phase ?? "unknown",
    issue:
      row.outcome === "failed" ||
      row.outcome === "refused" ||
      row.outcome === "unknown",
  };
}

export function activitySearchText(row: ActivityEntry): string {
  return [
    row.label,
    row.kind,
    row.source,
    row.outcome,
    row.operation,
    row.code,
    row.target?.workspace,
    row.target?.relativePath,
    row.operationRef?.operationId,
    row.subjectRef?.operationId,
    row.exit?.value,
  ]
    .filter((part) => part !== null && part !== undefined)
    .join(" ")
    .toLowerCase();
}

// Correlate only records carrying the same bounded process identity. Older
// records without a reference remain separate and are never guessed together.
export function activityGroups(
  rows: readonly ActivityEntry[],
): ActivityEntry[][] {
  const referenceKey = (
    source: ActivityEntry["source"],
    reference: NonNullable<ActivityEntry["operationRef"]>,
  ) =>
    JSON.stringify([
      source,
      reference.owner,
      reference.operationId,
      reference.buildId,
      reference.runtimeId,
      reference.backendGeneration ?? null,
    ]);
  const key = (row: ActivityEntry): string | null => {
    if (
      ![
        "computer_shell_start",
        "computer_shell_read",
        "computer_shell_cancel",
        "computer.process.terminal",
      ].includes(row.kind)
    )
      return null;
    const ref =
      row.kind === "computer_shell_read" || row.kind === "computer_shell_cancel"
        ? row.subjectRef
        : row.operationRef;
    return ref?.owner === "computer.process"
      ? referenceKey(row.source, ref)
      : null;
  };
  const starts = new Set(
    rows
      .filter((row) => row.kind === "computer_shell_start")
      .map(key)
      .filter((value): value is string => value !== null),
  );
  const groups: ActivityEntry[][] = [],
    byKey = new Map<string, ActivityEntry[]>();
  for (const row of rows) {
    const id = key(row);
    if (!id || !starts.has(id)) {
      groups.push([row]);
      continue;
    }
    let group = byKey.get(id);
    if (!group) {
      group = [];
      byKey.set(id, group);
      groups.push(group);
    }
    group.push(row);
  }
  return groups;
}

export function activityGroupResult(group: readonly ActivityEntry[]) {
  const terminal = group.find(
    (row) => row.kind === "computer.process.terminal",
  );
  const original =
    group.find((row) => row.kind === "computer_shell_start") ?? group[0]!;
  const observed = activityResult(terminal ?? original);
  if (group.some((row) => row.outcome === "unknown")) {
    return {
      text: terminal
        ? `${observed.text} · result unconfirmed`
        : "Result unconfirmed",
      outcome: "unknown",
      issue: true,
    };
  }
  if (observed.issue) return observed;
  const problem = group.find(
    (row) => row.outcome === "failed" || row.outcome === "refused",
  );
  if (problem) {
    return {
      text: terminal
        ? `${observed.text} · request ${problem.outcome}`
        : `Request ${problem.outcome}`,
      outcome: problem.outcome!,
      issue: true,
    };
  }
  if (group.some((row) => row.outcome === "pending")) {
    return {
      text: terminal ? `${observed.text} · request pending` : "Request pending",
      outcome: "pending",
      issue: false,
    };
  }
  return observed;
}

/**
 * Whether the category and source filters keep a row. A linked system row stays
 * among the requests, so a link to it finds it.
 */
export function activityKept(
  row: ActivityEntry,
  category: string,
  source: string,
  linked: string | null | undefined,
): boolean {
  return (
    (category === "all" ||
      activityCategory(row) === category ||
      (category === "requests" && row.id === linked)) &&
    (source === "all" || row.source === source)
  );
}

/** Whether the outcome filter and the search keep a group. */
export function activityMatches(
  group: readonly ActivityEntry[],
  outcome: string,
  query: string,
): boolean {
  return (
    (outcome === "done"
      ? activityGroupResult(group).outcome === "done" &&
        !activityGroupResult(group).issue
      : group.some(
          (row) =>
            outcome === "all" ||
            (outcome === "attention"
              ? row.outcome === "unknown" || row.outcome === "pending"
              : outcome === "issues"
                ? activityResult(row).issue
                : outcome === "failed"
                  ? row.outcome === "failed" ||
                    activityResult(row).outcome === "failed"
                  : row.outcome === outcome),
        )) &&
    (query === "" ||
      group.some((row) =>
        activitySearchText(row).includes(query.toLowerCase()),
      ))
  );
}

// The log holds up to 20000 rows, far more than a page can render.
export const pageSize = 100;

/**
 * How many of the newest-first groups are shown: one page, every group as new as
 * the oldest one already shown, and the linked one. A newer row pushes nothing
 * out, so what the owner reads stays.
 */
export function shownCount(
  groups: readonly ActivityEntry[][],
  floor: number,
  linked: string | null | undefined,
): number {
  let count = Math.min(pageSize, groups.length);
  while (count < groups.length && groups[count]![0]!.at >= floor) count++;
  const link = groups.findIndex((group) =>
    group.some((row) => row.id === linked),
  );
  return Math.max(count, link + 1);
}

/** Whether the log says some of what happened may be missing from it. */
export function activityGaps(
  diagnostics: WindowSnapshot["activityDiagnostics"],
): boolean {
  return (
    diagnostics?.readIncomplete === true ||
    (diagnostics?.corruptLines ?? 0) > 0 ||
    (diagnostics?.writeFailures ?? 0) > 0 ||
    (diagnostics?.droppedEntries ?? 0) > 0 ||
    (diagnostics?.unrecordedUncertainEntries ?? 0) > 0 ||
    (diagnostics?.rejectedMetadata ?? 0) > 0
  );
}

/** The one word for the state a recorded event or task is in. */
export function eventState(phase: string | null) {
  if (phase === "completed" || phase === "done") return "Done";
  if (phase === "outcome_unknown") return "Result unconfirmed";
  if (phase === "running") return "Working";
  if (phase === "pending") return "Pending";
  if (phase === "refused") return "Refused";
  if (phase === "failed") return "Failed";
  if (phase === "cancelled") return "Interrupted";
  return "Recorded";
}
