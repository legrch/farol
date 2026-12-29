import fs from "node:fs";
import os from "node:os";
import path from "node:path";

// Keep the extra component short for Darwin's 103-byte socket paths. A run that
// is killed leaves its folder: nothing here removes a folder it did not make.
export function scratch(parent) {
  const root = fs.mkdtempSync(path.join(parent, "fvt-"));
  const { dev, ino } = fs.lstatSync(root);
  return {
    root,
    finish() {
      const now = fs.lstatSync(root, { throwIfNoEntry: false });
      if (now?.dev !== dev || now.ino !== ino)
        throw new Error(`Test scratch was replaced: ${root}`);
      const left = fs
        .readdirSync(root)
        .filter((name) => name.startsWith("farol-"));
      fs.rmSync(root, { recursive: true, force: true });
      if (left.length)
        throw new Error(`Test scratch left in ${root}: ${left.join(", ")}`);
    },
  };
}

export default function setup(project) {
  const parent = fs.realpathSync(os.tmpdir());
  const run = scratch(parent);
  const previous = project.config.env;
  // The profile admission tests require a direct child of the physical
  // system temp directory. They own those specific fixtures in afterEach.
  project.config.env = {
    ...previous,
    TMPDIR: run.root,
    FAROL_TEST_NATIVE_TEMP: parent,
  };
  // Vitest calls this after its workers have ended.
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
