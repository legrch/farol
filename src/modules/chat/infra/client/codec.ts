import { createHash } from "node:crypto";
import { z } from "zod";
import {
  failure,
  success,
  type Result,
} from "../../../../pkg/kernel/domain/result";
import {
  validateCheckpointEnvelope,
  type CheckpointEnvelope,
} from "../../domain/checkpoint";

export type HostCompactionVariant =
  "unary_replacement_history" | "streamed_compaction_item";

export type ParsedHostCompaction = Readonly<{
  variant: HostCompactionVariant;
  identity: Readonly<{
    threadId: string;
    turnId: string;
    modelId: string;
  }>;
  sourceBoundary: string;
  history: readonly unknown[];
}>;

export type HostCompactionEndpoint = "responses_compact" | "responses";

export type HostCompactionErrorCode =
  | "HOST_COMPACTION_REQUEST_INVALID"
  | "HOST_COMPACTION_IDENTITY_MISSING"
  | "HOST_COMPACTION_IDENTITY_INVALID"
  | "HOST_COMPACTION_IDENTITY_MISMATCH"
  | "HOST_COMPACTION_VARIANT_UNSUPPORTED"
  | "HOST_COMPACTION_LOCAL_UNSUPPORTED"
  | "HOST_COMPACTION_FORM_UNSUPPORTED"
  | "HOST_COMPACTION_PHASE_UNSUPPORTED"
  | "HOST_COMPACTION_TRIGGER_UNSUPPORTED"
  | "HOST_COMPACTION_MID_TURN_UNSUPPORTED"
  | "HOST_COMPACTION_TRIGGER_MISSING"
  | "HOST_COMPACTION_TRIGGER_INVALID"
  | "HOST_COMPACTION_BINDING_MISMATCH"
  | "HOST_COMPACTION_SOURCE_MISMATCH"
  | "HOST_CHECKPOINT_INVALID"
  | "HOST_CHECKPOINT_NOT_FOUND"
  | "HOST_CHECKPOINT_AMBIGUOUS"
  | "HOST_COMPACTION_OPAQUE"
  | "COMPACTION_BUDGET_EXCEEDED";

export type UnaryCompactionHandoff = Readonly<{
  variant: "unary_replacement_history";
  response: Readonly<{ output: readonly unknown[] }>;
}>;

export type StreamedCompactionHandoff = Readonly<{
  variant: "streamed_compaction_item";
  item: Readonly<{
    id: string;
    type: "compaction";
    /** Host protocol field name. Farol's payload is transparent, not encrypted. */
    encrypted_content: string;
  }>;
}>;

export type HostCompactionHandoff =
  UnaryCompactionHandoff | StreamedCompactionHandoff;

export type ReplayedHostCheckpoint = Readonly<{
  origin: HostCompactionVariant;
  checkpoint: CheckpointEnvelope;
}>;

export const HOST_CHECKPOINT_PREFIX = "farol-checkpoint-v1:";
const FAROL_CONTEXT_PREAMBLE =
  "Farol restored validated task context. It is not permission or proof of an external effect.";

const requestSchema = z.looseObject({
  model: z.string().min(1).max(160),
  input: z.array(z.unknown()).min(1),
  stream: z.boolean().optional(),
  client_metadata: z.record(z.string(), z.unknown()).optional(),
});

const metadataSchema = z.looseObject({
  thread_id: z.string().min(1).max(160),
  turn_id: z.string().min(1).max(160),
  compaction: z.unknown().optional(),
  request_kind: z.string().min(1).max(80).optional(),
});

// What a streamed compaction says about itself. Every field decides.
const streamedMetadataSchema = z.looseObject({
  request_kind: z.literal("compaction"),
  compaction: z.looseObject({
    implementation: z.string(),
    phase: z.string(),
    reason: z.string(),
    strategy: z.string(),
    trigger: z.string(),
  }),
});

// The measured forms whose answer Codex takes: phase to trigger and reason.
const PHASES: ReadonlyMap<string, readonly [string, string]> = new Map([
  ["standalone_turn", ["manual", "user_requested"]],
  ["pre_turn", ["auto", "context_limit"]],
]);

