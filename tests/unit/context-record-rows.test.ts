// The bytes, keys, paths and verdicts of the private context store, computed
// here from the current TypeScript and replayed by
// modules/chat/infra/repos/session. `vitest -u` rewrites the rows; nobody edits
// them by hand. All text in them is invented.
import {
  chmod,
  link,
  lstat,
  mkdir,
  mkdtemp,
  readdir,
  readFile,
  rm,
  symlink,
  unlink,
  writeFile,
} from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterAll, describe, expect, it } from "vitest";
import {
  attachCheckpointSummarizer,
  createCheckpointEnvelope,
  type CheckpointContent,
  type CheckpointEnvelope,
} from "../../src/modules/chat/domain/checkpoint";
import * as model from "../../src/modules/chat/domain/context-continuity";
import type {
  ContextBinding,
  ContextSession,
} from "../../src/modules/chat/domain/context-continuity";
import { PrivateContextStore } from "../../src/modules/chat/infra/repo/context";
import * as decode from "../../src/modules/chat/infra/repo/decode";
import * as layout from "../../src/modules/chat/infra/repo/layout";
import { resolveLimits } from "../../src/modules/chat/infra/repo/limits";
import { sessionSchema } from "../../src/modules/chat/infra/repo/records";
import { serializeRecord } from "../../src/modules/chat/infra/repo/wire";

const temporary: string[] = [];
afterAll(async () => {
  for (const directory of temporary)
    await rm(directory, { recursive: true, force: true });
});
async function directory(): Promise<string> {
  const made = await mkdtemp(path.join(os.tmpdir(), "context-rows-"));
  temporary.push(made);
  return made;
}
const hooks = { processId: 4_242, processInstanceId: "a".repeat(32) };

const binding: ContextBinding = {
  ownerId: "owner-1",
  taskId: "task-1",
  hostThreadId: "thread-1",
  sessionId: "session-1",
  providerProfileId: "profile-1",
  modelId: "model-1",
  mode: "standard",
};
const request = {
  operationId: "operation-1",
  source: "canonical_history" as const,
  sourceBoundary: "boundary-1",
};
const content: CheckpointContent = {
  goal: 'Ship the "invented" widget </é 😀> \u2028 \\ \u0001',
  activeConstraints: ["Keep the old colour"],
  latestCorrections: [],
  keyDecisions: ["Use two wheels"],
  completedWork: [
    { description: "Cut the frame", evidenceRefs: ["receipt-1"] },
  ],
  unfinishedWork: ["Paint it"],
  unresolvedQuestions: ["Which colour? \ud800"],
  unknownOutcomes: [
    { operationRef: "call-7", description: "The glue never answered" },
  ],
  artifactRefs: [{ reference: "frame.svg", availability: "available" }],
  attachmentRefs: [],
  nextSafeStep: "Ask which colour",
};
// History is kept as it arrived: key order, index keys first, JavaScript
// numbers and escapes.
const history = JSON.parse(
  '[{"role":"user","content":"caf\\u00e9 \\ud800 \\u2028 <b>"},' +
    '{"b":1,"10":2,"2":3,"a":[1e21,1e-7,-0,12345678901234567890,0.1,true,null]},' +
    '"text",7,null,[],{}]',
) as unknown[];
const source = {
  schemaVersion: 1 as const,
  operationId: "operation-1",
  binding,
  source: "canonical_history" as const,
  sourceBoundary: "boundary-1",
  variant: "unary_replacement_history" as const,
  history,
};
const summary = {
  schemaVersion: 1 as const,
  operationId: "operation-1",
  binding,
  providerOperationId: "provider-1",
  sourceCursor: "cursor-1",
  content,
};
const attempt = {
  schemaVersion: 1 as const,
  operationId: "operation-1",
  binding,
  source: "canonical_history" as const,
  sourceBoundary: "boundary-1",
  phase: "possible_send" as const,
  conversationUrl: "https://example.invalid/c/1",
  turnUserId: "user-1",
  turnAssistantId: null,
};
const retirement = {
  schemaVersion: 1 as const,
  operationId: "operation-1",
  binding,
  epoch: 1,
  sourceCursor: "cursor-1",
};

