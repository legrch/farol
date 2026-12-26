import { execFile } from "node:child_process";
import { constants } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import { promisify } from "node:util";

import { desktopStatePaths } from "../host/paths";
import { Digest, Journal, Retained } from "./record";

// The app images that nothing needs any more. Every update leaves a bundle in
// its operation directory and every build a private copy of itself in
// installed-execution. Once an update has started and settled, no earlier
// version is kept (AGENTS.md, Disk hygiene): only the installed app and the copy
// the running build works from stay. Records and receipts stay too. Doubt keeps
// the image, and the next start asks again.

const OPERATION = /^[a-f0-9]{32}$/u;
// A bundle renamed for removal. A removal that was killed leaves this name.
const SPENT = ".spent-";
// launch-Farol.app is the image earlier versions relaunched from.
const BUNDLES = [
  "previous.app",
  "failed.app",
  "staged.app",
  "launch-Farol.app",
];
// A journal in any other phase may still be resumed.
const FINISHED = new Set([
  "completed",
  "cancelled",
  "cancel_completed",
  "rolled_back",
  "rollback_completed",
]);
// Records that say an update, a restore or a download is not over.
const UNFINISHED = [
  "installed-updates/restore-pending.json",
  "installed-updates/download-pending.json",
  "installed-updates/package-cleanup-pending.json",
  "farol-state/installed-replacement.pending",
];
// What the connector makes in its root after its profiles folder.
const CONNECTOR_MARKS = ["state", "runtime", "client.lock"];
const CONFIGURATION_FILES = 200;
const CONFIGURATION_BYTES = 1024 * 1024;

export type SpentImages = Readonly<{
  userData: string;
  /** The digest of the running build as its accepted source, or a rejection
   * while that is in doubt. Asked only when something is there to remove. */
  runningDigest(): Promise<string>;
  readRecord(file: string): Promise<unknown>;
  recordAbsent(file: string): Promise<boolean>;
  /** The Codex configuration the running build uses, outside the profile. */
  codexConfig: string;
  /** The physical filesystem: Electron's own shows an app.asar as a folder on
   * another device. */
  files: Pick<typeof fs, "lstat" | "readdir" | "rename">;
  /** What live processes hold open or name, or null when that cannot be told. */
  processPaths(): Promise<readonly string[] | null>;
  removeDirectory(directory: string, force: boolean): Promise<void>;
  /** Runs one removal, or answers false once an update takes over. */
  exclusive(remove: () => Promise<void>): Promise<boolean>;
}>;

type Image = Readonly<{
  parent: string;
  name: string;
  /** What a saved configuration naming this image must contain. */
  token: string;
  dev: number;
  ino: number;
}>;

function missing(error: unknown): boolean {
  return (error as NodeJS.ErrnoException).code === "ENOENT";
}

async function statOrNull(files: SpentImages["files"], file: string) {
  try {
    return await files.lstat(file);
  } catch (error) {
    if (missing(error)) return null;
    throw error;
  }
}

/** Whether no record says that an update, a restore or a download is open. */
async function atRest(input: SpentImages): Promise<boolean> {
  for (const name of UNFINISHED)
    if (!(await input.recordAbsent(path.join(input.userData, name))))
      return false;
  const ready = path.join(input.userData, "installed-updates/ready.json");
  if (await input.recordAbsent(ready)) return true;
  const retained = Retained.parse(await input.readRecord(ready));
  return !retained.operation && !retained.preparation;
}

/** The identity of a directory of this user's own, not of a link. */
async function ownDirectory(
  files: SpentImages["files"],
  directory: string,
  privateMode: boolean,
) {
  const info = await statOrNull(files, directory);
  return info &&
    info.isDirectory() &&
    info.uid === process.geteuid?.() &&
    (info.mode & (privateMode ? 0o077 : 0o022)) === 0
    ? { dev: info.dev, ino: info.ino }
    : null;
}

