// The verdicts of checkpoint validation, computed here from the current
// TypeScript and replayed by modules/chat/domain/session. `vitest -u` rewrites
// the rows; nobody edits them by hand. All text in them is invented.
import { createHash } from "node:crypto";
import { describe, expect, it } from "vitest";
import * as model from "../../src/modules/chat/domain/checkpoint";
import type {
  AuthoritativeContextFacts,
  CheckpointContent,
  CheckpointErrorCode,
  CheckpointEnvelopeV1,
} from "../../src/modules/chat/domain/checkpoint";
import type {
  ContextPhase,
  ContextSession,
} from "../../src/modules/chat/domain/context-continuity";

const codes = Object.keys({
  CHECKPOINT_CONTENT_INVALID: true,
  CHECKPOINT_CONTENT_OVERSIZED: true,
  CHECKPOINT_ENVELOPE_INVALID: true,
  CHECKPOINT_PROVIDER_BINDING_MISMATCH: true,
  CHECKPOINT_SUMMARIZER_BINDING_MISMATCH: true,
  CHECKPOINT_QUESTIONS_OVERFLOW: true,
} satisfies Record<CheckpointErrorCode, true>) as CheckpointErrorCode[];

// A row holds its input as JSON text so both languages parse the same bytes.
// ~R«x»3~ stands for xxx and ~L«item»3~ for item,item,item.
function expand(text: string): string {
  const macro = /~([RL])«([^«»]*)»(\d+)~/u;
  let out = text;
  for (let found = macro.exec(out); found; found = macro.exec(out)) {
    const [whole, kind, unit, count] = found;
    const value = Array<string>(Number(count))
      .fill(unit!)
      .join(kind === "L" ? "," : "");
    out =
      out.slice(0, found.index) + value + out.slice(found.index + whole.length);
  }
  return out;
}
const read = (text: string): unknown => JSON.parse(expand(text));
const R = (unit: string, count: number) => `~R«${unit}»${count}~`;

function written(value: unknown) {
  const json = JSON.stringify(value);
  return json.length <= 300
    ? { json }
    : {
        sha256: createHash("sha256").update(json).digest("hex"),
        bytes: Buffer.byteLength(json),
      };
}
function verdict(
  result:
    | { ok: true; value: unknown }
    | { ok: false; error: { code: CheckpointErrorCode } },
) {
  return result.ok ? written(result.value) : { code: result.error.code };
}

const content = {
  goal: "Ship the invented widget",
  activeConstraints: ["Keep the old colour"],
  latestCorrections: [],
  keyDecisions: ["Use two wheels"],
  completedWork: [
    { description: "Cut the frame", evidenceRefs: ["receipt-1"] },
  ],
  unfinishedWork: ["Paint it"],
  unresolvedQuestions: [],
  unknownOutcomes: [
    { operationRef: "call-7", description: "The glue never answered" },
  ],
  artifactRefs: [{ reference: "frame.svg", availability: "available" }],
  attachmentRefs: [],
  nextSafeStep: "Ask which colour",
};

// A repeated list enters the text where a marker string stood in the value.
const lists: string[] = [];
const list = (item: unknown, count: number) =>
  `@list${lists.push(`[~L«${JSON.stringify(item)}»${count}~]`) - 1}`;
const text = (value: unknown): string =>
  JSON.stringify(value).replace(
    /"@list(\d+)"/gu,
    (_, index: string) => lists[Number(index)]!,
  );
const with_ = (changes: Record<string, unknown>) =>
  text({ ...content, ...changes });
const without = (name: string) =>
  text(Object.fromEntries(Object.entries(content).filter(([k]) => k !== name)));

const item = { description: "Cut", evidenceRefs: [] };
const unknown = { operationRef: "call-1", description: "No answer" };
const reference = { reference: "a.txt", availability: "unavailable" };

