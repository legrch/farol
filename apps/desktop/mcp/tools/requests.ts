// The coding_ tools that ask for an effect: create a task, send it a message,
// continue it and stop it.
import { z } from "zod";
import { validUnicode } from "../../bridge/wire.ts";
import { effectAnnotations } from "../answer/inputs.ts";
import { entry, id, taskId } from "./coding.ts";
import type { ToolContext } from "./context.ts";

const message = z
  .string()
  .min(1)
  .refine(
    (value) =>
      validUnicode(value) &&
      !value.includes("\0") &&
      Buffer.byteLength(value, "utf8") <= 8192,
    "Expected at most 8 KiB of UTF-8 without NUL",
  );
// A UUID, so that two conversations cannot pick the same operation ID.
const operationId = z.string().uuid();
const follow = z.strictObject({
  operationId,
  taskId,
  dispatchId: id,
  message,
});
const unknownRule =
  "Use a new UUID operationId for a new request. After an unknown answer, call coding_task_operation_read with that operationId; never invent a new operationId for the same request and never assume it did not run.";

export function registerTaskRequestTools({
  server,
  run,
  options,
}: ToolContext): void {
  const handoff = options.handoff;
  if (!handoff) return;
  registerCreateTool({ server, run }, handoff);
  registerTurnTools({ server, run }, handoff);
  registerStopTool({ server, run }, handoff);
}

function registerCreateTool(
  { server, run }: Pick<ToolContext, "server" | "run">,
  handoff: NonNullable<ToolContext["options"]["handoff"]>,
): void {
  if (handoff.serves("task.handoff.create"))
    server.registerTool(
      "coding_task_create",
      {
        title: "Start a coding task",
        description: `Start one agent only when coding_project_list reports capabilities.create. Commands must be on. Use the listed projectId and set expectedRevision to the listed revision. Farol checks the revision before storing the task and does not lock it. The listed sandbox applies even with full Commands. A read-only agent cannot write. Put the goal, allowed paths, checks and requested report in message (8 KiB maximum). The owner can release the folder for another agent even if the earlier agent is still running. Only a known receipt with a turn confirms a start. ${unknownRule}`,
        inputSchema: z.strictObject({
          operationId,
          projectId: id,
          expectedRevision: z.string().regex(/^([0-9a-f]{40}|[0-9a-f]{64})$/u),
          message,
        }),
        annotations: effectAnnotations,
      },
      async ({ operationId, ...input }, ctx) =>
        run(
          entry("coding_task_create"),
          ctx.mcpReq.signal,
          (call) =>
            handoff.effect("task.handoff.create", input, operationId, call),
          operationId,
          undefined,
          true,
        ),
    );
}

function registerTurnTools(
  { server, run }: Pick<ToolContext, "server" | "run">,
  handoff: NonNullable<ToolContext["options"]["handoff"]>,
): void {
  if (handoff.serves("task.handoff.message"))
    server.registerTool(
      "coding_task_message",
      {
        title: "Correct a running coding task",
        description: `Send one further instruction, at most 8 KiB, to a running task, naming its current dispatchId. Only when coding_task_status reports capabilities.message for it; a turn started before Farol restarted cannot be messaged. ${unknownRule}`,
        inputSchema: follow,
        annotations: effectAnnotations,
      },
      async ({ operationId, ...input }, ctx) =>
        run(
          entry("coding_task_message"),
          ctx.mcpReq.signal,
          (call) =>
            handoff.effect("task.handoff.message", input, operationId, call),
          operationId,
          undefined,
          true,
        ),
    );
  if (handoff.serves("task.handoff.continue"))
    server.registerTool(
      "coding_task_continue",
      {
        title: "Continue an ended coding task",
        description: `Start the next turn of an ended task with a message of at most 8 KiB, naming its current dispatchId. Only when coding_task_status reports capabilities.continue for it. The new turn has a new dispatchId. accepted is not started. ${unknownRule}`,
        inputSchema: follow,
        annotations: effectAnnotations,
      },
      async ({ operationId, ...input }, ctx) =>
        run(
          entry("coding_task_continue"),
          ctx.mcpReq.signal,
          (call) =>
            handoff.effect("task.handoff.continue", input, operationId, call),
          operationId,
          undefined,
          true,
        ),
    );
}

function registerStopTool(
  { server, run }: Pick<ToolContext, "server" | "run">,
  handoff: NonNullable<ToolContext["options"]["handoff"]>,
): void {
  if (handoff.serves("task.handoff.stop"))
    server.registerTool(
      "coding_task_stop",
      {
        title: "Request a stop of a coding task",
        description: `Ask the provider to interrupt the current turn of a running task, naming its dispatchId. Only when coding_task_status reports capabilities.cancel; otherwise the owner stops it in the provider's own app. requested is not ended: read the status until the lifecycle ends, and the turn may still complete first. After a stop is stored, that turn cannot be messaged or stopped again, even if the provider refuses the stop. Disconnecting ChatGPT stops nothing. ${unknownRule}`,
        inputSchema: z.strictObject({
          operationId,
          taskId,
          dispatchId: id,
        }),
        annotations: effectAnnotations,
      },
      async ({ operationId, ...input }, ctx) =>
        run(
          entry("coding_task_stop"),
          ctx.mcpReq.signal,
          (call) =>
            handoff.effect("task.handoff.stop", input, operationId, call),
          operationId,
          undefined,
          true,
        ),
    );
}
