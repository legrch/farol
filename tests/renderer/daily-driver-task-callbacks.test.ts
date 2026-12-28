import { expect, it } from "vitest";
import { WindowController } from "../../apps/desktop/renderer/window/controller";
import { fixture } from "./fixture";

// Portable preload/controller composition only; no browser or provider effect.
it("binds a task command to validated values before the digest await", async () => {
  const f = fixture();
  const controller = new WindowController(f.api);
  await controller.start();
  const command = {
    kind: "task.rename" as const,
    taskId: "original-task",
    label: "Original label",
  };
  const result = controller.task(command, "rename-original");
  command.taskId = "replacement-task";
  command.label = "Replacement label";
  expect((await result).state).toBe("applied");
  expect(f.api.task).toHaveBeenCalledExactlyOnceWith({
    kind: "task.rename",
    taskId: "original-task",
    label: "Original label",
  });
  controller.dispose();
});