const contents: string[] = [
  text(content),
  "null",
  "[]",
  '"goal"',
  "5",
  "{}",
  ...Object.keys(content).flatMap((name) => [
    without(name),
    with_({ [name]: null }),
    with_({ [name]: 7 }),
    with_({ [name]: {} }),
  ]),
  with_({ extra: 1 }),
  `{"__proto__":1,${text(content).slice(1)}`,
  `{"constructor":1,${text(content).slice(1)}`,
  `{"goal":"first",${text(content).slice(1)}`,
  `${text(content).slice(0, -1)},"goal":"last"}`,
  `${text(content).slice(0, -1)},"goal":5}`,
  // Trimming: the set of String.prototype.trim, and what it keeps.
  with_({ goal: "\t\n\v\f\r \u00a0\u1680\u2000\u200a\u2028\u2029x" }),
  with_({ goal: "x\u202f\u205f\u3000\ufeff" }),
  with_({ goal: "\u0085x\u200b\u180e" }),
  with_({ goal: "   " }),
  with_({ goal: "" }),
  with_({ activeConstraints: ["  spaced  "], nextSafeStep: " go " }),
  // Lengths are code points after trimming.
  with_({ goal: R("a", 4096) }),
  with_({ goal: R("a", 4097) }),
  with_({ goal: `  ${R("a", 4096)}  ` }),
  with_({ goal: R("😀", 4096) }),
  with_({ goal: R("😀", 4097) }),
  with_({ goal: R("é", 4096) }),
  with_({ activeConstraints: [""] }),
  with_({ activeConstraints: [R("a", 4097)] }),
  with_({ activeConstraints: list("x", 64) }),
  with_({ activeConstraints: list("x", 65) }),
  with_({ unresolvedQuestions: list("x", 65) }),
  with_({ completedWork: list(item, 64) }),
  with_({ completedWork: list(item, 65) }),
  with_({ completedWork: [item] }),
  with_({ completedWork: [{ ...item, extra: 1 }] }),
  with_({ completedWork: [{ description: "x" }] }),
  with_({ completedWork: [{ evidenceRefs: [] }] }),
  with_({ completedWork: ["x"] }),
  with_({ completedWork: [{ ...item, evidenceRefs: list("r", 32) }] }),
  with_({ completedWork: [{ ...item, evidenceRefs: list("r", 33) }] }),
  with_({ completedWork: [{ ...item, evidenceRefs: [" r "] }] }),
  with_({ completedWork: [{ ...item, evidenceRefs: [" "] }] }),
  with_({ completedWork: [{ ...item, evidenceRefs: [R("r", 512)] }] }),
  with_({ completedWork: [{ ...item, evidenceRefs: [R("r", 513)] }] }),
  with_({ unknownOutcomes: list(unknown, 64) }),
  with_({ unknownOutcomes: list(unknown, 65) }),
  with_({ unknownOutcomes: [{ ...unknown, operationRef: R("c", 160) }] }),
  with_({ unknownOutcomes: [{ ...unknown, operationRef: R("c", 161) }] }),
  with_({ unknownOutcomes: [{ ...unknown, operationRef: " " }] }),
  with_({ unknownOutcomes: [{ operationRef: "c" }] }),
  with_({ unknownOutcomes: [{ ...unknown, extra: true }] }),
  with_({ artifactRefs: list(reference, 64) }),
  with_({ artifactRefs: list(reference, 65) }),
  with_({ attachmentRefs: list(reference, 32) }),
  with_({ attachmentRefs: list(reference, 33) }),
  with_({ artifactRefs: [{ ...reference, reference: R("p", 1024) }] }),
  with_({ artifactRefs: [{ ...reference, reference: R("p", 1025) }] }),
  with_({ artifactRefs: [{ ...reference, availability: "lost" }] }),
  with_({ artifactRefs: [{ ...reference, availability: " available" }] }),
  with_({ artifactRefs: [{ reference: "a" }] }),
  with_({ artifactRefs: [{ ...reference, extra: null }] }),
  // What the byte budget counts.
  with_({
    goal: 'q " \\ \b \f \n \r \t \u0001 \u001f \u007f \u2028 </&> é 😀 x',
  }),
  with_({ goal: "lone \ud800 \udfff x" }),
  with_({ extra: [1e21, 1e-7, -0, 123456789012345678, 0.1] }),
];

const sized = [
  text(content),
  with_({ goal: 'q " \\ \n \u0001 \u2028 é 😀 \ud800 x' }),
  with_({ goal: "  padded  " }),
];
function budgets(candidate: string): number[] {
  const bytes = Buffer.byteLength(JSON.stringify(read(candidate)));
  return [bytes, bytes - 1];
}

