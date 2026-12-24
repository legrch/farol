import { z } from "zod";

export const RuntimeStateSchema = z.enum(["starting", "ready"]);

export type RuntimeState = z.infer<typeof RuntimeStateSchema>;

/** What became of Farol's engine, as the window shows it. */
export const EngineStateSchema = z.enum([
  "running",
  "restarting",
  "restarted",
  "stopped",
]);
export type EngineState = z.infer<typeof EngineStateSchema>;

/** What the owner may ask of the window while the engine keeps stopping. */
export type EngineAction = "retry" | "quit";

/** No change is offered: the engine is not there. */
export function engineDown(state: EngineState | undefined): boolean {
  return state === "restarting" || state === "stopped";
}

export const BrowserRouteStatusSchema = z.strictObject({
  state: z.enum(["loading", "loaded", "failed"]),
});

export const BrowserHistoryStateSchema = z.strictObject({
  taskId: z.string().max(200),
  back: z.boolean(),
  forward: z.boolean(),
});
export const BrowserHistoryReplySchema = BrowserHistoryStateSchema.extend({
  handled: z.boolean(),
});
