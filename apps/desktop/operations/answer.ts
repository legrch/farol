import { mappedOperationOutcome } from "../renderer/operation-outcomes";

// What the desktop hands the log owner of an action's answer: only the fields
// the owner's rules read, and in them only closed words. It decides nothing.
// Messages, bodies, names and any other text stay in this process.

/** Words the owner compares that are not codes of the vocabulary. */
const compared = new Set([
  "ENOENT",
  "EACCES",
  "EPERM",
  "ECONNREFUSED",
  "ECONNRESET",
  "EPIPE",
  "ETIMEDOUT",
  "AbortError",
  "ABORT_ERR",
  "chatgpt.deep-test-result",
  "completed",
  "confirmed",
  "exited",
  "failed_before_submit",
  "not_authenticated",
  "outcome_unknown",
  "requested",
  "running",
  "send_requested",
  "submitted",
  "terminal",
  "unverified",
]);
const uuid =
  /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/u;
/** Stands for every value that is no closed word: nothing maps it. */
const other = "?";

export function closedWord(value: unknown): string {
  return typeof value === "string" &&
    (value === "" ||
      compared.has(value) ||
      mappedOperationOutcome(value) !== undefined)
    ? value
    : other;
}

type Fields = Record<string, unknown>;
const object = (value: unknown): value is Fields =>
  value !== null && typeof value === "object" && !Array.isArray(value);

/** A field read as a code: any value but a closed word is one unknown code. */
const code = (value: unknown) =>
  value === undefined || value === null ? value : closedWord(value);
/** A field read as a state: an object is no state at all, and a number may be
 * an HTTP status. */
const state = (value: unknown) =>
  value === undefined
    ? undefined
    : value === null || typeof value === "object"
      ? null
      : typeof value === "number" && Number.isFinite(value)
        ? value
        : closedWord(value);
/** A process fact: proven true, or not. */
const proven = (value: unknown) =>
  value === undefined ? undefined : value === true;
const number = (value: unknown) =>
  value === undefined
    ? undefined
    : typeof value === "number" && Number.isFinite(value)
      ? value
      : other;

type Read = Readonly<Record<string, (value: unknown) => unknown>>;
/** The named fields of one object, and nothing for any other value. */
function pick(value: unknown, read: Read): Fields | undefined {
  if (!object(value)) return undefined;
  const out: Fields = {};
  for (const [name, field] of Object.entries(read)) {
    const kept = field(value[name]);
    if (kept !== undefined) out[name] = kept;
  }
  return out;
}

const only = (read: Read) => (value: unknown) => pick(value, read);
const name = (value: unknown) => (value === "AbortError" ? value : undefined);

const errorFields: Read = { code, kind: state, state, outcome: state, name };
const answerFields: Read = {
  reason: code,
  code,
  // Its presence counts, whatever it holds.
  error: (value) =>
    value === undefined || value === null
      ? value
      : typeof value === "string"
        ? closedWord(value)
        : (pick(value, errorFields) ?? {}),
  evidence: only({
    code,
    state,
    outcome: state,
    phase: state,
    kind: state,
    operationId: (value) =>
      typeof value === "string" && uuid.test(value) ? value : undefined,
  }),
  data: only({
    code,
    status: state,
    state,
    phase: state,
    outcome: state,
    error: only({ code }),
    failure: only({ code }),
    rootState: state,
    supervisorState: state,
    groupCleanup: state,
    descendantCleanup: state,
    rootWaited: proven,
    outputDrained: proven,
    exitCode: number,
    exitSignal: number,
  }),
  failure: only({ code }),
  connectorSetup: only({ code, state }),
  connectorAttempt: only({ outcome: state }),
  name,
  status: state,
  state,
  phase: state,
  outcome: state,
  kind: state,
  ok: (value) => (typeof value === "boolean" ? value : undefined),
};

/** The fields by which a rejection says how it ended. */
const classifying = [
  "state",
  "status",
  "outcome",
  "kind",
  "code",
  "error",
  "reason",
] as const;

/** The closed view of an answer. A rejection is read by its own properties, and
 * which of them it has is kept. Any other value than an object, null or false
 * says nothing. */
export function closedAnswer(
  value: unknown,
  rejected = false,
): Fields | null | false {
  if (!rejected && (value === null || value === false)) return value;
  if (!object(value)) return {};
  const own: Fields = rejected ? { ...value } : value;
  const out = pick(own, answerFields)!;
  if (rejected)
    for (const field of classifying)
      if (Object.prototype.hasOwnProperty.call(own, field)) out[field] ??= null;
  return out;
}
