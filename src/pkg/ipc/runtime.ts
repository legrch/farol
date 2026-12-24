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

/** What the window says about the embedded page. `site` is the host of a
 * refused link the owner clicked and may open in his browser; the address
 * itself stays in the main process. */
export const PageNoticeSchema = z.strictObject({
  id: z.number().int().positive(),
  kind: z.enum(["link-refused", "address-refused", "sign-in-failed"]),
  site: z.string().max(253).optional(),
});
export type PageNotice = z.infer<typeof PageNoticeSchema>;
export const PageNoticeRequestSchema = z.union([
  z.strictObject({ action: z.literal("read") }),
  z.strictObject({
    action: z.enum(["open", "again", "dismiss"]),
    id: z.number().int().positive(),
  }),
]);
export type PageNoticeRequest = z.infer<typeof PageNoticeRequestSchema>;

export const BrowserHistoryStateSchema = z.strictObject({
  taskId: z.string().max(200),
  back: z.boolean(),
  forward: z.boolean(),
});
export const BrowserHistoryReplySchema = BrowserHistoryStateSchema.extend({
  handled: z.boolean(),
});