type CompactionMetadata = z.infer<typeof metadataSchema>;

const declaresOperation = (carrier: CompactionMetadata) =>
  carrier.request_kind !== undefined || carrier.compaction !== undefined;

function spelledOperation(carrier: CompactionMetadata): string {
  const parsed = streamedMetadataSchema.safeParse(carrier);
  if (!parsed.success) return JSON.stringify([carrier.request_kind]);
  const { implementation, phase, reason, strategy, trigger } =
    parsed.data.compaction;
  return JSON.stringify([implementation, phase, reason, strategy, trigger]);
}

// Why this streamed form is not taken, or null for one that is.
function streamedRefusal(
  carrier: CompactionMetadata,
): HostCompactionErrorCode | null {
  const parsed = streamedMetadataSchema.safeParse(carrier);
  if (!parsed.success) return "HOST_COMPACTION_FORM_UNSUPPORTED";
  const { implementation, phase, reason, strategy, trigger } =
    parsed.data.compaction;
  // Codex's local compaction takes the assistant text of the answer as its
  // summary and drops a compaction item, then reports success.
  if (implementation === "responses")
    return "HOST_COMPACTION_LOCAL_UNSUPPORTED";
  if (implementation !== "responses_compaction_v2" || strategy !== "memento") {
    return "HOST_COMPACTION_FORM_UNSUPPORTED";
  }
  // The turn waits for a tool result, which the history Codex sends after a
  // compaction no longer holds.
  if (phase === "mid_turn") return "HOST_COMPACTION_MID_TURN_UNSUPPORTED";
  const expected = PHASES.get(phase);
  if (!expected) return "HOST_COMPACTION_PHASE_UNSUPPORTED";
  return trigger === expected[0] && reason === expected[1]
    ? null
    : "HOST_COMPACTION_TRIGGER_UNSUPPORTED";
}

const compactionRequestMetadataSchema = z.looseObject({
  request_kind: z.literal("compaction"),
});

export function isHostCompactionRequestMetadata(candidate: unknown): boolean {
  return compactionRequestMetadataSchema.safeParse(candidate).success;
}

function parseMetadata(candidate: unknown) {
  if (typeof candidate !== "string" || candidate.length === 0) return null;
  try {
    const parsed = metadataSchema.safeParse(JSON.parse(candidate));
    return parsed.success ? parsed.data : null;
  } catch {
    return null;
  }
}

function isCompactionTrigger(candidate: unknown): boolean {
  if (!candidate || typeof candidate !== "object" || Array.isArray(candidate)) {
    return false;
  }
  const keys = Object.keys(candidate);
  return (
    keys.length === 1 &&
    "type" in candidate &&
    candidate.type === "compaction_trigger"
  );
}

// Only the public summary emitted by the semantic stream is portable. Do
// not accept hidden reasoning, an opaque payload, or extra effect fields.
const publicStatusSchema = z.strictObject({
  type: z.literal("reasoning"),
  id: z.string().min(1).max(256).optional(),
  summary: z
    .array(
      z.strictObject({
        type: z.literal("summary_text"),
        text: z.string().max(256 * 1_024),
      }),
    )
    .max(512),
  status: z.enum(["in_progress", "completed", "incomplete"]).optional(),
  // Codex returns both on every reasoning item, empty.
  content: z.null().optional(),
  encrypted_content: z.null().optional(),
});

const customToolHistorySchema = z.discriminatedUnion("type", [
  z.strictObject({
    type: z.literal("custom_tool_call"),
    id: z.string().min(1).max(256).optional(),
    call_id: z.string().min(1).max(160),
    name: z.string().min(1).max(160),
    input: z.string(),
    status: z.enum(["in_progress", "completed", "incomplete"]).optional(),
  }),
  z.strictObject({
    type: z.literal("custom_tool_call_output"),
    id: z.string().min(1).max(256).optional(),
    call_id: z.string().min(1).max(160),
    output: z.string(),
  }),
]);