const binding = {
  ownerId: "owner-1",
  taskId: "task-1",
  hostThreadId: "thread-1",
  sessionId: "session-1",
  providerProfileId: "profile-1",
  modelId: "model-1",
  mode: "standard",
};
const envelope = {
  schemaVersion: 1,
  checkpointId: "checkpoint-1",
  operationId: "operation-1",
  providerOperationId: "provider-1",
  binding,
  epoch: 2,
  source: "retained_agent",
  sourceBoundary: "boundary-1",
  sourceCursor: "cursor-1",
  parentCheckpointId: null,
  provider: {
    profileId: "profile-1",
    modelId: "model-1",
    mode: "standard",
  },
  createdAt: 1_790_000_000_000,
  validation: "validated",
  content,
};
const summarizer = {
  providerOperationId: "provider-1",
  sourceBoundary: "boundary-1",
  sourceCursor: "cursor-1",
  engine: "current_chatgpt",
  provider: "chatgpt-web",
  observedModel: null,
  observedEffort: " high ",
};
const luna = {
  ...summarizer,
  engine: "codex_luna",
  provider: "codex",
  observedModel: "luna",
  observedEffort: "low",
};
const second = { ...envelope, schemaVersion: 2, summarizer };

const omit = (value: Record<string, unknown>, name: string) =>
  Object.fromEntries(Object.entries(value).filter(([k]) => k !== name));
const envelopeWith = (changes: Record<string, unknown>) =>
  text({ ...envelope, ...changes });

const envelopes: string[] = [
  text(envelope),
  text(second),
  text({ ...second, summarizer: luna }),
  "null",
  "[]",
  "{}",
  ...Object.keys(envelope).flatMap((name) => [
    text(omit(envelope, name)),
    envelopeWith({ [name]: null }),
    envelopeWith({ [name]: true }),
  ]),
  envelopeWith({ extra: 1 }),
  envelopeWith({ summarizer }),
  text(omit(second, "summarizer")),
  text({ ...second, schemaVersion: 1 }),
  envelopeWith({ schemaVersion: 3 }),
  envelopeWith({ schemaVersion: "1" }),
  `{"schemaVersion":1.0,${text(omit(envelope, "schemaVersion")).slice(1)}`,
  envelopeWith({ epoch: 0 }),
  envelopeWith({ epoch: -1 }),
  envelopeWith({ epoch: 1.5 }),
  envelopeWith({ epoch: "2" }),
  envelopeWith({ epoch: Number.MAX_SAFE_INTEGER }),
  text(envelope).replace('"epoch":2', '"epoch":9007199254740992'),
  text(envelope).replace('"epoch":2', '"epoch":2e0'),
  ...[
    "-1",
    "-0",
    "-0.0",
    "0",
    "1.5e-7",
    "0.000001",
    "1e21",
    "123456789012345678",
    "1e400",
    "-1e400",
    "1e-400",
    "5e-324",
  ].map((spelling) => text(envelope).replace("1790000000000", () => spelling)),
  envelopeWith({ parentCheckpointId: "checkpoint-0" }),
  envelopeWith({ parentCheckpointId: "" }),
  ...[
    "checkpointId",
    "operationId",
    "providerOperationId",
    "sourceBoundary",
    "parentCheckpointId",
  ].flatMap((name) =>
    [R("i", 160), R("i", 161), R("😀", 160), R("😀", 161), "", " "].map(
      (value) => envelopeWith({ [name]: value }),
    ),
  ),
  envelopeWith({ sourceCursor: R("c", 512) }),
  envelopeWith({ sourceCursor: R("c", 513) }),
  envelopeWith({ source: "canonical_history" }),
  envelopeWith({ source: "other" }),
  envelopeWith({ validation: "pending" }),
  ...Object.keys(binding).flatMap((name) => [
    envelopeWith({ binding: omit(binding, name) }),
    envelopeWith({ binding: { ...binding, [name]: "" } }),
    envelopeWith({ binding: { ...binding, [name]: R("😀", 161) } }),
  ]),
  envelopeWith({ binding: { ...binding, extra: 1 } }),
  envelopeWith({ binding: { ...binding, providerProfileId: "other" } }),
  envelopeWith({ binding: { ...binding, modelId: "other" } }),
  envelopeWith({ binding: { ...binding, mode: "other" } }),
  envelopeWith({ binding: { ...binding, ownerId: "other" } }),
  envelopeWith({ provider: { ...envelope.provider, profileId: "other" } }),
  envelopeWith({ provider: { ...envelope.provider, modelId: "other" } }),
  envelopeWith({ provider: { ...envelope.provider, mode: "other" } }),
  envelopeWith({ provider: { ...envelope.provider, extra: 1 } }),
  envelopeWith({ provider: omit(envelope.provider, "mode") }),
  envelopeWith({ content: { ...content, goal: "" } }),
  envelopeWith({ content: { ...content, goal: "  padded  " } }),
  ...[
    { providerOperationId: "other" },
    { sourceBoundary: "other" },
    { sourceCursor: "other" },
    { sourceCursor: R("c", 513) },
    { providerOperationId: "" },
    { engine: "other" },
    { provider: "codex" },
    { observedModel: "  " },
    { observedModel: " m " },
    { observedModel: R("m", 161) },
    { observedEffort: null },
    { observedEffort: 1 },
    { extra: 1 },
  ].map((changes) =>
    text({ ...second, summarizer: { ...summarizer, ...changes } }),
  ),
  ...[
    { observedModel: null },
    { observedEffort: null },
    { provider: "chatgpt-web" },
  ].map((changes) => text({ ...second, summarizer: { ...luna, ...changes } })),
  ...Object.keys(summarizer).map((name) =>
    text({ ...second, summarizer: omit(summarizer, name) }),
  ),
  // Which refusal comes first.
  envelopeWith({
    content: { ...content, goal: "" },
    provider: { ...envelope.provider, mode: "other" },
  }),
  text({
    ...second,
    provider: { ...envelope.provider, mode: "other" },
    summarizer: { ...summarizer, sourceCursor: "other" },
  }),
];

