import { useLayoutEffect, useMemo, useRef, useState } from "react";
import { earlierClientRowCause, stopRowCause } from "../connection/unresolved";
import { engineDown } from "../../../ipc/shell/runtime";
import {
  operationSources,
  operationOutcomes,
} from "../../../ipc/operations/row";
import {
  activityGaps,
  activityGroups,
  activityGroupResult,
  activityKept,
  activityMatches,
  activityResult,
  pageSize,
  shownCount,
} from "./model";
import type { ActivityEntry } from "./entry";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";

const auditReason: Record<string, string> = {
  invalid_utf8: "Not valid text",
  source_too_large: "Original output exceeds the size limit",
  ambiguous_control: "Contains unsupported control characters",
  inline_body: "Contains an inline body",
  entry_limit: "Activity entry exceeds the size limit",
  filter_failed: "Filtering could not be completed",
  filter_unavailable: "Filtering is unavailable",
  source_incomplete: "Original output is incomplete",
};

function commandAccess(row: ActivityEntry) {
  switch (row.executionFacts?.mode) {
    case "full":
      return "Full access";
    case "workspace":
      return "Workspace only";
    default:
      return "Access not recorded";
  }
}

export function OperationsActivity({
  snapshot,
  facade,
}: {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
}) {
  const [selectedSource, setSource] = useState("all");
  const hasClaude = useMemo(
    () => snapshot.activity.some((row) => row.source === "Claude"),
    [snapshot.activity],
  );
  const source =
    selectedSource === "Claude" && !hasClaude ? "all" : selectedSource;
  const [category, setCategory] = useState("requests");
  const [outcome, setOutcome] = useState("all");
  const [query, setQuery] = useState("");
  // The time of the oldest shown group, under the filters it was shown with.
  const [shown, setShown] = useState({ filters: "", floor: Infinity });
  const section = useRef<HTMLElement>(null);
  // The first group a press revealed, which takes the focus.
  const reveal = useRef<number | null>(null);
  useLayoutEffect(() => {
    if (reveal.current === null) return;
    section.current
      ?.querySelectorAll(":scope > .operation-row, :scope > .operation-group")
      [reveal.current]?.querySelector("summary")
      ?.focus({ preventScroll: true });
    reveal.current = null;
  });
  // The log holds up to 20000 rows: gone through when it or a filter changes,
  // and not whenever something else in the window does.
  const linked = snapshot.destination.activityId;
  const grouped = useMemo(
    () =>
      activityGroups(
        [...snapshot.activity]
          .sort((a, b) => b.at - a.at)
          .filter((row) => activityKept(row, category, source, linked)),
      ),
    [snapshot.activity, source, category, linked],
  );
  const groups = useMemo(
    () => grouped.filter((group) => activityMatches(group, outcome, query)),
    [grouped, outcome, query],
  );
  const filters = JSON.stringify([source, category, outcome, query]);
  const count = shownCount(
    groups,
    shown.filters === filters ? shown.floor : Infinity,
    snapshot.destination.activityId,
  );
  const oldest = count ? groups[count - 1]![0]!.at : Infinity;
  if (shown.filters !== filters || oldest < shown.floor)
    setShown({ filters, floor: oldest });
  const renderRow = (row: ActivityEntry) => (
    <details
      className="operation-row"
      key={row.id}
      open={snapshot.destination.activityId === row.id || undefined}
    >
      <summary>
        <span>
          <strong>
            {row.label}
            {row.kind === "computer.process.terminal" &&
              ` · ${commandAccess(row)}`}
          </strong>
          <small>
            <time dateTime={new Date(row.at).toISOString()}>
              {new Date(row.at).toLocaleString()}
            </time>{" "}
            · {row.kind} · {row.source}
            {row.operation ? ` · ${row.operation}` : ""}
          </small>
        </span>
        <span
          className="operation-outcome"
          data-outcome={activityResult(row).outcome}
        >
          {activityResult(row).text}
        </span>
      </summary>
      <dl className="activity-facts">
        {[
          ["Source", row.source],
          ["Operation", row.kind],
          ["Workspace", row.target?.workspace ?? "—"],
          ["Path", row.target?.relativePath ?? "—"],
          ["Command category", row.target?.command ?? "—"],
          ["Target", row.operation || "App"],
          ["Outcome", row.outcome],
          ...(row.kind === "computer.process.terminal"
            ? [["Observation", "Recorded"]]
            : []),
          ["Code", row.code ?? "—"],
          [
            "Duration",
            row.durationMs == null ? "Unavailable" : `${row.durationMs} ms`,
          ],
          ...(row.operationRef
            ? [["Operation ID", row.operationRef.operationId]]
            : []),
          ...(row.subjectRef
            ? [["Process ID", row.subjectRef.operationId]]
            : []),
          ...(row.exit
            ? [
                [
                  "Exit",
                  row.exit.kind === "code"
                    ? `Code ${row.exit.value}`
                    : `Signal ${row.exit.value}`,
                ],
              ]
            : []),
          ...(row.nativeRefusalReason
            ? [["Native refusal", row.nativeRefusalReason]]
            : []),
          ...(row.executionFacts
            ? [
                ...(row.executionFacts.mode
                  ? [["Command access", commandAccess(row)]]
                  : []),
                ["Root waited", row.executionFacts.rootWaited ? "Yes" : "No"],
                [
                  "Output drained",
                  row.executionFacts.outputDrained ? "Yes" : "No",
                ],
                ["Group cleanup", row.executionFacts.groupCleanup],
                ["Descendant cleanup", row.executionFacts.descendantCleanup],
                ["Timed out", row.executionFacts.timedOut ? "Yes" : "No"],
                [
                  "Authority lost",
                  row.executionFacts.authorityLost ? "Yes" : "No",
                ],
              ]
            : []),
        ].map(([key, value]) => (
          <div key={key}>
            <dt>{key}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
      {row.auditDetails && (
        <dl className="activity-facts">
          {(
            [
              ["Command", row.auditDetails.command],
              ["Standard output", row.auditDetails.stdout],
              ["Standard error", row.auditDetails.stderr],
            ] as const
          ).map(([label, excerpt]) => (
            <div key={label}>
              <dt>{label}</dt>
              <dd>
                {excerpt.state === "filtered" ||
                excerpt.state === "filtered-truncated" ? (
                  <pre>
                    {excerpt.text || "(empty)"}
                    {excerpt.state === "filtered-truncated"
                      ? "\n[Excerpt truncated]"
                      : ""}
                  </pre>
                ) : (
                  `${excerpt.state === "withheld" ? "Withheld" : "Unavailable"} · ${auditReason[excerpt.reason]}`
                )}
              </dd>
            </div>
          ))}
        </dl>
      )}
      {row.outcome === "pending" && (
        <p role="status">
          {row.inFlight
            ? "Waiting for the result. This entry updates when the operation finishes."
            : row.lifecycle?.phase === "started"
              ? "No result is recorded yet. The operation may still be running. Check what it did before repeating it."
              : "No final result is recorded in this entry. Check what the operation did before repeating it."}
        </p>
      )}
      {row.outcome === "unknown" && (
        <>
          <p>
            {earlierClientRowCause(snapshot, row) ??
              (row.kind === "connection.stop"
                ? stopRowCause(snapshot, row, engineDown(snapshot.engine))
                : "The recorded outcome remains unconfirmed. Do not repeat the action.")}
          </p>
          <button onClick={() => facade.overlay("unresolved-actions")}>
            Review unresolved actions
          </button>
        </>
      )}
    </details>
  );
  const diagnostics = snapshot.activityDiagnostics;
  const logGaps = activityGaps(diagnostics);
  const logDetails = logGaps || (diagnostics?.unmappedCodes ?? 0) > 0;
  return (
    <section
      ref={section}
      className="operations-activity"
      aria-label="Operations log"
    >
      <p className="description">
        What Farol did, with recorded outcomes. Metadata is kept for up to 30
        days within the storage limit.
      </p>
      <div className="operations-filters">
        <label>
          Category
          <select
            value={category}
            onChange={(e) => setCategory(e.target.value)}
          >
            <option value="requests">Requests</option>
            <option value="system">System</option>
            <option value="all">All</option>
          </select>
        </label>
        <label>
          Source
          <select value={source} onChange={(e) => setSource(e.target.value)}>
            <option value="all">All sources</option>
            {operationSources
              .filter((s) => s !== "Claude" || hasClaude)
              .map((s) => (
                <option key={s}>{s}</option>
              ))}
          </select>
        </label>
        <label>
          Outcome
          <select value={outcome} onChange={(e) => setOutcome(e.target.value)}>
            <option value="all">All outcomes</option>
            <option value="attention">Unconfirmed results</option>
            <option value="issues">Issues</option>
            {operationOutcomes.map((s) => (
              <option key={s}>{s}</option>
            ))}
          </select>
        </label>
        <label>
          Search activity
          <input
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Operation, workspace or code"
          />
        </label>
      </div>
      <div className="activity-status-slot" role="status" aria-live="polite">
        {logGaps && (diagnostics?.unmappedCodes ?? 0) > 0
          ? "Activity may be missing; some results are unconfirmed. Review before repeating."
          : logGaps
            ? "Some activity may be missing. See log details below."
            : (diagnostics?.unmappedCodes ?? 0) > 0
              ? "Some results are unconfirmed. Review them before repeating an action."
              : diagnostics?.readPending
                ? "Updating activity…"
                : null}
      </div>
      {groups.length === 0 ? (
        <p role="status">No matching activity.</p>
      ) : (
        groups.slice(0, count).map((group) => {
          if (group.length === 1) return renderRow(group[0]!);
          const start = group.find(
            (row) => row.kind === "computer_shell_start",
          )!;
          const terminal = group.find(
            (row) => row.kind === "computer.process.terminal",
          );
          const result = activityGroupResult(group);
          return (
            <details
              className="operation-group"
              key={start.id}
              open={
                group.some(
                  (row) => row.id === snapshot.destination.activityId,
                ) || undefined
              }
            >
              <summary>
                <strong>
                  {start.label}
                  {terminal && ` · ${commandAccess(terminal)}`}
                </strong>
                <span
                  className="operation-outcome"
                  data-outcome={result.outcome}
                >
                  {result.text}
                </span>
              </summary>
              {group.map(renderRow)}
            </details>
          );
        })
      )}
      {count < groups.length && (
        <button
          type="button"
          onClick={() => {
            reveal.current = count;
            const last = Math.min(count + pageSize, groups.length) - 1;
            setShown({ filters, floor: groups[last]![0]!.at });
          }}
        >
          Show older activity
        </button>
      )}
      {groups.length > pageSize && (
        <p className="description">
          Showing {count} of {groups.length} entries.
        </p>
      )}
      {diagnostics && logDetails && (
        <details className="activity-log-details">
          <summary>Log details</summary>
          <p>
            {diagnostics.readIncomplete &&
              "The log could not be read completely. "}
            {diagnostics.corruptLines > 0 &&
              `${diagnostics.corruptLines} unreadable log lines skipped. `}
            {diagnostics.writeFailures > 0 &&
              `${diagnostics.writeFailures} log reads or writes unavailable. `}
            {(diagnostics.rejectedMetadata ?? 0) > 0 &&
              `${diagnostics.rejectedMetadata} entries were rejected by the journal schema (not a disk problem). `}
            {(diagnostics.droppedEntries ?? 0) > 0 &&
              `${diagnostics.droppedEntries} entries were not recorded. `}
            {(diagnostics.unrecordedUncertainEntries ?? 0) > 0 &&
              `${diagnostics.unrecordedUncertainEntries} of these had pending or unknown outcomes. `}
            {(diagnostics.unmappedCodes ?? 0) > 0 &&
              `Unrecognized result codes: ${diagnostics.unmappedCodes}. Affected results remain unknown. `}
            Review entries with unconfirmed outcomes before repeating an action.
          </p>
        </details>
      )}
    </section>
  );
}