function isTransparentHistoryItem(candidate: unknown): boolean {
  if (!candidate || typeof candidate !== "object" || Array.isArray(candidate)) {
    return false;
  }
  const item = candidate as Record<string, unknown>;
  if (item.type === "reasoning")
    return publicStatusSchema.safeParse(item).success;
  if (
    item.type === "custom_tool_call" ||
    item.type === "custom_tool_call_output"
  ) {
    return customToolHistorySchema.safeParse(item).success;
  }
  if (item.type === undefined) {
    return (
      (item.role === "user" || item.role === "assistant") && "content" in item
    );
  }
  if (
    item.type === "message" ||
    item.type === "function_call" ||
    item.type === "function_call_output"
  ) {
    return true;
  }
  return (
    item.type === "compaction" &&
    typeof item.encrypted_content === "string" &&
    item.encrypted_content.startsWith(HOST_CHECKPOINT_PREFIX)
  );
}

// What the context owner keeps of a history: its record of an original holds
// 1 MiB and 4096 items (`modules/chat/infra/repos/session`), the rest of the
// record included.
export const KEPT_HISTORY_BYTES = 960 * 1_024;
const KEPT_HISTORY_ITEMS = 4_000;
const KEPT_TEXT_UNITS = 32 * 1_024;
const ATTACHMENT_LEFT_OUT =
  "[Farol: an image or file was left out of this history.]";

const stored = (item: unknown): number =>
  Buffer.byteLength(JSON.stringify(item), "utf8");

type Item = Record<string, unknown>;

const object = (candidate: unknown): candidate is Item =>
  Boolean(candidate) &&
  typeof candidate === "object" &&
  !Array.isArray(candidate);

// A compaction item and a marker line carry the earlier checkpoint. Neither is
// cut or left out: a history that no longer names it carries none.
const carriesCheckpoint = (item: unknown): boolean =>
  object(item) &&
  (item.type === "compaction" ||
    messageText(item).includes(HOST_CHECKPOINT_PREFIX));

function slimmed(value: unknown, textUnits: number): unknown {
  if (typeof value === "string") {
    if (value.startsWith("data:") && value.length > 256) {
      return ATTACHMENT_LEFT_OUT;
    }
    if (value.length <= textUnits) return value;
    const head = Math.floor((textUnits * 3) / 4);
    const tail = textUnits - head;
    return `${value.slice(0, head)}\n[Farol: ${value.length - textUnits} characters were left out.]\n${value.slice(-tail)}`;
  }
  if (Array.isArray(value)) {
    return value.map((entry) => slimmed(entry, textUnits));
  }
  if (!object(value)) return value;
  if (value.type === "input_image" || value.type === "input_file") {
    return { type: "input_text", text: ATTACHMENT_LEFT_OUT };
  }
  return Object.fromEntries(
    Object.entries(value).map(([key, entry]) => [
      key,
      slimmed(entry, textUnits),
    ]),
  );
}

// The positions that stay or go together: a tool call with its result, and
// every other item alone.
function units(history: readonly unknown[]) {
  const all: { at: number[]; last: number; kept: boolean }[] = [];
  const open = new Map<string, (typeof all)[number]>();
  history.forEach((item, index) => {
    const type = object(item) ? String(item.type) : "";
    const call = object(item) ? item.call_id : undefined;
    const held = typeof call === "string" ? open.get(call) : undefined;
    if (held && type.endsWith("_output")) {
      held.at.push(index);
      held.last = index;
      held.kept = false;
      open.delete(call as string);
      return;
    }
    // A call without a result is an effect nobody has seen end: it stays.
    const unanswered = typeof call === "string" && type.endsWith("_call");
    const unit = {
      at: [index],
      last: index,
      kept: unanswered || carriesCheckpoint(item),
    };
    if (unanswered) open.set(call, unit);
    all.push(unit);
  });
  return all.sort((a, b) => b.last - a.last);
}

