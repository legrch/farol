import { z } from "zod";
import {
  failure,
  success,
  type Result,
} from "../../../pkg/kernel/domain/result";

// The checkpoint a compaction handoff carries, as the host codec reads it back
// from a turn. Go stores checkpoints and decides about them.
export type ContextSource = "retained_agent" | "canonical_history";

export type ContextBinding = Readonly<{
  ownerId: string;
  taskId: string;
  hostThreadId: string;
  sessionId: string;
  providerProfileId: string;
  modelId: string;
  mode: string;
}>;

const MAXIMUM_TEXT_CHARACTERS = 4_096;
const boundedText = z.string().trim().min(1).max(MAXIMUM_TEXT_CHARACTERS);
const boundedList = z.array(boundedText).max(64);
const evidenceItem = z.strictObject({
  description: boundedText,
  evidenceRefs: z.array(z.string().trim().min(1).max(512)).max(32),
});
const unknownOutcome = z.strictObject({
  operationRef: z.string().trim().min(1).max(160),
  description: boundedText,
});
const reference = z.strictObject({
  reference: z.string().trim().min(1).max(1_024),
  availability: z.enum(["available", "unavailable"]),
});

const checkpointContentSchema = z.strictObject({
  goal: boundedText,
  activeConstraints: boundedList,
  latestCorrections: boundedList,
  keyDecisions: boundedList,
  completedWork: z.array(evidenceItem).max(64),
  unfinishedWork: boundedList,
  unresolvedQuestions: boundedList,
  unknownOutcomes: z.array(unknownOutcome).max(64),
  artifactRefs: z.array(reference).max(64),
  attachmentRefs: z.array(reference).max(32),
  nextSafeStep: boundedText,
});

const bindingSchema = z.strictObject({
  ownerId: z.string().min(1).max(160),
  taskId: z.string().min(1).max(160),
  hostThreadId: z.string().min(1).max(160),
  sessionId: z.string().min(1).max(160),
  providerProfileId: z.string().min(1).max(160),
  modelId: z.string().min(1).max(160),
  mode: z.string().min(1).max(160),
});

const checkpointEnvelopeV1Schema = z.strictObject({
  schemaVersion: z.literal(1),
  checkpointId: z.string().min(1).max(160),
  operationId: z.string().min(1).max(160),
  providerOperationId: z.string().min(1).max(160),
  binding: bindingSchema,
  epoch: z.number().int().positive(),
  source: z.enum(["retained_agent", "canonical_history"]),
  sourceBoundary: z.string().min(1).max(160),
  sourceCursor: z.string().min(1).max(512),
  parentCheckpointId: z.string().min(1).max(160).nullable(),
  provider: z.strictObject({
    profileId: z.string().min(1).max(160),
    modelId: z.string().min(1).max(160),
    mode: z.string().min(1).max(160),
  }),
  createdAt: z.number().finite().nonnegative(),
  validation: z.literal("validated"),
  content: checkpointContentSchema,
});

// The continuation provider remains bound to the destination task. The
// summarizer is separate evidence, never a replacement execution identity.
const summarizerSourceSchema = z.strictObject({
  providerOperationId: z.string().min(1).max(160),
  sourceBoundary: z.string().min(1).max(160),
  sourceCursor: z.string().min(1).max(512),
});
const observedSelection = z.string().trim().min(1).max(160);
export const CheckpointSummarizerSchema = z.discriminatedUnion("engine", [
  summarizerSourceSchema.extend({
    engine: z.literal("current_chatgpt"),
    provider: z.literal("chatgpt-web"),
    observedModel: observedSelection.nullable(),
    observedEffort: observedSelection.nullable(),
  }),
  summarizerSourceSchema.extend({
    engine: z.literal("codex_luna"),
    provider: z.literal("codex"),
    observedModel: observedSelection,
    observedEffort: observedSelection,
  }),
]);
export type CheckpointSummarizer = Readonly<
  z.infer<typeof CheckpointSummarizerSchema>
>;
const checkpointEnvelopeV2Schema = checkpointEnvelopeV1Schema.extend({
  schemaVersion: z.literal(2),
  summarizer: CheckpointSummarizerSchema,
});
const checkpointEnvelopeSchema = z.discriminatedUnion("schemaVersion", [
  checkpointEnvelopeV1Schema,
  checkpointEnvelopeV2Schema,
]);