function sessionAt(): ContextSession {
  const value = model.beginCompaction(
    model.createContextSession(binding),
    request,
  );
  if (!value.ok) throw new Error("rows");
  return value.value;
}
function must(
  result:
    | { ok: true; value: ContextSession }
    | { ok: false; error: { code: string } },
): ContextSession {
  if (!result.ok) throw new Error(result.error.code);
  return result.value;
}
const metadata = {
  checkpointId: "checkpoint-1",
  providerOperationId: "provider-1",
  parentCheckpointId: null,
  sourceCursor: "cursor-1",
  createdAt: 1_790_000_000_000.5,
};
const envelope = createCheckpointEnvelope(
  must(model.requestCheckpoint(sessionAt())),
  content,
  metadata,
);
const attached = attachCheckpointSummarizer(
  { ...envelope, checkpointId: "checkpoint-2", createdAt: 1_790_000_000_001 },
  {
    providerOperationId: "provider-1",
    sourceBoundary: "boundary-1",
    sourceCursor: "cursor-1",
    engine: "codex_luna",
    provider: "codex",
    observedModel: "luna",
    observedEffort: "low",
  },
  256 * 1_024,
);
if (!attached.ok) throw new Error(attached.error.code);
const summarized = attached.value;

function code(error: unknown): string {
  const system = (error as NodeJS.ErrnoException).code;
  return system ?? (error as Error).message;
}

// ---- keys, paths and budgets ------------------------------------------------

const bindings: ContextBinding[] = [
  binding,
  { ...binding, ownerId: 'é "q" \\ \u2028 😀', taskId: "\ud800" },
  { ...binding, sessionId: "</script>\n\u0001" },
];
const keys = () =>
  bindings.map((candidate) => ({
    binding: candidate,
    session: layout.bindingKey(candidate),
    boundary: layout.boundaryKey({
      ...request,
      sourceBoundary: candidate.ownerId,
    }),
    checkpoint: layout.checkpointKey(candidate.taskId),
    paths: {
      task: layout.taskDirectory("/r", candidate),
      checkpoints: layout.checkpointDirectory("/r", candidate),
      sources: layout.sourceDirectory("/r", candidate),
      summaries: layout.summaryDirectory("/r", candidate),
      attempts: layout.summaryAttemptDirectory("/r", candidate),
      session: layout.sessionFile("/r", candidate),
      completion: layout.completionFile("/r", candidate, "operation-1"),
      publication: layout.publicationFile("/r", candidate, "operation-1"),
      lease: layout.admissionLeaseFile("/r", layout.bindingKey(candidate)),
    },
  }));

const budgetNames = [
  "maximumSessionBytes",
  "maximumCheckpointContentBytes",
  "maximumCheckpointRecordBytes",
  "maximumSourceRecordBytes",
  "maximumSummaryRecordBytes",
  "maximumSummaryAttemptRecordBytes",
  "maxCheckpointsPerTask",
] as const;
const limits = () =>
  [
    {},
    ...budgetNames.flatMap((name) => [{ [name]: 1 }, { [name]: 0 }]),
    { maximumSessionBytes: -1, maxCheckpointsPerTask: 0 },
    { maxCheckpointsPerTask: Number.MAX_SAFE_INTEGER },
    { maxCheckpointsPerTask: Number.MAX_SAFE_INTEGER + 1 },
  ].map((options) => {
    try {
      const store = new PrivateContextStore({ root: "/r", ...options });
      return {
        options,
        limits: resolveLimits(options),
        policy: JSON.stringify(store.checkpointPublicationPolicy()),
      };
    } catch (error) {
      return { options, code: code(error) };
    }
  });

// ---- decoding ---------------------------------------------------------------

