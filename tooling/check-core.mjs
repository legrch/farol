import { execFileSync } from "node:child_process";
import fs from "node:fs";
import {
  coreTestSteps,
  coreProtocolFiles,
  corePartSteps,
} from "./core-test-plan.mjs";

// Without an argument: the whole gate. `--part=<name>`: one part of it, as a
// pull request job runs it. Nothing else is an argument of this gate.
const args = process.argv.slice(2);
const part = args.length === 1 ? /^--part=(.+)$/u.exec(args[0])?.[1] : null;
if (args.length && !part) throw Error("CORE_ARGUMENT_INVALID");

const nested = fs.existsSync("resources/native/go/go.mod");
const whole = coreTestSteps({ nested, node: process.execPath, go: "go" });
// `-race` as in the run itself, so that both see the same build constraints.
const listPackages = () =>
  execFileSync("go", ["list", "-race", "./..."], {
    encoding: "utf8",
    maxBuffer: 16 * 1024 * 1024,
    stdio: ["ignore", "pipe", "inherit"],
  })
    .split("\n")
    .filter(Boolean);
const steps = part ? corePartSteps(whole, part, listPackages) : whole;
// A part runs every step, a red one included, so that one run shows every red
// step, and fails at the end. The whole gate stops at its first red step.
const failed = [];
for (const step of steps) {
  if (step.message) process.stdout.write(step.message + "\n");
  else {
    const start = Date.now();
    const report = (result) =>
      process.stdout.write(
        `core-step ${step.id} ${result}${Math.round((Date.now() - start) / 1000)}s\n`,
      );
    try {
      execFileSync(step.executable, step.args, {
        cwd: step.cwd ?? process.cwd(),
        stdio: "inherit",
      });
    } catch (error) {
      // A signal means that someone stopped the run: nothing more starts.
      if (!part || error.signal) throw error;
      // A step that never started has printed nothing itself.
      if (typeof error.status !== "number")
        process.stderr.write(error.message + "\n");
      failed.push(step.id);
      report("FAIL ");
      continue;
    }
    if (part) report("");
  }
}
// A red run has no completion line.
if (failed.length) {
  process.stdout.write(`core-steps failed: ${failed.join(", ")}\n`);
  process.exit(1);
}
// This is completion of the unchanged required command chain, not invented
// Go case counts or proof of general descendant/process-tree containment. A
// part has its own schema, so it is never taken for the whole gate.
process.stdout.write(
  JSON.stringify({
    schema: part
      ? "farol-core-part-completion/1"
      : "farol-core-test-completion/1",
    ...(part ? { part } : {}),
    completedSteps: steps.map((step) => step.id),
    nested,
    ...(steps.some((step) => step.id === "protocol")
      ? { protocolFiles: coreProtocolFiles }
      : {}),
  }) + "\n",
);
