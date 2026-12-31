// The Shell package under the real Seatbelt, behind build tags that an ordinary
// `go test` does not set. It needs a Mac and disposable folders only, so the Mac
// core gate runs it. The tests that read the owner's installed tools or
// credentials stay with the qualification of a package.
import { execFileSync, spawnSync } from "node:child_process";
import { pathToFileURL } from "node:url";
import {
  ingressNativeEnv,
  ingressNativeFailures,
} from "./check-ingress-native.mjs";

export const shellNativeTests = Object.freeze([
  "TestNativeOwnedLeafDrain",
  "TestNativeRootScopedPinnedSleepCancellation",
  "TestNativeRootScopedSupervisorBash",
]);

export const shellNativeArgs = Object.freeze([
  "test",
  "-json",
  "-count=1",
  "-timeout=10m",
  "-tags=farol_native_root_scoped,farol_native_process",
  `-run=^(${shellNativeTests.join("|")})$`,
  "./apps/engine/modules/computer/infra/clients/process",
]);

/**
 * The names that passed. A tag or a name that no longer matches leaves an empty
 * and green run, and a skipped test is green too, so each has to say it passed.
 * A test passes although a part of it was skipped, so a skipped part fails too.
 */
export function shellNativePassed(output) {
  const events = output
    .split("\n")
    .filter(Boolean)
    .map((line) => JSON.parse(line));
  const named = (action) =>
    events
      .filter((event) => event.Action === action && event.Test)
      .map((event) => event.Test);
  const passed = new Set(named("pass"));
  const missing = shellNativeTests.filter((name) => !passed.has(name));
  if (missing.length)
    throw Error("SHELL_NATIVE_NOT_PASSED:" + missing.join(","));
  const skipped = named("skip");
  if (skipped.length) throw Error("SHELL_NATIVE_SKIPPED:" + skipped.join(","));
  return [...shellNativeTests];
}

function main() {
  // Tags given in GOFLAGS would be replaced by those above in any case.
  const goflags = execFileSync("go", ["env", "GOFLAGS"], { encoding: "utf8" });
  const run = spawnSync("go", shellNativeArgs, {
    env: ingressNativeEnv(process.env, goflags.trim()),
    encoding: "utf8",
    maxBuffer: 256 * 1024 * 1024,
    stdio: ["ignore", "pipe", "inherit"],
  });
  if (run.error) throw run.error;
  if (run.status !== 0) {
    process.stdout.write(ingressNativeFailures(run.stdout));
    process.exitCode = 1;
    return;
  }
  process.stdout.write(
    JSON.stringify({
      schema: "farol-shell-native-completion/1",
      passed: shellNativePassed(run.stdout),
    }) + "\n",
  );
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? "").href) main();
