import { createHash } from "node:crypto";
import { describe, expect, it } from "vitest";
import {
  OperationEntrySchema,
  OperationTargetSchema,
  OperationWorkspaceLabelsSchema,
  OperationsSnapshotSchema,
  type OperationEntry,
  type OperationsSnapshot,
} from "../renderer/operations-contract";
import {
  operationResolver,
  unknownWorkspace,
  type OperationWorkspaceLabels,
} from "./target";

const hash = (id: string) => createHash("sha256").update(id).digest("hex");
const entry = (target: object) => ({
  id: "00000000-0000-4000-8000-000000000001",
  at: 1,
  source: "You",
  kind: "chat.turn",
  target,
  outcome: "unknown",
  code: null,
  durationMs: 0,
});
const resolved = (target: object, labels: string[]) =>
  operationResolver()(
    {
      entries: [entry(target)],
      corruptLines: 0,
      unmappedCodes: 0,
      rejectedMetadata: 0,
      recentRejections: [],
      writeFailures: 0,
      droppedEntries: 0,
      unrecordedUncertainEntries: 0,
    } as unknown as OperationsSnapshot,
    labels.map((label) => ({ workspaceId: "w1", label })),
  ).entries[0]?.target;

describe("operation target", () => {
  const stored = {
    workspace: "Stored name",
    workspaceIdentity: hash("w1"),
    relativePath: "a.txt",
  };

  it("shows the owner's label for a proven identity", () => {
    expect(resolved(stored, ["Project"])).toEqual({
      ...stored,
      workspace: "Project",
    });
  });

  it("never names a workspace from the stored text alone", () => {
    // No configured workspace, or two that claim the same identity.
    for (const labels of [[], ["One", "Two"]])
      expect(resolved(stored, labels)).toEqual({
        workspace: unknownWorkspace,
      });
  });
});

// The reading as it was before rows were kept: every row checked anew against
// every label. What is told must be the same, byte for byte.
function rowByRow(
  snapshot: OperationsSnapshot,
  workspaces: OperationWorkspaceLabels,
): OperationsSnapshot {
  return OperationsSnapshotSchema.parse({
    ...snapshot,
    entries: snapshot.entries.map((entry) => {
      const labels = OperationWorkspaceLabelsSchema.parse(
        workspaces.map(({ workspaceId, label }) => ({ workspaceId, label })),
      );
      const {
        workspace: supplied,
        relativePath,
        workspaceIdentity,
        ...rest
      } = entry.target as typeof entry.target & { workspaceIdentity?: string };
      const matches = labels.filter(
        (each) => workspaceIdentity === hash(each.workspaceId),
      );
      const workspace = matches.length === 1 ? matches[0] : undefined;
      return {
        ...entry,
        target: OperationTargetSchema.parse({
          ...rest,
          ...(supplied === undefined
            ? {}
            : { workspace: workspace?.label ?? unknownWorkspace }),
          ...(workspace
            ? { workspaceIdentity: hash(workspace.workspaceId) }
            : {}),
          ...(workspace && relativePath !== undefined ? { relativePath } : {}),
        }),
      };
    }),
  });
}