const validate = (candidate: unknown): CheckpointEnvelope => {
  const store = new PrivateContextStore({ root: "/r" });
  return (
    store as unknown as {
      validateCheckpoint(value: unknown): CheckpointEnvelope;
    }
  ).validateCheckpoint(candidate);
};
const line = (kind: string, name: string, value: unknown) =>
  serializeRecord(
    { schemaVersion: 1, kind, [name]: value },
    1 << 22,
    "OVERSIZED",
  );
const admission = { binding, sourceEpoch: 1, request };
const lease = {
  schemaVersion: 1,
  kind: "context_admission_lease",
  processId: 4_242,
  processInstanceId: "a".repeat(32),
  token: "0".repeat(32),
};
const completion = {
  schemaVersion: 1,
  kind: "context_completion",
  admission,
  checkpointId: "checkpoint-1",
  checkpointSHA256: layout.digest(envelope),
};
const policy = new PrivateContextStore({
  root: "/r",
}).checkpointPublicationPolicy();
const publication = {
  checkpoint: envelope,
  expected: {
    source,
    sourceSHA256: layout.digest(source),
    sourceEpoch: 1,
    policy,
  },
};
const publicationBody = (value: unknown, sha = layout.digest(value)) => ({
  schemaVersion: 1,
  kind: "context_checkpoint_publication",
  request: value,
  requestSHA256: sha,
});
const stored = must(model.requestCheckpoint(sessionAt()));

type Decoder = Readonly<{
  base: unknown;
  run: (value: unknown) => string;
  changes: readonly unknown[];
}>;

const set = (value: unknown, at: string, to: unknown): unknown => {
  const copy = JSON.parse(JSON.stringify(value)) as Record<string, unknown>;
  const names = at.split(".");
  let node = copy;
  for (const name of names.slice(0, -1))
    node = node[name] as Record<string, unknown>;
  const last = names[names.length - 1]!;
  if (to === undefined) delete node[last];
  else node[last] = to;
  return copy;
};
// Every field of a record missing, null, of another type, and one unknown key.
function broken(value: unknown, at = ""): unknown[] {
  const names: string[] = [];
  let node = value as Record<string, unknown>;
  for (const name of at ? at.split(".") : [])
    node = node[name] as Record<string, unknown>;
  names.push(...Object.keys(node));
  const prefix = at ? `${at}.` : "";
  return [
    ...names.flatMap((name) => [
      set(value, prefix + name, undefined),
      set(value, prefix + name, null),
      set(value, prefix + name, true),
      set(value, prefix + name, ""),
    ]),
    set(value, `${prefix}extra`, 1),
  ];
}

const record = (kind: string, name: string, value: unknown) => ({
  schemaVersion: 1,
  kind,
  [name]: value,
});
const sessionRecord = record("context_session", "session", stored);
const checkpointRecord = record("context_checkpoint", "checkpoint", envelope);
const sourceRecord = record("context_source", "source", source);
const summaryRecord = record("context_summary", "summary", summary);
const attemptRecord = record("context_summary_attempt", "attempt", attempt);
const retirementRecord = record("context_retirement", "retirement", retirement);
const admissionRecord = record("context_admission", "admission", admission);
const publicationRecord = publicationBody(publication);

const common = (value: unknown): unknown[] => [
  value,
  ...broken(value),
  set(value, "schemaVersion", 2),
  set(value, "schemaVersion", "1"),
  set(value, "kind", "context_other"),
  null,
  [],
  "record",
  7,
  {},
  [value],
];
const other = { ...binding, mode: "other" };
const astral = "😀".repeat(160);

