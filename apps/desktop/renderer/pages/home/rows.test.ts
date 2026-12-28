import { expect, it } from "vitest";
import type { ActivityEntry } from "../../computer/activity/entry";
import type { WindowSnapshot } from "../../contract/snapshot";
import { task } from "../../../../../tests/renderer/fixture";
import { initial } from "../../window/snapshot";
import {
  attentionRows,
  recentGroups,
  recentRows,
  taskDestination,
} from "./rows";

type Task = WindowSnapshot["tasks"]["tasks"][number];
const recorded = () => task() as Task;
const quiet = { down: false, checkingFolders: false, signedOut: false };
const tasks = (...list: WindowSnapshot["tasks"]["tasks"]) => ({
  revision: 1,
  tasks: list,
});

it("has no rows when nothing needs the owner", () => {
  expect(attentionRows(initial, [], quiet)).toBeNull();
  expect(
    attentionRows(initial, [], { ...quiet, signedOut: true }),
  ).toMatchObject({ signedOut: true, tasks: [], refused: [] });
});

it.each([
  ["failed", "Failed"],
  ["cancelled", "Interrupted"],
  ["outcome_unknown", "Result unconfirmed"],
] as const)("names a %s task %s", (lifecycle, note) => {
  const snapshot = { ...initial, tasks: tasks({ ...recorded(), lifecycle }) };
  expect(attentionRows(snapshot, [], quiet)!.tasks).toMatchObject([
    { note, label: task().label },
  ]);
});

it.each([
  [
    "settings:connector.stop:",
    "An action could not finish",
    "Disconnecting did not go through.",
    { area: "setup", setupStep: "connection" },
  ],
  [
    "settings:support.export:",
    "An action could not finish",
    "Exporting the support file did not go through.",
    { area: "activity" },
  ],
  [
    "settings:general.update:",
    "An action could not finish",
    "Review setup before trying again",
    { area: "setup" },
  ],
])("says what was refused of %s", (id, title, note, destination) => {
  const snapshot: WindowSnapshot = {
    ...initial,
    intents: { [id]: { id, state: "refused", code: null } },
  };
  expect(attentionRows(snapshot, [], quiet)!.refused).toEqual([
    { key: id, title, note, destination },
  ]);
});

it("leads to the task only while the window still holds it", () => {
  const value = recorded();
  const current: WindowSnapshot = {
    ...initial,
    status: "current",
    runtime: "ready",
    tasks: tasks(value),
  };
  expect(taskDestination(current, value)).toEqual({
    area: "chatgpt",
    taskId: value.taskId,
  });
  for (const latest of [
    { ...current, status: "stale" as const },
    { ...current, tasks: tasks() },
  ])
    expect(taskDestination(latest, value)).toEqual({ area: "activity" });
});

it("keeps the newest three requests, each with its time and state", () => {
  const event = (id: string, at: number): ActivityEntry => ({
    id,
    at,
    taskId: "t",
    turnId: "t",
    generation: 0,
    label: `Event ${id}`,
    kind: "task.phase",
    phase: "completed",
    operation: null,
    code: null,
  });
  const rows = recentRows(
    recentGroups([
      event("a", 1),
      event("b", 4),
      event("c", Number.NaN),
      event("d", 7),
      event("e", 10),
    ]),
  );
  expect(rows).toHaveLength(3);
  expect(rows[0]).toMatchObject({ label: "Event e", state: "Done" });
  expect(recentRows(recentGroups([event("c", Number.NaN)]))[0]!.time).toBe(
    "Time unavailable",
  );
});