export type CheckpointContent = Readonly<
  z.infer<typeof checkpointContentSchema>
>;

export type CheckpointEnvelopeV1 = Readonly<{
  schemaVersion: 1;
  checkpointId: string;
  operationId: string;
  providerOperationId: string;
  binding: ContextBinding;
  epoch: number;
  source: ContextSource;
  sourceBoundary: string;
  sourceCursor: string;
  parentCheckpointId: string | null;
  provider: Readonly<{
    profileId: string;
    modelId: string;
    mode: string;
  }>;
  createdAt: number;
  validation: "validated";
  content: CheckpointContent;
}>;

export type CheckpointEnvelope =
  | CheckpointEnvelopeV1
  | Readonly<
      Omit<CheckpointEnvelopeV1, "schemaVersion"> & {
        schemaVersion: 2;
        summarizer: CheckpointSummarizer;
      }
    >;

// Facts the host's own record proves, independent of any model summary: the
// receipts that may be cited, completed work an earlier validated checkpoint
// already proved, and calls whose result never arrived.
export type AuthoritativeContextFacts = Readonly<{
  receipts: readonly string[];
  carriedWork: readonly Readonly<{
    description: string;
    evidenceRefs: readonly string[];
  }>[];
  unresolved: readonly Readonly<{
    operationRef: string;
    description: string;
  }>[];
}>;

export type CheckpointErrorCode =
  | "CHECKPOINT_CONTENT_INVALID"
  | "CHECKPOINT_CONTENT_OVERSIZED"
  | "CHECKPOINT_ENVELOPE_INVALID"
  | "CHECKPOINT_PROVIDER_BINDING_MISMATCH"
  | "CHECKPOINT_SUMMARIZER_BINDING_MISMATCH";

export function validateCheckpointContent(
  candidate: unknown,
  maximumBytes: number,
): Result<CheckpointContent, CheckpointErrorCode> {
  if (!Number.isSafeInteger(maximumBytes) || maximumBytes < 1) {
    return failure("CHECKPOINT_CONTENT_OVERSIZED");
  }
  let serialized: string;
  try {
    serialized = JSON.stringify(candidate);
  } catch {
    return failure("CHECKPOINT_CONTENT_INVALID");
  }
  const bytes = new TextEncoder().encode(serialized).byteLength;
  if (bytes > maximumBytes) {
    return failure("CHECKPOINT_CONTENT_OVERSIZED");
  }
  const parsed = checkpointContentSchema.safeParse(candidate);
  if (!parsed.success) return failure("CHECKPOINT_CONTENT_INVALID");
  return success(structuredClone(parsed.data));
}

export function validateCheckpointEnvelope(
  candidate: unknown,
  maximumContentBytes: number,
): Result<CheckpointEnvelope, CheckpointErrorCode> {
  const parsed = checkpointEnvelopeSchema.safeParse(candidate);
  if (!parsed.success) return failure("CHECKPOINT_ENVELOPE_INVALID");
  const content = validateCheckpointContent(
    parsed.data.content,
    maximumContentBytes,
  );
  if (!content.ok) return content;
  if (
    parsed.data.provider.profileId !== parsed.data.binding.providerProfileId ||
    parsed.data.provider.modelId !== parsed.data.binding.modelId ||
    parsed.data.provider.mode !== parsed.data.binding.mode
  ) {
    return failure("CHECKPOINT_PROVIDER_BINDING_MISMATCH");
  }
  if (
    parsed.data.schemaVersion === 2 &&
    (parsed.data.summarizer.providerOperationId !==
      parsed.data.providerOperationId ||
      parsed.data.summarizer.sourceBoundary !== parsed.data.sourceBoundary ||
      parsed.data.summarizer.sourceCursor !== parsed.data.sourceCursor)
  )
    return failure("CHECKPOINT_SUMMARIZER_BINDING_MISMATCH");
  return success(
    structuredClone({
      ...parsed.data,
      content: content.value,
    }) as CheckpointEnvelope,
  );
}