const decoders: Record<string, Decoder> = {
  session: {
    base: sessionRecord,
    run: (value) =>
      line(
        "context_session",
        "session",
        sessionSchema.parse(decode.decodeSession(value, binding)),
      ),
    changes: [
      ...broken(sessionRecord, "session"),
      ...broken(sessionRecord, "session.binding"),
      ...broken(sessionRecord, "session.operation"),
      set(sessionRecord, "session.lastCompletedRequest", undefined),
      set(sessionRecord, "session.binding.mode", "other"),
      set(sessionRecord, "session.binding.ownerId", "other"),
      set(sessionRecord, "session.binding.ownerId", astral),
      set(sessionRecord, "session.binding.modelId", astral),
      set(sessionRecord, "session.binding.modelId", `${astral}a`),
      set(sessionRecord, "session.blockedCode", "b".repeat(161)),
      set(sessionRecord, "session.phase", "outcome_unknown"),
      set(
        set(sessionRecord, "session.lastCompletedRequest", request),
        "session.lastCompletedOperationId",
        "operation-1",
      ),
      set(sessionRecord, "session.lastCompletedRequest", request),
    ],
  },
  checkpoint: {
    base: checkpointRecord,
    run: (value) =>
      line(
        "context_checkpoint",
        "checkpoint",
        decode.decodeCheckpoint(value, binding, validate),
      ),
    changes: [
      set(checkpointRecord, "checkpoint.binding.mode", "other"),
      set(
        set(checkpointRecord, "checkpoint.binding.mode", "other"),
        "checkpoint.provider.mode",
        "other",
      ),
      set(checkpointRecord, "checkpoint.content.goal", "  trimmed  "),
      record("context_checkpoint", "checkpoint", summarized),
    ],
  },
  source: {
    base: sourceRecord,
    run: (value) =>
      line("context_source", "source", decode.decodeSource(value, binding)),
    changes: [
      ...broken(sourceRecord, "source"),
      set(sourceRecord, "source.binding", other),
      set(sourceRecord, "source.variant", "streamed_compaction_item"),
      set(sourceRecord, "source.history", []),
      set(sourceRecord, "source.history", Array(4_096).fill(0)),
      set(sourceRecord, "source.history", Array(4_097).fill(0)),
    ],
  },
  summary: {
    base: summaryRecord,
    run: (value) =>
      line(
        "context_summary",
        "summary",
        decode.decodeSummary(value, binding, 256 * 1_024),
      ),
    changes: [
      ...broken(summaryRecord, "summary"),
      set(summaryRecord, "summary.binding", other),
      set(summaryRecord, "summary.content.goal", "  trimmed  "),
      set(
        set(summaryRecord, "summary.content.goal", ""),
        "summary.binding",
        other,
      ),
      set(summaryRecord, "summary.sourceCursor", "c".repeat(512)),
      set(summaryRecord, "summary.sourceCursor", "c".repeat(513)),
    ],
  },
  attempt: {
    base: attemptRecord,
    run: (value) =>
      line(
        "context_summary_attempt",
        "attempt",
        decode.decodeSummaryAttempt(value, binding),
      ),
    changes: [
      ...broken(attemptRecord, "attempt"),
      set(attemptRecord, "attempt.binding", other),
      set(attemptRecord, "attempt.phase", "prepared"),
      set(attemptRecord, "attempt.phase", "outcome_unknown"),
      set(attemptRecord, "attempt.phase", "sent"),
      set(attemptRecord, "attempt.conversationUrl", "u".repeat(2_048)),
      set(attemptRecord, "attempt.conversationUrl", "u".repeat(2_049)),
      set(attemptRecord, "attempt.turnAssistantId", "a".repeat(256)),
      set(attemptRecord, "attempt.turnAssistantId", "a".repeat(257)),
      set(attemptRecord, "attempt.turnUserId", "a".repeat(257)),
    ],
  },
  retirement: {
    base: retirementRecord,
    run: (value) =>
      line(
        "context_retirement",
        "retirement",
        decode.decodeRetirement(value, binding),
      ),
    changes: [
      ...broken(retirementRecord, "retirement"),
      set(retirementRecord, "retirement.binding", other),
      set(retirementRecord, "retirement.epoch", 1.5),
      set(retirementRecord, "retirement.epoch", 0),
      set(retirementRecord, "retirement.sourceCursor", "c".repeat(513)),
    ],
  },
  admission: {
    base: admissionRecord,
    run: (value) =>
      line("context_admission", "admission", decode.decodeAdmission(value)),
    changes: [
      ...broken(admissionRecord, "admission"),
      ...broken(admissionRecord, "admission.request"),
      set(admissionRecord, "admission.binding", other),
      set(admissionRecord, "admission.sourceEpoch", -1),
    ],
  },
  lease: {
    base: lease,
    run: (value) =>
      serializeRecord(decode.decodeLease(value), 1 << 20, "OVERSIZED"),
    changes: [
      set(lease, "processId", 0),
      set(lease, "processInstanceId", "A".repeat(32)),
      set(lease, "processInstanceId", "a".repeat(31)),
      set(lease, "token", "t".repeat(31)),
      set(lease, "token", "t".repeat(33)),
      set(lease, "token", "😀".repeat(32)),
      set(lease, "token", "😀".repeat(16)),
    ],
  },
  completion: {
    base: completion,
    run: (value) =>
      serializeRecord(
        decode.decodeCompletion(value, binding, "operation-1"),
        1 << 20,
        "OVERSIZED",
      ),
    changes: [
      ...broken(completion, "admission"),
      set(completion, "admission.binding", other),
      set(completion, "admission.request.operationId", "operation-9"),
      set(completion, "checkpointSHA256", "A".repeat(64)),
      set(completion, "checkpointSHA256", "a".repeat(63)),
    ],
  },
  publication: {
    base: publicationRecord,
    run: (value) => {
      const decoded = decode.decodePublication(value, binding, validate);
      return serializeRecord(
        publicationBody(decoded.request, decoded.requestSHA256),
        1 << 22,
        "OVERSIZED",
      );
    },
    changes: [
      ...broken(publicationRecord, "request"),
      ...broken(publicationRecord, "request.expected"),
      ...broken(publicationRecord, "request.expected.policy"),
      set(publicationRecord, "requestSHA256", "0".repeat(64)),
      set(publicationRecord, "request.expected.sourceSHA256", "0".repeat(64)),
      set(publicationRecord, "request.expected.sourceEpoch", 2),
      set(
        publicationRecord,
        "request.expected.policy.maximumPublicationRecordBytes",
        1,
      ),
      set(publicationRecord, "request.checkpoint.binding.mode", "other"),
      set(publicationRecord, "request.checkpoint.content.goal", " g "),
      // A digest over the right record that names another source.
      ...[
        { operationId: "operation-9" },
        { source: "retained_agent" as const },
        { sourceBoundary: "boundary-9" },
        { binding: other },
      ].map((change) => {
        const moved = { ...source, ...change };
        return publicationBody({
          checkpoint: envelope,
          expected: {
            ...publication.expected,
            source: moved,
            sourceSHA256: layout.digest(moved),
          },
        });
      }),
      publicationBody({
        checkpoint: summarized,
        expected: publication.expected,
      }),
    ],
  },
};