const attached = [summarizer, luna, { ...summarizer, sourceCursor: "x" }, null]
  .flatMap((candidate) =>
    [envelope, second].map((base) => ({
      envelope: text(base),
      summarizer: JSON.stringify(candidate),
    })),
  )
  .concat([
    {
      envelope: envelopeWith({
        provider: { ...envelope.provider, mode: "other" },
      }),
      summarizer: JSON.stringify(summarizer),
    },
  ]);

const phases = Object.keys({
  active: true,
  quiescing: true,
  checkpoint_requested: true,
  validated: true,
  durably_stored: true,
  handoff_offered: true,
  host_context_confirmed: true,
  old_epoch_retired: true,
  blocked: true,
  outcome_unknown: true,
} satisfies Record<ContextPhase, true>) as ContextPhase[];
const sessions: ContextSession[] = phases.flatMap((phase) =>
  [
    null,
    {
      operationId: "operation-1",
      source: "canonical_history" as const,
      sourceBoundary: "boundary-1",
      sourceEpoch: 1,
      summaryDispatch: "observed" as const,
      checkpointId: null,
      hostContextRef: null,
    },
  ].map((operation) => ({
    binding,
    epoch: 4,
    phase,
    operation,
    lastCheckpointId: null,
    lastCompletedOperationId: null,
    lastCompletedRequest: null,
    blockedCode: null,
  })),
);
const metadata = {
  checkpointId: "checkpoint-9",
  providerOperationId: "provider-9",
  parentCheckpointId: "checkpoint-8",
  sourceCursor: "cursor-9",
  createdAt: 17.5,
};

const work = (description: string, ...evidenceRefs: string[]) => ({
  description,
  evidenceRefs,
});
const refs = (from: number, count: number) =>
  Array.from({ length: count }, (_, index) => `receipt-${from + index}`);
const many = <T>(count: number, make: (index: number) => T): T[] =>
  Array.from({ length: count }, (_, index) => make(index));
const bare: CheckpointContent = {
  ...content,
  completedWork: [],
  unknownOutcomes: [],
  artifactRefs: [] as CheckpointContent["artifactRefs"],
};
const nothing: AuthoritativeContextFacts = {
  receipts: [],
  carriedWork: [],
  unresolved: [],
};