const uuid = (n: number) =>
  `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;
const reference = {
  owner: "computer.process",
  operationId: "op-1",
  buildId: "build-1",
  runtimeId: "runtime-1",
  binding: "accepted",
};
const row = (over: object) => ({
  id: uuid(0),
  at: 1,
  source: "ChatGPT",
  kind: "computer_workspace_read",
  target: {},
  outcome: "done",
  code: null,
  durationMs: 1,
  ...over,
});
const second = (over: object) =>
  row({
    schema: "farol.operation/2",
    operationRef: reference,
    subjectRef: null,
    timing: { requestedAt: 1, startedAt: 2, endedAt: 3 },
    exit: { kind: "code", value: 0 },
    executionFacts: {
      rootWaited: true,
      outputDrained: true,
      groupCleanup: "confirmed",
      descendantCleanup: "unverified",
      timedOut: false,
      authorityLost: false,
    },
    ...over,
  });
/** Rows of every shape the log holds, over folders that are known and not. */
function everyKind() {
  const known = { workspace: "Stored", workspaceIdentity: hash("w1") };
  const rows = [
    row({ target: {} }),
    row({ target: { ...known, relativePath: "src/a.ts" } }),
    row({ target: { workspace: "Stored", relativePath: "src/a.ts" } }),
    row({ target: { ...known, workspaceIdentity: hash("gone") } }),
    row({ target: { workspaceIdentity: hash("w2"), relativePath: "." } }),
    row({ target: { ...known, workspaceIdentity: hash("twice") } }),
    row({ target: { command: "git", handle: "unrecognized" } }),
    row({ target: { command: "rm -rf", start: "unknown" } }),
    row({ target: { ...known, relativePath: "../outside" } }),
    row({ requestId: uuid(900), outcome: "pending" }),
    row({ lifecycle: { id: uuid(901), phase: "started" } }),
    row({ lifecycle: { id: uuid(901), phase: "observed" } }),
    row({
      target: known,
      outcome: "refused",
      code: "WORKSPACE_PATH_REFUSED",
      requestId: uuid(902),
      readDiagnostic: { stage: "root", reason: "unsafe_root" },
      diagnosticBinding: hash("binding"),
    }),
    second({ target: known }),
    second({
      durationMs: null,
      operationRef: null,
      subjectRef: { ...reference, backendGeneration: "g1" },
      timing: null,
      exit: { kind: "signal", value: 9 },
      executionFacts: null,
    }),
    second({ exit: null, lifecycle: { id: uuid(903), phase: "started" } }),
    second({
      outcome: "refused",
      code: "PROCESS_NATIVE_REFUSED",
      nativeRefusalReason: "a reason of a later build",
    }),
    second({
      auditDetails: {
        command: { state: "filtered", text: "git status" },
        stdout: { state: "filtered-truncated", text: "…\n\tmore" },
        stderr: { state: "withheld", reason: "entry_limit" },
      },
    }),
  ];
  return rows.map((each, n) =>
    OperationEntrySchema.parse({ ...each, id: uuid(n), at: n }),
  );
}
const told = (entries: readonly OperationEntry[]) =>
  ({
    entries,
    corruptLines: 1,
    writeFailures: 2,
    unmappedCodes: 0,
    rejectedMetadata: 0,
    recentRejections: [],
    droppedEntries: 0,
    unrecordedUncertainEntries: 0,
    activeLifecycleIds: [uuid(901)],
    readIncomplete: true,
  }) as unknown as OperationsSnapshot;
// The text holds every key in its order; the copy, as the window receives it,
// also holds what text leaves out, such as a key that is set to nothing.
const reading = (value: unknown) => [
  JSON.stringify(value),
  structuredClone(value),
];

describe("resolved rows that are kept", () => {
  const labels = [
    { workspaceId: "w1", label: "Project\u0007" },
    { workspaceId: "w2", label: "x".repeat(200) },
    { workspaceId: "twice", label: "One" },
    { workspaceId: "twice", label: "Two" },
  ];

  it("tells what a row by row reading tells, byte for byte", () => {
    const resolve = operationResolver();
    const rows = everyKind();
    const snapshot = told(rows);
    const expected = reading(rowByRow(snapshot, labels));
    expect(reading(resolve(snapshot, labels))).toStrictEqual(expected);
    expect(reading(resolve(snapshot, labels))).toStrictEqual(expected);
    // Other labels, then rows of which some are new and some are gone.
    const renamed = [{ workspaceId: "w1", label: "Renamed" }];
    expect(reading(resolve(snapshot, renamed))).toStrictEqual(
      reading(rowByRow(snapshot, renamed)),
    );
    const later = told([...rows.slice(2), { ...rows[1]!, id: uuid(500) }]);
    expect(reading(resolve(later, renamed))).toStrictEqual(
      reading(rowByRow(later, renamed)),
    );
  });

  it("keeps a row it has resolved while it reads the same", () => {
    const resolve = operationResolver();
    const snapshot = told(everyKind());
    const first = resolve(snapshot, labels).entries;
    resolve(snapshot, labels).entries.forEach((entry, n) =>
      expect(entry).toBe(first[n]),
    );
    // New names replace only the rows that read differently by them.
    const renamed = resolve(snapshot, [
      { workspaceId: "w1", label: "Renamed" },
      ...labels.slice(1),
    ]).entries;
    expect(renamed[0]).toBe(first[0]);
    expect(renamed[1]).not.toBe(first[1]);
  });
});
