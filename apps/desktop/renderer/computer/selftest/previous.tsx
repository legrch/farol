import { useRef, useState } from "react";
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import { read, type Entry, type Selection } from "./read";
import {
  ends,
  recordSentence,
  resultSentence,
  stepSentences,
  unavailable,
} from "./words";

type Workspace = Readonly<{ workspaceId: string; label: string }>;

export function PreviousSelfTests({
  facade,
  workspaces,
}: Readonly<{ facade: RendererFacade; workspaces: readonly Workspace[] }>) {
  return (
    <PreviousSelfTestsForWorkspaces
      key={JSON.stringify(workspaces.map((workspace) => workspace.workspaceId))}
      facade={facade}
      workspaces={workspaces}
    />
  );
}

function PreviousSelfTestsForWorkspaces({
  facade,
  workspaces,
}: Readonly<{ facade: RendererFacade; workspaces: readonly Workspace[] }>) {
  const [chosen, setChosen] = useState("");
  const [records, setRecords] = useState<readonly Entry[]>([]);
  const [message, setMessage] = useState("");
  const [report, setReport] = useState<string[]>([]);
  const flight = useRef(false);
  const generation = useRef(0);
  const workspaceId =
    workspaces.length === 1 ? workspaces[0]!.workspaceId : chosen;
  const latestWorkspace = useRef(workspaceId);
  latestWorkspace.current = workspaceId;
  async function show(selection?: Selection) {
    if (flight.current || !workspaceId || !facade.selfTest) return;
    const expected = generation.current;
    flight.current = true;
    setMessage("");
    setReport([]);
    try {
      const earlier = await read(
        facade,
        workspaceId,
        selection,
        () =>
          generation.current !== expected ||
          latestWorkspace.current !== workspaceId,
      );
      if (earlier.kind === "unavailable") setMessage(unavailable);
      else if (earlier.kind === "history") {
        setRecords(earlier.records);
        setReport([]);
        setMessage(recordSentence(earlier.records.length));
      } else if (earlier.kind === "result") {
        const { operationId } = earlier.observation.selection;
        const number =
          records.findIndex(
            (entry) => entry.selection.operationId === operationId,
          ) + 1;
        setReport(stepSentences(earlier.observation));
        setMessage(resultSentence(number, earlier.observation));
      }
    } finally {
      flight.current = false;
    }
  }
  return (
    <section aria-label="Previous local tests">
      {workspaces.length > 1 && (
        <label>
          Workspace{" "}
          <select
            value={chosen}
            onChange={(event) => {
              generation.current++;
              setChosen(event.currentTarget.value);
              setRecords([]);
              setReport([]);
              setMessage("");
            }}
          >
            <option value="">Choose a workspace</option>
            {workspaces.map((workspace) => (
              <option key={workspace.workspaceId} value={workspace.workspaceId}>
                {workspace.label}
              </option>
            ))}
          </select>
        </label>
      )}
      <button type="button" disabled={!workspaceId} onClick={() => void show()}>
        Previous local results
      </button>
      {message && <p role="status">{message}</p>}
      {records.map((entry, index) => (
        <p key={entry.selection.operationId}>
          Test {index + 1}: {ends[entry.phase]}{" "}
          <button type="button" onClick={() => void show(entry.selection)}>
            View original result
          </button>
        </p>
      ))}
      {report.length > 0 && (
        <ul>
          {report.map((item) => (
            <li key={item}>{item}</li>
          ))}
        </ul>
      )}
    </section>
  );
}