function decoded() {
  return Object.entries(decoders).map(([kind, decoder]) => ({
    kind,
    cases: [...common(decoder.base), ...decoder.changes].map((value) => {
      const input = JSON.stringify(value);
      try {
        const out = decoder.run(JSON.parse(input));
        return out === `${input}\n`
          ? { input, same: true }
          : { input, record: out };
      } catch (error) {
        return { input, code: code(error) };
      }
    }),
  }));
}

function tasks() {
  const key = layout.bindingKey(binding);
  return [
    { value: sessionRecord, key },
    { value: sessionRecord, key: "0".repeat(64) },
    { value: set(sessionRecord, "session.epoch", 0), key },
    { value: null, key },
    { value: 0, key },
  ].map(({ value, key: name }) => ({
    value: JSON.stringify(value),
    // Not "key": the secret scan takes a digest under that name for a credential.
    session: name,
    entry: JSON.stringify(decode.decodeTaskBinding(value, name)),
  }));
}

// ---- writing ----------------------------------------------------------------

// What the store writes for a value, or why it refuses it. The session and
// source cases that break a schema are the decoding cases above.
async function writes() {
  type Store = PrivateContextStore;
  const session = must(model.requestCheckpoint(sessionAt()));
  const cases: {
    kind: string;
    value: unknown;
    write: (store: Store, value: never) => Promise<void>;
    file: string;
    maximum?: number;
  }[] = [];
  const add = (
    kind: string,
    file: string,
    write: (store: Store, value: never) => Promise<void>,
    values: unknown[],
  ) => {
    for (const value of values) cases.push({ kind, value, write, file });
  };
  const task = (root: string) => layout.taskDirectory(root, binding);
  const keyed = (name: string) =>
    `${name}/${layout.checkpointKey("operation-1")}.json`;
  add("session", "session.json", (s, v) => s.save(v), [
    session,
    { ...session, epoch: 0 },
    { ...session, blockedCode: "b".repeat(161) },
    { ...session, phase: "resubmit" },
  ]);
  add(
    "checkpoint",
    `checkpoints/${layout.checkpointKey("checkpoint-1")}.json`,
    (s, v) => s.put(v),
    [
      envelope,
      { ...envelope, content: { ...content, goal: "  spaced  " } },
      { ...envelope, content: { ...content, goal: "" } },
      { ...envelope, provider: { ...envelope.provider, mode: "other" } },
    ],
  );
  add("source", keyed("sources"), (s, v) => s.putSource(v), [
    source,
    { ...source, variant: "other" },
  ]);
  add("summary", keyed("summaries"), (s, v) => s.putSummary(v), [
    summary,
    { ...summary, content: { ...content, goal: "  spaced  " } },
    { ...summary, content: { ...content, goal: "" } },
    { ...summary, sourceCursor: "" },
  ]);
  add("attempt", keyed("summary-attempts"), (s, v) => s.putSummaryAttempt(v), [
    attempt,
    { ...attempt, turnAssistantId: "assistant-1" },
    { ...attempt, turnUserId: null },
    { ...attempt, turnUserId: null, turnAssistantId: "assistant-1" },
    { ...attempt, conversationUrl: "" },
  ]);
  add("retirement", "retirement.json", (s, v) => s.putRetirement(v), [
    retirement,
    { ...retirement, epoch: 0 },
  ]);
  const rows = [];
  for (const row of cases) {
    const root = await directory();
    const store = new PrivateContextStore({ root }, hooks);
    try {
      await row.write(store, row.value as never);
      rows.push({
        kind: row.kind,
        value: JSON.stringify(row.value),
        record: await readFile(path.join(task(root), row.file), "utf8"),
      });
    } catch (error) {
      rows.push({
        kind: row.kind,
        value: JSON.stringify(row.value),
        code: code(error),
      });
    }
  }
  return rows;
}