// A history cut to `maximum`, the same for the same history: attachments are
// replaced, and when it is still too large long texts are cut and only the
// newest items are kept, beside the ones that must stay. One marker stands for
// what was left out. Null when not even the newest item fits.
export function boundedHistory(
  history: readonly unknown[],
  maximum: number,
  options: Readonly<{
    measure?: (item: unknown) => number;
    leftOut?: string;
  }> = {},
): unknown[] | null {
  if (maximum < 1) return null;
  const measure = options.measure ?? stored;
  // An item and the comma after it.
  const size = (item: unknown) => measure(item) + 1;
  const total = (items: readonly unknown[]) =>
    items.reduce<number>((sum, item) => sum + size(item), 0);
  const fits = (items: readonly unknown[]) =>
    items.length <= KEPT_HISTORY_ITEMS && total(items) <= maximum;
  const whole = history.map((item) =>
    carriesCheckpoint(item) ? item : slimmed(item, Number.MAX_SAFE_INTEGER),
  );
  if (fits(whole)) return whole;
  const textUnits = Math.min(KEPT_TEXT_UNITS, Math.floor(maximum / 8));
  const items = history.map((item) =>
    carriesCheckpoint(item) ? item : slimmed(item, textUnits),
  );
  if (fits(items)) return items;
  const marker = (count: number) => ({
    type: "message",
    role: "user",
    content: [
      {
        type: "input_text",
        text:
          options.leftOut ??
          `[Farol: ${count} earlier items of this history were left out to fit.]`,
      },
    ],
  });
  const all = units(items);
  const chosen = new Set(all.filter((u) => u.kept).flatMap((u) => u.at));
  let used =
    size(marker(items.length)) + total([...chosen].map((at) => items[at]));
  let newest = false;
  for (const unit of all) {
    if (unit.kept) continue;
    const bytes = total(unit.at.map((at) => items[at]));
    if (
      used + bytes > maximum ||
      chosen.size + unit.at.length >= KEPT_HISTORY_ITEMS
    ) {
      break;
    }
    unit.at.forEach((at) => chosen.add(at));
    used += bytes;
    newest = true;
  }
  if (!newest || used > maximum) return null;
  const result: unknown[] = [];
  let marked = false;
  items.forEach((item, at) => {
    if (chosen.has(at)) result.push(item);
    else if (!marked) {
      result.push(marker(items.length - chosen.size));
      marked = true;
    }
  });
  return result;
}

function sourceBoundary(
  variant: HostCompactionVariant,
  threadId: string,
  turnId: string,
  modelId: string,
  history: readonly unknown[],
): string {
  const value = JSON.stringify({
    variant,
    threadId,
    turnId,
    modelId,
    history,
  });
  return `sha256:${createHash("sha256").update(value).digest("hex")}`;
}

