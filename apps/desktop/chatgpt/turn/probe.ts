import { z } from "zod";
import { MAX_PREPARED_COMPOSER_CHARACTERS } from "../scripts";

// What each in-page ChatGPT script may answer, as the closed shape the route
// parses before it trusts a word of it. Every schema is strict about unknown
// keys and bounded in size: a page reply of any other shape is refused, never
// reinterpreted.

export const probeSchema = z.strictObject({
  composerVisible: z.boolean(),
  signInVisible: z.boolean(),
});

// What an in-page submission script returns when it finds the page on
// another URL than the identity the caller validated: it has then touched
// nothing — not the composer, not the send control — and says only that.
const navigatedTaskSchema = z.strictObject({ navigated: z.literal(true) });

// Bound the in-page snapshot to the existing ChatGPT prompt limit.
export const preparedTaskSchema = z.union([
  navigatedTaskSchema,
  z.strictObject({ appSelectionLost: z.literal(true) }),
  z.strictObject({ draftPresent: z.literal(true) }),
  z.strictObject({
    ready: z.boolean(),
    preparedComposerText: z
      .string()
      .max(MAX_PREPARED_COMPOSER_CHARACTERS)
      .optional(),
    baselineAssistantCount: z.number().int().nonnegative(),
    baselineUserCount: z.number().int().nonnegative(),
    baselineMessageIds: z
      .array(z.string().min(1).max(256))
      .max(512)
      .optional()
      .default([]),
  }),
]);

// A control click's acknowledgement (the stop control on cancel).
export const activatedControlSchema = z.strictObject({
  activated: z.boolean(),
});

// The send click's acknowledgement: the same, or the in-page refusal above.
export const activatedTaskSchema = z.union([
  navigatedTaskSchema,
  z.strictObject({ appSelectionLost: z.literal(true) }),
  z.strictObject({ draftPresent: z.literal(true) }),
  activatedControlSchema,
]);

export const activityProbeSchema = z.strictObject({ running: z.boolean() });

// What the cancellation scripts answer. Each one checks inside the page that it
// is still the document the cancellation was bound to, and otherwise touches
// nothing and says so: `navigated` for another path or a replaced document,
// `expired` for a click script that arrived after its deadline.
export const cancelBoundSchema = z.union([
  navigatedTaskSchema,
  z.strictObject({
    bound: z.literal(true),
    path: z.string().min(1).max(2_048),
  }),
]);
export const cancelActivationSchema = z.union([
  navigatedTaskSchema,
  z.strictObject({ expired: z.literal(true) }),
  activatedControlSchema,
]);
export const cancelConfirmationSchema = z.union([
  navigatedTaskSchema,
  activityProbeSchema,
]);

export const appBindingSchema = z.discriminatedUnion("state", [
  z.strictObject({ state: z.literal("bound") }),
  z.strictObject({ state: z.literal("navigated") }),
  z.strictObject({
    state: z.literal("blocked"),
    reason: z.enum([
      "missing",
      "ambiguous",
      "conflict",
      "draft_present",
      "selection_not_observed",
    ]),
  }),
]);
