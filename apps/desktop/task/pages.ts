import type { TaskRegistryPage } from "../bridge/wire";
import type { TaskFact, TaskRef } from "./owner";

export function createPages() {
  const pages = new Map<string, TaskRegistryPage>();
  const addresses = new Map<string, string | null>();
  function seen(task: TaskRef, fact: TaskFact) {
    const last = pages.get(task.taskId);
    const page =
      last?.turnId === task.turnId
        ? last
        : { taskId: task.taskId, turnId: task.turnId };
    if ("context" in fact) return;
    if ("conversation" in fact) {
      pages.set(task.taskId, {
        ...page,
        conversation:
          fact.conversation === null ? {} : { url: fact.conversation },
      });
    } else if ("activity" in fact) {
      const { activity, before, ...rest }: TaskRegistryPage = page;
      const previous = activity === "idle" ? before : activity;
      pages.set(task.taskId, {
        ...rest,
        activity: fact.activity,
        ...(fact.activity === "idle" && previous ? { before: previous } : {}),
      });
    } else pages.set(task.taskId, { ...page, window: fact.window });
  }
  function clearActivity(id: string) {
    const page = pages.get(id);
    if (page) {
      const { activity: _activity, before: _before, ...rest } = page;
      pages.set(id, rest);
    }
  }
  function remove(id: string) {
    pages.delete(id);
    addresses.delete(id);
  }
  return {
    seen,
    addresses,
    clearActivity,
    remove,
    snapshot: () => Array.from(pages.values()),
    retain(kept: ReadonlyMap<string, string>) {
      addresses.clear();
      for (const [id, page] of pages)
        if (kept.get(id) !== page.turnId) remove(id);
    },
  };
}