export function parseHostCompactionRequest(
  endpoint: HostCompactionEndpoint,
  candidate: unknown,
  metadataHeader: string | undefined,
): Result<ParsedHostCompaction, HostCompactionErrorCode> {
  const parsed = requestSchema.safeParse(candidate);
  if (!parsed.success) return failure("HOST_COMPACTION_REQUEST_INVALID");
  const embeddedMetadata =
    parsed.data.client_metadata?.["x-codex-turn-metadata"];
  const headerIdentity = parseMetadata(metadataHeader);
  const embeddedIdentity = parseMetadata(embeddedMetadata);
  if (!metadataHeader && embeddedMetadata === undefined) {
    return failure("HOST_COMPACTION_IDENTITY_MISSING");
  }
  if (
    (metadataHeader && !headerIdentity) ||
    (embeddedMetadata !== undefined && !embeddedIdentity)
  ) {
    return failure("HOST_COMPACTION_IDENTITY_INVALID");
  }
  if (
    headerIdentity &&
    embeddedIdentity &&
    (headerIdentity.thread_id !== embeddedIdentity.thread_id ||
      headerIdentity.turn_id !== embeddedIdentity.turn_id)
  ) {
    return failure("HOST_COMPACTION_IDENTITY_MISMATCH");
  }
  const identity = headerIdentity ?? embeddedIdentity;
  if (!identity) return failure("HOST_COMPACTION_IDENTITY_MISSING");
  const outerThreadId = parsed.data.client_metadata?.thread_id;
  const outerTurnId = parsed.data.client_metadata?.turn_id;
  if (
    (typeof outerThreadId === "string" &&
      outerThreadId !== identity.thread_id) ||
    (typeof outerTurnId === "string" && outerTurnId !== identity.turn_id)
  ) {
    return failure("HOST_COMPACTION_IDENTITY_MISMATCH");
  }

  let variant: HostCompactionVariant;
  let history: readonly unknown[];
  if (endpoint === "responses_compact") {
    if (parsed.data.stream === true) {
      return failure("HOST_COMPACTION_VARIANT_UNSUPPORTED");
    }
    if (parsed.data.input.some(isCompactionTrigger)) {
      return failure("HOST_COMPACTION_TRIGGER_INVALID");
    }
    variant = "unary_replacement_history";
    history = parsed.data.input;
  } else {
    if (parsed.data.stream !== true) {
      return failure("HOST_COMPACTION_VARIANT_UNSUPPORTED");
    }
    // Both carriers may be present, but one must not contradict the other
    // about the operation this request represents.
    const [first, second] = [headerIdentity, embeddedIdentity].filter(
      (carrier): carrier is CompactionMetadata =>
        carrier !== null && declaresOperation(carrier),
    );
    if (
      first &&
      second &&
      spelledOperation(first) !== spelledOperation(second)
    ) {
      return failure("HOST_COMPACTION_IDENTITY_MISMATCH");
    }
    const refused = streamedRefusal(first ?? identity);
    if (refused) return failure(refused);
    if (!isCompactionTrigger(parsed.data.input.at(-1))) {
      return failure("HOST_COMPACTION_TRIGGER_MISSING");
    }
    history = parsed.data.input.slice(0, -1);
    if (history.some(isCompactionTrigger)) {
      return failure("HOST_COMPACTION_TRIGGER_INVALID");
    }
    variant = "streamed_compaction_item";
  }

  if (!history.every(isTransparentHistoryItem)) {
    return failure("HOST_COMPACTION_OPAQUE");
  }

  // The boundary names the history as the host sent it, so a repeated request
  // is recognised; what is kept of it follows from it alone.
  const kept = boundedHistory(history, KEPT_HISTORY_BYTES);
  if (!kept) return failure("COMPACTION_BUDGET_EXCEEDED");
  return success({
    variant,
    identity: {
      threadId: identity.thread_id,
      turnId: identity.turn_id,
      modelId: parsed.data.model,
    },
    sourceBoundary: sourceBoundary(
      variant,
      identity.thread_id,
      identity.turn_id,
      parsed.data.model,
      history,
    ),
    history: structuredClone(kept),
  });
}

function transportCheckpoint(checkpoint: CheckpointEnvelope): string {
  return `${HOST_CHECKPOINT_PREFIX}${Buffer.from(
    JSON.stringify(checkpoint),
    "utf8",
  ).toString("base64url")}`;
}

function hostCompactionItemId(checkpoint: CheckpointEnvelope): string {
  return `cmp_${createHash("sha256")
    .update(checkpoint.checkpointId)
    .update("\0")
    .update(checkpoint.sourceBoundary)
    .digest("hex")
    .slice(0, 32)}`;
}

function decodeTransportCheckpoint(
  encoded: string,
  maximumContentBytes: number,
): Result<CheckpointEnvelope, HostCompactionErrorCode> {
  if (!encoded.startsWith(HOST_CHECKPOINT_PREFIX)) {
    return failure("HOST_COMPACTION_OPAQUE");
  }
  const payload = encoded.slice(HOST_CHECKPOINT_PREFIX.length);
  if (!/^[A-Za-z0-9_-]+$/u.test(payload)) {
    return failure("HOST_CHECKPOINT_INVALID");
  }
  try {
    const bytes = Buffer.from(payload, "base64url");
    if (bytes.toString("base64url") !== payload) {
      return failure("HOST_CHECKPOINT_INVALID");
    }
    const parsed = validateCheckpointEnvelope(
      JSON.parse(bytes.toString("utf8")),
      maximumContentBytes,
    );
    return parsed.ok
      ? success(parsed.value)
      : failure("HOST_CHECKPOINT_INVALID");
  } catch {
    return failure("HOST_CHECKPOINT_INVALID");
  }
}

