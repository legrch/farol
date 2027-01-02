import { randomUUID } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import { requireTool } from "./apple-tools.mjs";
import { measureFile } from "./signing-tree.mjs";

// One submission in the life of a package. The record says `submitting` before
// the submission leaves, so a lost answer stays unknown and is never sent again. It
// lies beside the scratch folders of all runs, and names the one with the bytes that
// were sent.
const NOTARY_SCHEMA = "farol.notary-submission/1";
/** The scratch folder of one run, by the process that made it. */
export const SCRATCH = /^run-(\d+)-[0-9a-f-]{36}$/u;
const SUBMISSION_ID = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/u;
// Whatever case the notary answers in, a submission is named in lower case here
// and in the package; Go reads no other (domain/verification/claim.go).
const submissionOf = (id) => (typeof id === "string" ? id.toLowerCase() : "");
const json = (value) => `${JSON.stringify(value, null, 2)}\n`;

/** Writes the whole file and its name to the disk. `first` finds no other. */
export async function writeDurably(file, text, { first = false } = {}) {
  const next = `${file}.${randomUUID()}.next`;
  try {
    const handle = await fs.open(next, "wx", 0o600);
    try {
      await handle.writeFile(text);
      await handle.sync();
    } finally {
      await handle.close();
    }
    // A link, unlike a rename, refuses a name that exists.
    if (first) await fs.link(next, file);
    else await fs.rename(next, file);
  } finally {
    await fs.rm(next, { force: true });
  }
  const directory = await fs.open(path.dirname(file), "r");
  try {
    await directory.sync();
  } finally {
    await directory.close();
  }
}

/** The record of an earlier call, or null. One of another package refuses. */
export async function readSubmission(file, { team, source }) {
  let text;
  try {
    text = await fs.readFile(file, "utf8");
  } catch (error) {
    if (error.code === "ENOENT") return null;
    throw error;
  }
  const record = JSON.parse(text);
  if (
    record.schema !== NOTARY_SCHEMA ||
    record.team !== team ||
    record.sourceArtifactSha256 !== source
  )
    throw new Error("NOTARY_RECORD_OF_ANOTHER_PACKAGE");
  if (!SCRATCH.test(record.scratch ?? ""))
    throw new Error("NOTARY_RECORD_INVALID");
  return record;
}

/** Ends a submission whose package has its name: only this very one. */
export async function forgetSubmission(file, record) {
  if ((await fs.readFile(file, "utf8")) !== json(record))
    throw new Error("NOTARY_RECORD_CHANGED");
  await fs.unlink(file);
}

function parsed(answer) {
  if (answer?.failure || answer?.status !== 0) return {};
  try {
    const value = JSON.parse(answer.stdout);
    return value !== null && typeof value === "object" ? value : {};
  } catch {
    return {};
  }
}

/**
 * `admit` is asked last, when the archive is ready and nothing has left. `claimed`
 * is asked once the record is this run's; if it refuses, that record goes.
 */
export async function submit({
  run,
  file,
  scratch,
  app,
  profile,
  team,
  source,
  tree,
  admit,
  claimed,
}) {
  const archive = path.join(scratch, "notary.zip");
  requireTool(
    run,
    "ditto",
    ["-c", "-k", "--keepParent", app, archive],
    "SIGNING_ARCHIVE_FAILED",
  );
  const record = {
    schema: NOTARY_SCHEMA,
    state: "submitting",
    submissionId: null,
    scratch: path.basename(scratch),
    team,
    sourceArtifactSha256: source,
    signedTreeSha256: tree,
    archiveSha256: (await measureFile(archive)).sha256,
  };
  await admit();
  try {
    await writeDurably(file, json(record), { first: true });
  } catch (error) {
    if (error.code !== "EEXIST") throw error;
    throw new Error("NOTARY_RECORD_EXISTS", { cause: error });
  }
  try {
    await claimed();
  } catch (error) {
    // Nothing was sent. A record that is no longer this one stays.
    await forgetSubmission(file, record).catch(() => undefined);
    throw error;
  }
  const answer = parsed(
    run("notarytool", [
      "submit",
      archive,
      "--keychain-profile",
      profile,
      "--output-format",
      "json",
      "--no-wait",
    ]),
  );
  const id = submissionOf(answer.id);
  if (!SUBMISSION_ID.test(id)) throw new Error("NOTARY_SUBMISSION_UNKNOWN");
  const submitted = { ...record, state: "submitted", submissionId: id };
  await writeDurably(file, json(submitted));
  // Only a wait: whatever it says, `settle` asks again.
  run("notarytool", [
    "wait",
    id,
    "--keychain-profile",
    profile,
    "--timeout",
    "30m",
  ]);
  return submitted;
}

/** Returns when the notary accepted; every other end names the submission. */
export function settle({ run, profile }, { state, submissionId }) {
  if (state !== "submitted" || !SUBMISSION_ID.test(submissionId ?? ""))
    throw new Error("NOTARY_SUBMISSION_UNKNOWN");
  const { id: answered, status } = parsed(
    run("notarytool", [
      "info",
      submissionId,
      "--keychain-profile",
      profile,
      "--output-format",
      "json",
    ]),
  );
  const id = submissionOf(answered);
  if (id === submissionId && status === "Accepted") return;
  if (id === submissionId && status === "In Progress")
    throw new Error(`NOTARY_PENDING:${submissionId}`);
  if (id === submissionId && ["Invalid", "Rejected"].includes(status))
    throw new Error(`NOTARY_REFUSED:${status}:${submissionId}`);
  throw new Error(`NOTARY_STATUS_UNKNOWN:${submissionId}`);
}
