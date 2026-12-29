import { expect, it } from "vitest";
import { createPages } from "./pages";

it("keeps one snapshot per admission, including a cleared address and the activity that ended", () => {
  const pages = createPages();
  const task = { taskId: "a", turnId: "turn" };
  for (let i = 0; i < 50; i++) {
    pages.seen(task, { activity: "running" });
    pages.seen(task, { conversation: "https://chatgpt.com/c/one" });
    pages.seen(task, { activity: "idle" });
    pages.seen(task, { activity: "idle" });
    pages.seen(task, { conversation: null });
    pages.seen(task, { window: "opened" });
  }
  expect(pages.snapshot()).toEqual([
    {
      ...task,
      activity: "idle",
      before: "running",
      window: "opened",
      conversation: {},
    },
  ]);
  pages.clearActivity(task.taskId);
  expect(pages.snapshot()).toEqual([
    { ...task, window: "opened", conversation: {} },
  ]);
  pages.retain(new Map([["a", "different"]]));
  expect(pages.snapshot()).toEqual([]);
});