type Reconcile = Readonly<{
  content: CheckpointContent;
  facts: AuthoritativeContextFacts;
  maximum?: number;
}>;
const reconciles: Reconcile[] = [
  { content: bare, facts: nothing },
  {
    content: {
      ...bare,
      completedWork: [
        work("no receipts cited"),
        work("one of two proven", "receipt-1", "receipt-404"),
        work("nothing proven", "receipt-404"),
        work("proven twice", "receipt-2", "receipt-2"),
      ],
      unresolvedQuestions: ["Which wheel?"],
    },
    facts: {
      ...nothing,
      receipts: ["receipt-1", "receipt-2", "receipt-3"],
      carriedWork: [
        work("already cited", "receipt-1", "receipt-3"),
        work("still carried", "receipt-3"),
        work("carried without receipts"),
      ],
      unresolved: [
        { operationRef: "call-new", description: "never answered" },
        { operationRef: "call-new", description: "listed twice" },
      ],
    },
  },
  {
    content: {
      ...bare,
      unknownOutcomes: [{ operationRef: "call-1", description: "asked" }],
    },
    facts: {
      ...nothing,
      unresolved: [{ operationRef: "call-1", description: "proven" }],
    },
  },
  // Claims against the list and text bounds.
  ...[
    [0, 1],
    [61, 3],
    [61, 4],
    [63, 1],
    [63, 3],
    [64, 1],
    [64, 2],
    [64, 0],
    [1, 64],
  ].map(([asked, claimed]) => ({
    content: {
      ...bare,
      unresolvedQuestions: many(asked!, (index) => `question ${index}`),
      completedWork: many(Math.min(claimed!, 64), (index) =>
        work(`claim ${index}`, "gone"),
      ),
    },
    facts: nothing,
  })),
  ...[4096 - 31, 4096 - 30].map((length) => ({
    content: {
      ...bare,
      completedWork: [work("d".repeat(length), "gone")],
    },
    facts: nothing,
  })),
  {
    content: {
      ...bare,
      unresolvedQuestions: many(63, (index) => `question ${index}`),
      completedWork: [
        work("a".repeat(2100), "gone"),
        work("b".repeat(2100), "gone"),
      ],
    },
    facts: nothing,
  },
  {
    content: {
      ...bare,
      unresolvedQuestions: [
        ...many(63, (index) => `question ${index}`),
        "q".repeat(4090),
      ],
      completedWork: [work("claim", "gone")],
    },
    facts: nothing,
  },
  // Carried work: kept one by one, then folded to keep its receipts.
  {
    content: bare,
    facts: { ...nothing, carriedWork: many(64, (i) => work(`w${i}`, `r${i}`)) },
  },
  {
    content: bare,
    facts: { ...nothing, carriedWork: many(70, (i) => work(`w${i}`, `r${i}`)) },
  },
  {
    content: {
      ...bare,
      completedWork: many(63, (i) => work(`done ${i}`)),
    },
    facts: {
      ...nothing,
      carriedWork: [
        work("first", ...refs(0, 30)),
        work("shared", ...refs(28, 2)),
        work("overflows", ...refs(30, 5)),
      ],
    },
  },
  {
    content: {
      ...bare,
      completedWork: many(62, (i) => work(`done ${i}`)),
    },
    facts: {
      ...nothing,
      carriedWork: [
        work("too many refs", ...refs(0, 40)),
        work("twice in one", "x", "x"),
        work("seen before", ...refs(0, 3)),
        work("last", "y"),
      ],
    },
  },
  {
    content: {
      ...bare,
      completedWork: many(63, (i) => work(`done ${i}`)),
    },
    facts: {
      ...nothing,
      // The fold bound falls inside an astral character.
      carriedWork: [
        work("z".repeat(966) + "😀".repeat(20), "r1"),
        work("tail", "r2"),
      ],
    },
  },
  {
    content: {
      ...bare,
      completedWork: many(63, (i) => work(`done ${i}`)),
    },
    facts: {
      ...nothing,
      carriedWork: [work("z".repeat(968) + "  ", "r1"), work("tail", "r2")],
    },
  },
  {
    content: {
      ...bare,
      completedWork: many(64, (i) => work(`done ${i}`)),
    },
    facts: { ...nothing, carriedWork: [work("no room", "r1")] },
  },
  {
    content: bare,
    facts: { ...nothing, carriedWork: [work("too cited", ...refs(0, 33))] },
  },
  {
    content: bare,
    facts: {
      ...nothing,
      unresolved: many(65, (i) => ({
        operationRef: `call-${i}`,
        description: "none",
      })),
    },
  },
];

