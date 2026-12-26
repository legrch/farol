import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import { TREE_DIGEST_VERSION, treeDigest } from "./artifact-digest.mjs";
import { INNER_COMPONENTS, OUTER_COMPONENT } from "./signing-policy.mjs";

// The bytes of an app before, during and after its signatures.

export const sha256 = (bytes) =>
  createHash("sha256").update(bytes).digest("hex");
export const measureBytes = (bytes) => ({
  kind: "file",
  size: bytes.length,
  sha256: sha256(bytes),
});
export const measureFile = async (file) =>
  measureBytes(await fs.readFile(file));
export const measureTree = async (directory) => ({
  kind: "tree",
  version: TREE_DIGEST_VERSION,
  sha256: await treeDigest(directory),
});
export const measure = async (target) =>
  (await fs.lstat(target)).isDirectory()
    ? measureTree(target)
    : measureFile(target);
export const copyApp = (from, to) =>
  fs.cp(from, to, {
    recursive: true,
    verbatimSymlinks: true,
    preserveTimestamps: true,
  });

/**
 * One reading of an app: its digest and what the digest was taken of. The bytes
 * of the files in `keep` stay, so that nobody has to read them a second time.
 */
export async function snapshotTree(app, keep = []) {
  const entries = new Map();
  const bytes = new Map();
  const name = (target) => path.relative(app, target);
  const digest = await treeDigest(app, {
    realpath: fs.realpath,
    readdir: fs.readdir,
    lstat: async (target) => {
      const stat = await fs.lstat(target);
      if (target !== app)
        entries.set(name(target), {
          kind: stat.isDirectory()
            ? "directory"
            : stat.isFile()
              ? "file"
              : "symlink",
          mode: stat.mode & 0o7777,
          content: null,
          size: 0,
        });
      return stat;
    },
    readlink: async (target) => {
      const link = await fs.readlink(target);
      entries.get(name(target)).content = link;
      return link;
    },
    readFile: async (target) => {
      const read = await fs.readFile(target);
      const entry = entries.get(name(target));
      entry.content = sha256(read);
      entry.size = read.length;
      if (keep.includes(name(target))) bytes.set(name(target), read);
      return read;
    },
  });
  return { digest, entries, bytes };
}

const PROGRAM_HEADS = ["cffaedfe", "cefaedfe", "cafebabe", "cafebabf"];

/** Every program in the app has to be in the policy, and the policy in the app. */
export async function assertInventory(app) {
  const found = [];
  async function visit(directory) {
    for (const entry of await fs.readdir(directory, { withFileTypes: true })) {
      const target = path.join(directory, entry.name);
      if (entry.isDirectory()) await visit(target);
      else if (entry.isFile()) {
        const handle = await fs.open(target, "r");
        const head = Buffer.alloc(4);
        await handle.read(head, 0, 4, 0);
        await handle.close();
        if (PROGRAM_HEADS.includes(head.toString("hex")))
          found.push(path.relative(app, target));
      }
    }
  }
  await visit(app);
  const listed = [...INNER_COMPONENTS, OUTER_COMPONENT].map(
    (component) => component.executable,
  );
  const unlisted = found.filter((name) => !listed.includes(name));
  const missing = listed.filter((name) => !found.includes(name));
  if (unlisted.length > 0)
    throw new Error(`SIGNING_PROGRAM_UNLISTED:${unlisted.join(",")}`);
  if (missing.length > 0)
    throw new Error(`SIGNING_PROGRAM_MISSING:${missing.join(",")}`);
}

/** Where codesign puts the seal of a bundle, or null for a single file. */
export function sealOf(component) {
  if (component !== OUTER_COMPONENT && component.path === component.executable)
    return null;
  const directory = path.dirname(component.executable);
  return path.join(
    // Contents/MacOS/X in an app, Versions/A/X in a framework.
    path.basename(directory) === "MacOS" ? path.dirname(directory) : directory,
    "_CodeSignature/CodeResources",
  );
}

/**
 * The app is the raw one, except for `changes`: file name to the digest of the
 * only other content that it may have. Returns the digest of this reading.
 */
export async function assertOnlyChanged(app, raw, changes) {
  const expected = new Map(raw);
  for (const [name, digest] of changes) {
    const entry = raw.get(name);
    expected.set(name, { ...entry, content: digest });
    if (entry === undefined) expected.set(path.dirname(name), undefined);
  }
  const { digest, entries } = await snapshotTree(app);
  for (const name of new Set([...expected.keys(), ...entries.keys()])) {
    const wanted = expected.get(name);
    const actual = entries.get(name);
    const added = expected.has(name) && raw.get(name) === undefined;
    if (
      actual === undefined ||
      !expected.has(name) ||
      (added
        ? wanted === undefined
          ? actual.kind !== "directory"
          : actual.kind !== "file" || actual.content !== wanted.content
        : actual.kind !== wanted.kind ||
          actual.mode !== wanted.mode ||
          actual.content !== wanted.content)
    )
      throw new Error(`SIGNING_CHANGED_ANOTHER_FILE:${name}`);
  }
  return digest;
}