/** The bundles of one finished operation. */
async function operationImages(
  input: SpentImages,
  directory: string,
  operationId: string,
): Promise<Image[]> {
  if (!(await ownDirectory(input.files, directory, true))) return [];
  const images: Image[] = [];
  for (const bundle of BUNDLES)
    for (const name of [SPENT + bundle, bundle]) {
      const found = await ownDirectory(
        input.files,
        path.join(directory, name),
        false,
      );
      if (found)
        images.push({ parent: directory, name, token: operationId, ...found });
    }
  if (images.length === 0) return [];
  const journal = Journal.parse(
    await input.readRecord(path.join(directory, "journal.json")),
  );
  return journal.operationId === operationId && FINISHED.has(journal.phase)
    ? images
    : [];
}

/** The private copies of every build. */
async function captureImages(
  input: SpentImages,
  captures: string,
): Promise<Image[]> {
  if (!(await ownDirectory(input.files, captures, true))) return [];
  const images: Image[] = [];
  for (const name of await input.files.readdir(captures)) {
    const digest = name.startsWith(SPENT) ? name.slice(SPENT.length) : name;
    if (!Digest.safeParse(digest).success) continue;
    const capture = path.join(captures, name);
    const found = await ownDirectory(input.files, capture, true);
    if (
      found &&
      // A removal that was killed may have taken the bundle already.
      (name !== digest ||
        (await input.files.readdir(capture)).join("/") === "Farol.app")
    )
      images.push({ parent: captures, name, token: digest, ...found });
  }
  return images;
}

/** False for a link that leads nowhere: what lies behind it cannot be told
 * from nothing. */
async function leadsSomewhere(files: SpentImages["files"], entry: string) {
  if (!(await statOrNull(files, entry))?.isSymbolicLink()) return true;
  try {
    await fs.realpath(entry);
    return true;
  } catch {
    return false;
  }
}

/** Every saved configuration file's text, or null when it cannot be told. */
async function savedConfiguration(input: SpentImages): Promise<string | null> {
  const layout = desktopStatePaths({ userData: input.userData });
  // The Go core writes the tunnel profiles under the connector root it is
  // given, <state>/secure-mcp-connector.
  const profiles = path.join(layout.secureMcpConnector, "profiles");
  let files = 0;
  let unread = false;
  const read = async (file: string): Promise<string> => {
    const info = await statOrNull(input.files, file);
    if (!info) return "";
    if (++files > CONFIGURATION_FILES) {
      unread = true;
      return "";
    }
    if (info.isDirectory()) {
      let text = "";
      for (const name of await input.files.readdir(file))
        text += await read(path.join(file, name));
      return text;
    }
    if (!info.isFile() || info.size > CONFIGURATION_BYTES) {
      unread = true;
      return "";
    }
    return (await fs.readFile(file, "utf8")) + "\n";
  };
  try {
    // A folder that should be there and is not says the looking is wrong, not
    // that nothing names an image.
    const settings = path.join(layout.state, "config.json");
    if (
      !(await ownDirectory(input.files, layout.state, false)) ||
      !(await statOrNull(input.files, settings)) ||
      !(await leadsSomewhere(input.files, layout.secureMcpConnector)) ||
      !(await leadsSomewhere(input.files, path.dirname(input.codexConfig)))
    )
      return null;
    if (!(await statOrNull(input.files, profiles)))
      for (const mark of CONNECTOR_MARKS)
        if (
          await statOrNull(
            input.files,
            path.join(layout.secureMcpConnector, mark),
          )
        )
          return null;
    let text = await read(profiles);
    text += await read(settings);
    // Outside the profile, and often a link into the owner's own files.
    const codex = await statOrNull(input.files, input.codexConfig);
    if (codex)
      text += await read(
        codex.isSymbolicLink()
          ? await fs.realpath(input.codexConfig)
          : input.codexConfig,
      );
    return unread ? null : text;
  } catch {
    return null;
  }
}

/** Whether all of a bundle is on one volume. The recursive removal would empty
 * a volume mounted anywhere inside it. */
async function onDevice(
  files: SpentImages["files"],
  entry: string,
  device: number,
): Promise<boolean> {
  const info = await statOrNull(files, entry);
  if (!info) return true;
  if (info.dev !== device) return false;
  if (!info.isDirectory()) return true;
  for (const name of await files.readdir(entry))
    if (!(await onDevice(files, path.join(entry, name), device))) return false;
  return true;
}

async function syncDirectory(directory: string): Promise<void> {
  const handle = await fs.open(
    directory,
    constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW,
  );
  try {
    await handle.sync();
  } finally {
    await handle.close();
  }
}