function reconcileRows() {
  const carried: AuthoritativeContextFacts = {
    ...nothing,
    carriedWork: many(4, (i) => work(`older ${i}`, `r${i}`)),
  };
  const size = (value: unknown) => Buffer.byteLength(JSON.stringify(value));
  const full = model.reconcileCheckpointContent(bare, carried, 1 << 20);
  const empty = model.reconcileCheckpointContent(bare, nothing, 1 << 20);
  if (!full.ok || !empty.ok) throw new Error("rows");
  // The byte budget takes carried work, oldest first, and nothing else.
  const squeezed: Reconcile[] = [
    size(full.value),
    size(full.value) - 1,
    size(empty.value),
    size(empty.value) - 1,
    0,
  ].map((maximum) => ({ content: bare, facts: carried, maximum }));
  return [...reconciles, ...squeezed].map((row) => {
    const maximum = row.maximum ?? 256 * 1_024;
    return {
      content: JSON.stringify(row.content),
      facts: JSON.stringify(row.facts),
      maximum,
      verdict: verdict(
        model.reconcileCheckpointContent(row.content, row.facts, maximum),
      ),
    };
  });
}

function rows() {
  return {
    inputs: [{ content: JSON.stringify(content), metadata }],
    contents: [
      ...contents.map((candidate) => ({ candidate, maximum: 256 * 1_024 })),
      ...sized.flatMap((candidate) =>
        budgets(candidate).map((maximum) => ({ candidate, maximum })),
      ),
      ...[0, -1].map((maximum) => ({ candidate: text(content), maximum })),
    ].map((row) => ({
      ...row,
      verdict: verdict(
        model.validateCheckpointContent(read(row.candidate), row.maximum),
      ),
    })),
    envelopes: [
      ...envelopes.map((candidate) => ({ candidate, maximum: 256 * 1_024 })),
      ...budgets(text(content)).map((maximum) => ({
        candidate: text(envelope),
        maximum,
      })),
      // The budget is measured on the trimmed content.
      {
        candidate: envelopeWith({ content: { ...content, goal: "  g  " } }),
        maximum: Buffer.byteLength(JSON.stringify({ ...content, goal: "g" })),
      },
      { candidate: text(envelope), maximum: 0 },
      { candidate: "{}", maximum: 0 },
    ].map((row) => ({
      ...row,
      verdict: verdict(
        model.validateCheckpointEnvelope(read(row.candidate), row.maximum),
      ),
    })),
    attached: attached.map((row) => ({
      ...row,
      verdict: verdict(
        model.attachCheckpointSummarizer(
          read(row.envelope) as CheckpointEnvelopeV1,
          read(row.summarizer),
          256 * 1_024,
        ),
      ),
    })),
    created: sessions.map((session) => {
      try {
        return {
          session,
          verdict: written(
            model.createCheckpointEnvelope(session, content as never, metadata),
          ),
        };
      } catch (error) {
        return { session, verdict: { code: (error as Error).message } };
      }
    }),
    reconciled: reconcileRows(),
  };
}

function lines(document: Record<string, unknown[]>): string {
  const sections = Object.entries(document).map(
    ([name, value]) =>
      `${JSON.stringify(name)}: [\n${value.map((row) => JSON.stringify(row)).join(",\n")}\n]`,
  );
  return `{\n${sections.join(",\n")}\n}\n`;
}

describe("checkpoint rows", () => {
  it("cover every exported function and refusal code", async () => {
    expect(Object.keys(model).sort()).toEqual(
      [
        "CheckpointSummarizerSchema",
        "attachCheckpointSummarizer",
        "createCheckpointEnvelope",
        "reconcileCheckpointContent",
        "validateCheckpointContent",
        "validateCheckpointEnvelope",
      ].sort(),
    );
    const document = rows();
    const refused = new Set(
      Object.values(document)
        .flat()
        .flatMap((row) =>
          "verdict" in row && "code" in row.verdict ? [row.verdict.code] : [],
        ),
    );
    expect([...refused].sort()).toEqual(
      [...codes, "CHECKPOINT_SESSION_NOT_REQUESTED"].sort(),
    );
    await expect(lines(document)).toMatchFileSnapshot(
      "../fixtures/context-checkpoint-rows.json",
    );
  });
});
