import type { ProductTaskLifecycle } from "../ipc/task/task";
import type { TaskCancelResult, TaskFact, TaskRef } from "./owner";

export type Report =
  | {
      kind: "cancelled";
      task: TaskRef;
      ticket: string;
      result: TaskCancelResult;
    }
  | {
      kind: "activity";
      task: TaskRef;
      fact: Extract<TaskFact, { activity: string }>;
    }
  | {
      kind: "window";
      task: TaskRef;
      fact: Extract<TaskFact, { window: string }>;
    }
  | {
      kind: "conversation";
      task: TaskRef;
      fact: Extract<TaskFact, { conversation: unknown }>;
    };

type Owed = Readonly<{ report: Report; late: boolean }>;

// A report known to be unstored waits for its turn. A lost answer only
// changes the view. There is nothing safe to send again for that answer.
export function createOutbox() {
  const owed = new Map<string, readonly Owed[]>();
  const lost = new Set<string>();
  let shownSteps = 0;

  function owe(taskId: string, report: Report, late: boolean): void {
    const list = owed.get(taskId) ?? [];
    const dropped = replaced(list, report);
    // A replacement after Quit inherits any earlier obligation.
    keep(taskId, [
      ...list.filter((item) => !dropped.has(item)),
      { report, late: late && [...dropped].every((item) => item.late) },
    ]);
  }

  function takeOver(
    kept: ReadonlyMap<string, ProductTaskLifecycle>,
    revision: number,
    shown: number,
  ): void {
    for (const [taskId, list] of owed) {
      const lifecycle = kept.get(taskId);
      const still = list.filter(
        ({ report }) =>
          report.kind === "conversation" ||
          (report.kind === "activity" && lifecycle !== "outcome_unknown"),
      );
      if (lifecycle !== undefined && still.length > 0) owed.set(taskId, still);
      else owed.delete(taskId);
    }
    lost.clear();
    // The renderer only accepts a higher revision, even after a core change.
    shownSteps = Math.max(shownSteps, shown - revision) + 1;
  }

  function doubted(taskId: string): boolean {
    return owed.has(taskId) || lost.has(taskId);
  }

  function mark(taskId: string, change: () => void): void {
    const was = doubted(taskId);
    change();
    if (was !== doubted(taskId)) shownSteps += 1;
  }

  function keep(taskId: string, list: readonly Owed[]): void {
    mark(taskId, () => {
      if (list.length > 0) owed.set(taskId, list);
      else owed.delete(taskId);
    });
  }

  return {
    owe,
    cancellations() {
      return [...owed.values()].flatMap((list) =>
        list.flatMap(({ report }) =>
          report.kind === "cancelled"
            ? [{ ...report.task, result: report.result }]
            : [],
        ),
      );
    },
    // Spend the result before routes are rebuilt, even if the answer was lost.
    // Earlier activity cannot overwrite what the page just settled.
    handedOver(unknown: boolean) {
      for (const [id, list] of owed) {
        const at = list.findIndex(({ report }) => report.kind === "cancelled");
        if (at < 0) continue;
        if (unknown) lost.add(id);
        keep(
          id,
          list.filter(
            ({ report }, index) => index > at || report.kind === "conversation",
          ),
        );
      }
    },
    takeOver,
    doubted,
    get shownSteps() {
      return shownSteps;
    },
    get empty() {
      return owed.size === 0 && lost.size === 0;
    },
    get dueAtQuit() {
      return [...owed.values()].some((list) => list.some((item) => !item.late));
    },
    tasks: () => [...owed.keys()],
    first: (taskId: string) => owed.get(taskId)?.[0],
    owes: (taskId: string, kind: Report["kind"]) =>
      owed.get(taskId)?.some((item) => item.report.kind === kind) === true,
    lost: (taskId: string) => lost.has(taskId),
    lose(taskId: string) {
      mark(taskId, () => lost.add(taskId));
    },
    // A late report can replace the one being sent while its answer is pending.
    remove(taskId: string, item: Owed) {
      keep(taskId, owed.get(taskId)?.filter((other) => other !== item) ?? []);
    },
    close(taskId: string) {
      mark(taskId, () => {
        owed.delete(taskId);
        lost.delete(taskId);
      });
    },
  };
}

// A conversation address replaces every older address. Activity and window
// reports keep their order across Cancel results.
function replaced(list: readonly Owed[], report: Report): ReadonlySet<Owed> {
  const dropped = new Set<Owed>();
  if (report.kind === "cancelled") return dropped;
  for (const item of list) {
    const other = item.report;
    if (other.kind === "cancelled" && report.kind !== "conversation") {
      dropped.clear();
    } else if (supersedes(report, other)) {
      dropped.add(item);
    }
  }
  return dropped;
}

function supersedes(report: Report, other: Report): boolean {
  switch (report.kind) {
    case "cancelled":
      return false;
    case "conversation":
      return other.kind === "conversation";
    case "activity":
      return (
        other.kind === "activity" &&
        (report.fact.activity === "running" ||
          report.fact.activity === "outcome_unknown" ||
          report.fact.activity === other.fact.activity)
      );
    case "window":
      return (
        other.kind === "window" &&
        (report.fact.window === "failed" ||
          report.fact.window === other.fact.window)
      );
  }
}