/** Renames one image for removal and removes it. Nothing is deleted under a name
 * that an update reads, so a removal that stops halfway never leaves part of a
 * bundle there. */
async function removeImage(input: SpentImages, image: Image): Promise<void> {
  const same = async (file: string) => {
    const info = await ownDirectory(input.files, file, false);
    return info?.dev === image.dev && info.ino === image.ino;
  };
  const file = path.join(image.parent, image.name);
  const parent = await ownDirectory(input.files, image.parent, true);
  // Looked at before the rename, so a mounted bundle keeps its name.
  if (
    !parent ||
    !(await same(file)) ||
    !(await onDevice(input.files, file, parent.dev))
  )
    throw new Error("changed or holds another volume");
  if (image.name.startsWith(SPENT)) return input.removeDirectory(file, true);
  const spent = path.join(image.parent, SPENT + image.name);
  if (await statOrNull(input.files, spent))
    throw new Error("an earlier removal is unfinished");
  await input.files.rename(file, spent);
  if (!(await same(spent))) {
    // Another folder took the name in between: it gets its name back.
    await input.files.rename(spent, file);
    throw new Error("changed");
  }
  await syncDirectory(image.parent);
  await input.removeDirectory(spent, true);
}

/**
 * Removes the images nothing can still need, and answers why it kept one, for
 * the log alone. The caller asks only after a start has settled.
 */
export async function releaseSpentImages(
  input: SpentImages,
): Promise<readonly string[]> {
  if (!(await atRest(input))) return [];
  const root = path.join(input.userData, "installed-updates");
  const kept: string[] = [];
  const images: Image[] = [];
  for (const operationId of await input.files.readdir(root)) {
    if (!OPERATION.test(operationId)) continue;
    const directory = path.join(root, operationId);
    try {
      images.push(...(await operationImages(input, directory, operationId)));
    } catch {
      kept.push(`${operationId}: its journal cannot be read`);
    }
  }
  images.push(
    ...(await captureImages(input, path.join(root, "installed-execution"))),
  );
  if (images.length === 0) return kept;
  const running = await input.runningDigest();
  const others = images.filter(({ token }) => token !== running);
  if (others.length === 0) return kept;
  const configuration = await savedConfiguration(input);
  if (configuration === null)
    return [...kept, "the saved configuration cannot be read"];
  const held = await input.processPaths();
  if (!held) return [...kept, "the processes cannot be listed"];
  for (const image of others) {
    // The part below the profile is plain ASCII, whatever the profile's path is.
    const below = path.relative(
      input.userData,
      path.join(image.parent, image.name),
    );
    if (
      configuration.includes(image.token) ||
      held.some((value) => value.includes(below))
    ) {
      kept.push(`${below}: in use`);
      continue;
    }
    try {
      const mine = await input.exclusive(async () => {
        if (!(await atRest(input))) throw new Error("an update has begun");
        await removeImage(input, image);
      });
      if (!mine) return [...kept, "an update has begun"];
    } catch (error) {
      // Whatever remains is found again after the next start.
      kept.push(`${below}: ${(error as Error).message}`);
    }
  }
  return kept;
}

/** Every file a live process of this user holds open, and every command line. */
export async function installedProcessPaths(
  run: (
    file: string,
    args: string[],
    options: { encoding: "utf8"; timeout: number; maxBuffer: number },
  ) => Promise<{ stdout: string }> = promisify(execFile),
): Promise<readonly string[] | null> {
  const options = {
    encoding: "utf8" as const,
    timeout: 60_000,
    maxBuffer: 64 * 1024 * 1024,
  };
  try {
    const [open, commands] = await Promise.all([
      run(
        "/usr/sbin/lsof",
        ["-w", "-n", "-P", "-u", String(process.geteuid!()), "-F", "pn"],
        options,
      ),
      run("/bin/ps", ["-axww", "-o", "command="], options),
    ]);
    const lines = open.stdout.split("\n");
    // A listing without this very process proves nothing.
    if (!lines.includes(`p${process.pid}`)) return null;
    return [
      ...lines
        .filter((line) => line.startsWith("n"))
        .map((line) => line.slice(1)),
      ...commands.stdout.split("\n"),
    ];
  } catch {
    return null;
  }
}
