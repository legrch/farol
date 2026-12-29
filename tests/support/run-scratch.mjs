import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { writeOwner } from "../../tooling/owned-scratch.mjs";
import {
  observeProcesses,
  ownerFinished,
  readOwner,
} from "../../tooling/output-retention.mjs";

// Keep the extra component short for Darwin's 103-byte socket paths. A
// dedicated namespace avoids inspecting any product or native fixture root.
export async function reap(parent, observe = observeProcesses) {
  let observation;
  for (const entry of fs.readdirSync(parent, { withFileTypes: true })) {
    if (!entry.isDirectory() || !/^fvt-[a-zA-Z0-9]{6}$/u.test(entry.name))
      continue;
    const directory = path.join(parent, entry.name);
    const info = fs.lstatSync(directory, { throwIfNoEntry: false });
    if (
      !info?.isDirectory() ||
      info.uid !== process.getuid() ||
      info.mode & 0o077
    )
      continue;
    const owner = await readOwner(directory);
    if (!owner || owner === "invalid" || owner.pid <= 0 || !owner.start)
      continue;
    if (observation === undefined) observation = observe();
    if (observation && !ownerFinished(owner, directory, observation))
      fs.rmSync(directory, { recursive: true, force: true });
  }
}

export async function scratch(parent) {
  await reap(parent);
  const root = fs.mkdtempSync(path.join(parent, "fvt-"));
  // Vitest can exit directly on SIGINT/SIGTERM, bypassing global teardown.
  const remove = () => fs.rmSync(root, { recursive: true, force: true });
  process.once("exit", remove);
  await writeOwner(root);
  return {
    root,
    finish() {
      const left = fs
        .readdirSync(root)
        .filter((name) => name.startsWith("farol-"));
      remove();
      process.off("exit", remove);
      if (left.length)
        throw new Error(`Test scratch left in ${root}: ${left.join(", ")}`);
    },
  };
}

export default async function setup(project) {
  const parent = fs.realpathSync(os.tmpdir());
  const run = await scratch(parent);
  const previous = project.config.env;
  // The profile admission tests require a direct child of the physical
  // system temp directory. They own those specific fixtures in afterEach.
  project.config.env = {
    ...previous,
    TMPDIR: run.root,
    FAROL_TEST_NATIVE_TEMP: parent,
  };
  return () => {
    project.config.env = previous;
    try {
      run.finish();
    } catch (error) {
      // Vitest can log teardown errors during close without failing the CLI.
      process.exitCode = 1;
      throw error;
    }
  };
}