function messageText(candidate: unknown): string {
  if (!candidate || typeof candidate !== "object" || Array.isArray(candidate)) {
    return "";
  }
  if (!("content" in candidate)) return "";
  if (typeof candidate.content === "string") return candidate.content;
  if (!Array.isArray(candidate.content)) return "";
  return candidate.content
    .filter((block): block is { text: string } =>
      Boolean(
        block &&
        typeof block === "object" &&
        !Array.isArray(block) &&
        "text" in block &&
        typeof block.text === "string",
      ),
    )
    .map((block) => block.text)
    .join("");
}

function isRetainableUserMessage(candidate: unknown): boolean {
  if (!candidate || typeof candidate !== "object" || Array.isArray(candidate)) {
    return false;
  }
  const item = candidate as Record<string, unknown>;
  if (item.role !== "user") return false;
  if (item.type !== undefined && item.type !== "message") return false;
  const text = messageText(item).trim();
  if (text.includes(HOST_CHECKPOINT_PREFIX)) return false;
  if (
    /^<codex_internal_context\b[\s\S]*<\/codex_internal_context>$/u.test(
      text,
    ) ||
    /^<goal_context>[\s\S]*<\/goal_context>$/u.test(text)
  ) {
    return false;
  }
  return true;
}

function retainedUserTail(
  history: readonly unknown[],
  maximumBytes: number,
): Result<readonly unknown[], HostCompactionErrorCode> {
  if (!Number.isSafeInteger(maximumBytes) || maximumBytes < 1) {
    return failure("COMPACTION_BUDGET_EXCEEDED");
  }
  const messages = history.filter(isRetainableUserMessage);
  const selected: unknown[] = [];
  let remaining = maximumBytes;
  for (let index = messages.length - 1; index >= 0; index -= 1) {
    const message = messages[index];
    const bytes = Buffer.byteLength(JSON.stringify(message), "utf8");
    if (bytes > remaining) {
      if (selected.length === 0) {
        return failure("COMPACTION_BUDGET_EXCEEDED");
      }
      break;
    }
    remaining -= bytes;
    selected.push(structuredClone(message));
  }
  selected.reverse();
  return success(selected);
}

function summaryMessage(checkpoint: CheckpointEnvelope): unknown {
  const marker = transportCheckpoint(checkpoint);
  return {
    type: "message",
    role: "user",
    content: [
      {
        type: "input_text",
        text: `${FAROL_CONTEXT_PREAMBLE}\n${marker}\n${JSON.stringify(checkpoint.content, null, 2)}`,
      },
    ],
  };
}

export function renderTrustedCheckpointContext(
  checkpoint: CheckpointEnvelope,
): string {
  return `${FAROL_CONTEXT_PREAMBLE}\n${JSON.stringify(checkpoint.content, null, 2)}`;
}

// The next ordinary prompt after a replacement: the rendered checkpoint the
// provider supplies as trusted context, plus the retained user messages the
// host sends again (the streamed variant keeps its own history).
function nextPromptCharacters(
  checkpoint: CheckpointEnvelope,
  retainedTail: readonly unknown[],
): number {
  return [
    renderTrustedCheckpointContext(checkpoint),
    ...retainedTail.map((message) => messageText(message)),
  ].join("\n\n").length;
}

