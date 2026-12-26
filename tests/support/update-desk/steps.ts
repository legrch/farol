// The app's own durable steps: each change it makes under its update folder or
// to the slot, each helper it starts and each request to GitHub. A process is
// killed before the one the machine's kill file names; the Go half does the
// same at its own steps (pkg/trace), where the engine's are those of the launch
// it serves. All write one trace.
import { appendFileSync, readFileSync, unlinkSync } from "node:fs";
import path from "node:path";

import { deskRoot } from "./root";

const seen = new Map<string, number>();

export function step(name: string): void {
  const root = deskRoot(__dirname);
  const count = (seen.get(name) ?? 0) + 1;
  seen.set(name, count);
  // Which launch of this machine the process is, so that a place names one.
  const line = `app${process.env["DESK_RUN"]} ${name} ${count}`;
  appendFileSync(path.join(root, "trace"), `${line}\n`);
  let wanted = "";
  try {
    wanted = readFileSync(path.join(root, "kill"), "utf8").trim();
  } catch {
    return;
  }
  if (wanted !== line) return;
  unlinkSync(path.join(root, "kill"));
  process.kill(process.pid, "SIGKILL");
  // Nothing after the step may happen while the signal arrives.
  Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 10_000);
}

const CHANGES = [
  "cp",
  "mkdir",
  "rename",
  "rm",
  "rmdir",
  "unlink",
  "writeFile",
] as const;

/** Before anything of the desktop runs: its changes to files become steps. */
export function instrument(): void {
  const root = deskRoot(__dirname);
  const profile = path.join(
    root,
    "home/Library/Application Support/io.github.legrch.farol",
  );
  const updates = path.join(profile, "installed-updates");
  const slot = path.join(root, "home/Applications/Farol.app");
  const label = (target: unknown) => {
    if (typeof target !== "string") return null;
    const base = [updates, slot].find(
      (one) => target === one || target.startsWith(one + path.sep),
    );
    // What a copy of the app writes inside itself is one step, not thousands.
    if (
      !base ||
      /\.app\/|\/installed-execution\/(?!\.spent-[0-9a-f]+$)/u.test(target)
    )
      return null;
    return (
      path
        .relative(profile, target)
        .replace(/[0-9a-f]{8}-[0-9a-f-]{27}|[0-9a-f]{12,}/gu, "*")
        // A temporary directory or file ends in six random characters.
        .replace(/-[A-Za-z0-9]{6}(?=\/|$)/gu, "-*")
    );
  };
  const promises = require("node:fs/promises") as Record<
    string,
    (...args: unknown[]) => Promise<unknown>
  >;
  for (const change of CHANGES) {
    const real = promises[change]!;
    promises[change] = (...args: unknown[]) => {
      const where = label(
        change === "rename" || change === "cp" ? args[1] : args[0],
      );
      if (where !== null) step(`${change} ${where}`);
      return real(...args);
    };
  }
  const processes = require("node:child_process") as {
    spawn: (...args: unknown[]) => unknown;
  };
  const spawn = processes.spawn;
  processes.spawn = (...args: unknown[]) => {
    const command = (args[1] as readonly string[] | undefined)?.[0] ?? "";
    if (!command.includes("release")) return spawn(...args);
    step(`spawn ${command}`);
    const child = spawn(...args);
    step(`spawned ${command}`);
    return child;
  };
}