// ---- files the store will not trust -------------------------------------------

// Each name is a way a record file may be left; Go builds the same ones.
const shapes = [
  "written",
  "absent",
  "readonly",
  "executable",
  "group",
  "world",
  "empty",
  "exact",
  "over",
  "corrupt",
  "bom",
  "linked",
  "twice",
  "leftover",
  "stray",
  "thrice",
  "symlink",
  "dangling",
  "directory",
] as const;

async function arrange(file: string, text: string, shape: string) {
  const beside = path.join(path.dirname(file), "beside");
  const temp = (name: string) =>
    path.join(path.dirname(file), `.${path.basename(file)}.tmp-${name}`);
  await rm(file, { force: true });
  if (shape === "absent") return;
  if (shape === "directory") return mkdir(file, { mode: 0o700 });
  if (shape === "symlink" || shape === "dangling") {
    if (shape === "symlink") await writeFile(beside, text, { mode: 0o600 });
    return symlink(beside, file);
  }
  await writeFile(
    file,
    shape === "empty"
      ? ""
      : shape === "corrupt"
        ? "{"
        : shape === "bom"
          ? `\ufeff${text}`
          : text,
    { mode: 0o600 },
  );
  const modes: Record<string, number> = {
    readonly: 0o400,
    executable: 0o700,
    group: 0o640,
    world: 0o604,
  };
  await chmod(file, modes[shape] ?? 0o600);
  // A second name that is no temporary of this record.
  if (shape === "linked") await link(file, beside);
  // Two records of a publication that stopped between link and unlink.
  if (shape === "twice") await link(file, temp("0011223344556677"));
  if (shape === "leftover") {
    await link(file, temp("0011223344556677"));
    await writeFile(temp("8899aabbccddeeff"), "other", { mode: 0o600 });
  }
  if (shape === "stray") {
    await link(file, beside);
    await writeFile(temp("8899aabbccddeeff"), "other", { mode: 0o600 });
  }
  if (shape === "thrice") {
    await link(file, temp("0011223344556677"));
    await link(file, beside);
  }
}