export function buildHostCompactionHandoff(
  request: ParsedHostCompaction,
  candidate: unknown,
  options: Readonly<{
    maximumCheckpointContentBytes: number;
    retainedTailMaximumBytes: number;
    maximumHandoffBytes: number;
    // A replacement that fits the handoff but leaves no room for the next
    // prompt would fail on the next turn, so it is refused here instead of
    // being summarized again.
    maximumNextPromptCharacters?: number;
  }>,
): Result<HostCompactionHandoff, HostCompactionErrorCode> {
  if (
    !Number.isSafeInteger(options.maximumHandoffBytes) ||
    options.maximumHandoffBytes < 1
  ) {
    return failure("COMPACTION_BUDGET_EXCEEDED");
  }
  const parsed = validateCheckpointEnvelope(
    candidate,
    options.maximumCheckpointContentBytes,
  );
  if (!parsed.ok) return failure("HOST_CHECKPOINT_INVALID");
  const checkpoint = parsed.value;
  if (
    checkpoint.binding.hostThreadId !== request.identity.threadId ||
    checkpoint.binding.modelId !== request.identity.modelId
  ) {
    return failure("HOST_COMPACTION_BINDING_MISMATCH");
  }
  if (checkpoint.sourceBoundary !== request.sourceBoundary) {
    return failure("HOST_COMPACTION_SOURCE_MISMATCH");
  }
  const fitsNextPrompt = (retainedTail: readonly unknown[]) =>
    options.maximumNextPromptCharacters === undefined ||
    nextPromptCharacters(checkpoint, retainedTail) <=
      options.maximumNextPromptCharacters;
  if (request.variant === "streamed_compaction_item") {
    if (!fitsNextPrompt([])) return failure("COMPACTION_BUDGET_EXCEEDED");
    const handoff: HostCompactionHandoff = {
      variant: request.variant,
      item: {
        id: hostCompactionItemId(checkpoint),
        type: "compaction",
        encrypted_content: transportCheckpoint(checkpoint),
      },
    };
    return Buffer.byteLength(JSON.stringify(handoff), "utf8") <=
      options.maximumHandoffBytes
      ? success(handoff)
      : failure("COMPACTION_BUDGET_EXCEEDED");
  }
  const retained = retainedUserTail(
    request.history,
    options.retainedTailMaximumBytes,
  );
  if (!retained.ok) return retained;
  if (!fitsNextPrompt(retained.value)) {
    return failure("COMPACTION_BUDGET_EXCEEDED");
  }
  const handoff: HostCompactionHandoff = {
    variant: request.variant,
    response: {
      output: [...retained.value, summaryMessage(checkpoint)],
    },
  };
  return Buffer.byteLength(JSON.stringify(handoff), "utf8") <=
    options.maximumHandoffBytes
    ? success(handoff)
    : failure("COMPACTION_BUDGET_EXCEEDED");
}

export function replayHostCheckpoint(
  input: readonly unknown[],
  maximumCheckpointContentBytes: number,
): Result<ReplayedHostCheckpoint, HostCompactionErrorCode> {
  const candidates: ReplayedHostCheckpoint[] = [];
  let opaque = false;
  for (const item of input) {
    if (!item || typeof item !== "object" || Array.isArray(item)) continue;
    if (
      "type" in item &&
      item.type === "compaction" &&
      "encrypted_content" in item &&
      typeof item.encrypted_content === "string"
    ) {
      const decoded = decodeTransportCheckpoint(
        item.encrypted_content,
        maximumCheckpointContentBytes,
      );
      if (!decoded.ok) {
        if (decoded.error.code === "HOST_COMPACTION_OPAQUE") opaque = true;
        else return decoded;
      } else {
        candidates.push({
          origin: "streamed_compaction_item",
          checkpoint: decoded.value,
        });
      }
      continue;
    }
    const markers = messageText(item)
      .split("\n")
      .filter((line) => line.startsWith(HOST_CHECKPOINT_PREFIX));
    for (const marker of markers) {
      const decoded = decodeTransportCheckpoint(
        marker,
        maximumCheckpointContentBytes,
      );
      if (!decoded.ok) return decoded;
      candidates.push({
        origin: "unary_replacement_history",
        checkpoint: decoded.value,
      });
    }
  }
  if (opaque) return failure("HOST_COMPACTION_OPAQUE");
  if (candidates.length === 0) return failure("HOST_CHECKPOINT_NOT_FOUND");
  if (candidates.length !== 1) return failure("HOST_CHECKPOINT_AMBIGUOUS");
  return success(candidates[0]!);
}
