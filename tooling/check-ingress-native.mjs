// The tests behind `-ingress-native`: real descriptors, pipes, sockets and
// stores over disposable profiles. A plain `go test` skips them, so the core
// gate runs their packages again with the flag.
import { execFileSync, spawnSync } from "node:child_process";
import { pathToFileURL } from "node:url";
import { goCounts } from "./test-scopes.mjs";

export const ingressNativePackages = Object.freeze([
  "github.com/legrch/farol/apps/engine/boot/container",
  "github.com/legrch/farol/tests/integration/chat",
  "github.com/legrch/farol/tests/integration/computerroot",
  "github.com/legrch/farol/tests/integration/recovery",
  "github.com/legrch/farol/tests/integration/retirement",
  "github.com/legrch/farol/tests/integration/startup",
  "github.com/legrch/farol/tests/integration/task",
]);

// Whole packages, so that no name filter can miss a new gated test. No `-race`:
// it stretches these journeys past their real deadlines, and the ordinary run
// already races them all. `-p=1` keeps two packages from sharing the machine.
export const ingressNativeArgs = Object.freeze([
  "test",
  "-json",
  "-count=1",
  "-p=1",
  ...ingressNativePackages.map((name) =>
    name.replace("github.com/legrch/farol", "."),
  ),
  "-ingress-native",
]);

// The GOFLAGS that shape a build. Every other flag is dropped: -run, -skip,
// -short and their like would leave gated tests out of a green run.
const buildFlags = new Set([
  "buildvcs",
  "mod",
  "modcacherw",
  "modfile",
  "overlay",
  "tags",
  "trimpath",
]);

/**
 * The environment of the run, from the GOFLAGS in effect. The result is never
 * empty, because go then falls back to what `go env -w` stored.
 */
export function ingressNativeEnv(env, goflags) {
  const kept = (goflags.match(/'[^']*'|"[^"]*"|\S+/gu) ?? []).filter((flag) =>
    buildFlags.has(/^["']?--?([^="']+)/u.exec(flag)?.[1]),
  );
  // Go's own default, so that the later flags of the user still win.
  return { ...env, GOFLAGS: ["-buildvcs=auto", ...kept].join(" ") };
}

const events = (output) =>
  output
    .split("\n")
    .filter(Boolean)
    .map((line) => JSON.parse(line));

/**
 * The counts of a passing run. Other tests of these packages pass without the
 * flag, so a zero exit does not show that the gated ones ran: each names the
 * flag when it skips, and no test may do that here.
 */
export function ingressNativeCounts(output) {
  const counts = goCounts(output, ingressNativePackages);
  if (counts.failed || !counts.reportedSuccess)
    throw Error("INGRESS_NATIVE_FAILED");
  const run = events(output);
  for (const name of ingressNativePackages)
    if (
      !run.some(
        (event) =>
          event.Package === name && event.Test && event.Action === "pass",
      )
    )
      throw Error("INGRESS_NATIVE_NOTHING_PASSED:" + name);
  const skipped = new Set(
    run
      .filter((event) => event.Test && event.Action === "skip")
      .map((event) => event.Package + " " + event.Test),
  );
  const gated = run.filter(
    (event) =>
      event.Output?.includes("-ingress-native") &&
      skipped.has(event.Package + " " + event.Test),
  );
  if (gated.length)
    throw Error(
      "INGRESS_NATIVE_SKIPPED:" + gated.map((event) => event.Test).join(","),
    );
  return counts;
}

/** What a red run printed for its failed tests, packages and builds. */
export function ingressNativeFailures(output) {
  const run = events(output);
  const key = (event) => event.Package + " " + (event.Test ?? "");
  const failed = new Set(
    run.filter((event) => event.Action === "fail").map(key),
  );
  return run
    .filter(
      (event) =>
        event.Action === "build-output" ||
        (event.Action === "output" && failed.has(key(event))),
    )
    .map((event) => event.Output)
    .join("");
}

function main() {
  // `go env` also reads the stored settings, which the environment does not show.
  const goflags = execFileSync("go", ["env", "GOFLAGS"], { encoding: "utf8" });
  const run = spawnSync("go", ingressNativeArgs, {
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
      schema: "farol-ingress-native-completion/1",
      ...ingressNativeCounts(run.stdout),
    }) + "\n",
  );
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? "").href) main();
