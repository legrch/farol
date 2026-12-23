import { z } from "zod";

// The control message the shell IPC accepts: a task id and one of the closed
// context fixture actions. Strict, so an unknown field is a refusal.

export const controlSchema = z.strictObject({
  taskId: z.string(),
  action: z.enum(["compact-context-fixture", "confirm-context-fixture"]),
});
