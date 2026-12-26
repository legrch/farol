import fs from "node:fs/promises";
import path from "node:path";
import { requireTool } from "./apple-tools.mjs";
import { measureFile } from "./signing-tree.mjs";

// One submission in the life of a package. The record says `submitting` before
// the submission leaves, so a lost answer stays unknown and is never sent again.
const NOTARY_SCHEMA = "farol.notary-submission/1";
const SUBMISSION_ID = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/iu;
const json = (value) => `${JSON.stringify(value, null, 2)}\n`;

/** Writes the whole file and its name to the disk. `first` finds no other. */
export async function writeDurably(file, text, { first = false } = {}) {
  const next = `${file}.next`;
  const handle = await fs.open(next, "w", 0o600);
  try {
    await handle.writeFile(text);
    await handle.sync();
  } finally {
    await handle.close();
  }
  if (first) {
    // A link, unlike a rename, refuses a name that exists.
    await fs.link(next, file);
    await fs.unlink(next);
  } else await fs.rename(next, file);
  const directory = await fs.open(path.dirname(file), "r");
  try {
    await directory.sync();
  } finally {
    await directory.close();
  }
}

const fileOf = (work) => path.join(work, "notary.json");

/** The record of an earlier call, or null. One of another package refuses. */
export async function readSubmission(work, { team, source }) {
  let text;
  try {
    text = await fs.readFile(fileOf(work), "utf8");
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
  return record;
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

/** `admit` is asked last, when the archive is ready and nothing has left. */
export async function submit({
  run,
  work,
  app,
  profile,
  team,
  source,
  tree,
  admit,
}) {
  const archive = path.join(work, "notary.zip");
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
    team,
    sourceArtifactSha256: source,
    signedTreeSha256: tree,
    archiveSha256: (await measureFile(archive)).sha256,
  };
  await admit();
  try {
    await writeDurably(fileOf(work), json(record), { first: true });
  } catch (error) {
    if (error.code !== "EEXIST") throw error;
    throw new Error("NOTARY_RECORD_EXISTS", { cause: error });
  }
  const { id } = parsed(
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
  if (!SUBMISSION_ID.test(id ?? ""))
    throw new Error("NOTARY_SUBMISSION_UNKNOWN");
  const submitted = { ...record, state: "submitted", submissionId: id };
  await writeDurably(fileOf(work), json(submitted));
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
  const { id, status } = parsed(
    run("notarytool", [
      "info",
      submissionId,
      "--keychain-profile",
      profile,
      "--output-format",
      "json",
    ]),
  );
  if (id === submissionId && status === "Accepted") return;
  if (id === submissionId && status === "In Progress")
    throw new Error(`NOTARY_PENDING:${submissionId}`);
  if (id === submissionId && ["Invalid", "Rejected"].includes(status))
    throw new Error(`NOTARY_REFUSED:${status}:${submissionId}`);
  throw new Error(`NOTARY_STATUS_UNKNOWN:${submissionId}`);
}