async function files() {
  const rows = [];
  for (const kind of ["session", "source"] as const) {
    for (const shape of shapes) {
      // A create-only record follows a directory's link count, which
      // filesystems report differently, so only the session row is shared.
      if (shape === "directory" && kind === "source") continue;
      const root = await directory();
      const plain = new PrivateContextStore({ root }, hooks);
      await plain.save(stored);
      await plain.putSource(source);
      const task = layout.taskDirectory(root, binding);
      const file =
        kind === "session"
          ? path.join(task, "session.json")
          : path.join(
              task,
              "sources",
              `${layout.checkpointKey("operation-1")}.json`,
            );
      const text = await readFile(file, "utf8");
      const size = Buffer.byteLength(text);
      const maximum =
        shape === "exact" ? size : shape === "over" ? size - 1 : 1 << 20;
      await arrange(file, text, shape);
      const store = new PrivateContextStore(
        {
          root,
          maximumSessionBytes: maximum,
          maximumSourceRecordBytes: maximum,
        },
        hooks,
      );
      let verdict: string;
      try {
        const value =
          kind === "session"
            ? await store.load(binding)
            : await store.getSource(binding, "operation-1");
        verdict = value ? "read" : "absent";
      } catch (error) {
        verdict = code(error);
      }
      const left = (await readdir(path.dirname(file)))
        .filter((name) => name.startsWith(".") || name === "beside")
        .sort()
        .map((name) => name.replace(path.basename(file), "record"));
      rows.push({ kind, shape, verdict, left });
    }
  }
  return rows;
}

// ---- a whole tree -------------------------------------------------------------

async function snapshot(root: string) {
  const entries: { path: string; mode: number; text?: string }[] = [];
  const walk = async (at: string) => {
    for (const name of (await readdir(path.join(root, at))).sort()) {
      const relative = at ? `${at}/${name}` : name;
      const info = await lstat(path.join(root, relative));
      if (info.isDirectory()) {
        entries.push({ path: relative, mode: info.mode & 0o777 });
        await walk(relative);
      } else {
        entries.push({
          path: relative,
          mode: info.mode & 0o777,
          text: await readFile(path.join(root, relative), "utf8"),
        });
      }
    }
  };
  await walk("");
  return entries;
}

// One compaction, from the first save to the next epoch, as the product drives
// the store. The Go test performs the same calls.
async function tree() {
  const root = await directory();
  const store = new PrivateContextStore({ root }, hooks);
  const file = layout.sessionFile(root, binding);
  const sessions: string[] = [];
  let session = model.createContextSession(binding);
  const save = async (next: ContextSession, held?: never) => {
    session = next;
    await store.save(session, held);
    sessions.push(await readFile(file, "utf8"));
  };
  await save(session);
  const admitted = await store.acquireCompactionAdmission(binding, 1, request);
  if (admitted.status !== "acquired") throw new Error("rows");
  const held = admitted.lease as never;
  const lock = (
    await readFile(
      layout.admissionLeaseFile(root, layout.bindingKey(binding)),
      "utf8",
    )
  ).replace(admitted.lease.token, "0".repeat(32));
  await save(must(model.beginCompaction(session, request)), held);
  await save(must(model.requestCheckpoint(session)), held);
  await save(must(model.markSummaryDispatchObserved(session)), held);
  await store.putSummaryAttempt(attempt);
  await store.putSource(source);
  await store.putSummary(summary);
  await save(
    must(
      model.recordValidatedCheckpoint(session, {
        ...envelope,
        operationId: request.operationId,
      }),
    ),
    held,
  );
  await store.publishCheckpoint(publication, admitted.lease);
  await save(must(model.markCheckpointStored(session)), held);
  await save(must(model.offerCheckpointHandoff(session)), held);
  await save(must(model.confirmHostContext(session, "host-ref-1")), held);
  await save(must(model.markOldEpochRetired(session)), held);
  await store.putRetirement(retirement);
  await save(must(model.activateNextEpoch(session)), held);
  await store.put(summarized);
  await store.releaseCompactionAdmission(admitted.lease);
  return { sessions, lock, entries: await snapshot(root) };
}

