import { z } from "zod";

export const RuntimeStateSchema = z.enum(["starting", "ready"]);

export type RuntimeState = z.infer<typeof RuntimeStateSchema>;

export const BrowserRouteStatusSchema = z.strictObject({
  state: z.enum(["loading", "loaded", "failed"]),
});

export type BrowserRouteStatus = z.infer<typeof BrowserRouteStatusSchema>;

export const BrowserHistoryStateSchema = z.strictObject({
  taskId: z.string().max(200),
  back: z.boolean(),
  forward: z.boolean(),
});
export const BrowserHistoryReplySchema = BrowserHistoryStateSchema.extend({
  handled: z.boolean(),
});