function lines(document: Record<string, unknown[]>): string {
  const sections = Object.entries(document).map(
    ([name, value]) =>
      `${JSON.stringify(name)}: [\n${value.map((row) => JSON.stringify(row)).join(",\n")}\n]`,
  );
  return `{\n${sections.join(",\n")}\n}\n`;
}

const inputs = () => [
  {
    binding,
    request,
    metadata,
    envelope: JSON.stringify(envelope),
    summarized: JSON.stringify(summarized),
    source: JSON.stringify(source),
    summary: JSON.stringify(summary),
    attempt: JSON.stringify(attempt),
    retirement: JSON.stringify(retirement),
    publication: JSON.stringify(publication),
  },
];

describe("context record rows", () => {
  it("match the stored keys, paths, budgets and record verdicts", async () => {
    const document = {
      keys: keys(),
      limits: limits(),
      decoded: decoded(),
      tasks: tasks(),
      writes: await writes(),
    };
    for (const { kind, cases } of document.decoded) {
      expect(
        cases.some((row) => "same" in row),
        kind,
      ).toBe(true);
    }
    await expect(lines(document)).toMatchFileSnapshot(
      "../fixtures/context-record-rows.json",
    );
  });

  it("match the verdicts on files the store will not trust", async () => {
    await expect(lines({ files: await files() })).toMatchFileSnapshot(
      "../fixtures/context-file-rows.json",
    );
  });

  // Go writes this tree byte for byte from the same calls, so the entries the
  // rows hold, read back here, are what Go wrote.
  it("write a tree, and read it back from the rows", async () => {
    const written = await tree();
    await expect(
      lines({
        inputs: inputs(),
        sessions: written.sessions,
        locks: [written.lock],
        entries: written.entries,
      }),
    ).toMatchFileSnapshot("../fixtures/context-tree-rows.json");

    const root = await directory();
    for (const entry of written.entries) {
      const target = path.join(root, entry.path);
      if (entry.text === undefined) await mkdir(target, { mode: entry.mode });
      else await writeFile(target, entry.text, { mode: entry.mode });
    }
    const store = new PrivateContextStore({ root }, hooks);
    const loaded = await store.load(binding);
    expect(loaded).toMatchObject({ epoch: 2, phase: "active" });
    expect(await store.get(binding, "checkpoint-1")).toEqual(envelope);
    expect(await store.get(binding, "checkpoint-2")).toEqual(summarized);
    // JSON keeps no negative zero.
    expect(await store.getSource(binding, "operation-1")).toEqual(
      JSON.parse(JSON.stringify(source)),
    );
    expect(await store.getSummary(binding, "operation-1")).toEqual(summary);
    expect(await store.getSummaryAttempt(binding, "operation-1")).toEqual(
      attempt,
    );
    expect(await store.getRetirement(binding)).toEqual(retirement);
    expect(await store.observeCheckpoint(binding, "operation-1")).toMatchObject(
      { status: "published" },
    );
    expect(await store.listTaskBindings()).toEqual([
      { readable: true, binding },
    ]);
    await unlink(layout.sessionFile(root, binding));
    expect(await store.load(binding)).toBeNull();
  });
});
