// The boot tests behind `-ingress-native`: real descriptors, pipes, sockets and
// stores over disposable profiles. A plain `go test` skips them, so the core
// gate runs their two packages again with the flag.
import { spawnSync } from "node:child_process";
import { pathToFileURL } from "node:url";
import { goCounts } from "./test-scopes.mjs";

export const ingressNativePackages = Object.freeze([
  "github.com/legrch/farol/boot",
  "github.com/legrch/farol/boot/container",
]);

// Whole packages, so that no name filter can miss a new gated test. No `-race`:
// it stretches these journeys past their real deadlines, and the ordinary run
// already races both packages. `-p=1` keeps the two from sharing the machine.
export const ingressNativeArgs = Object.freeze([
  "test",
  "-json",
  "-count=1",
  "-p=1",
  "./boot",
  "./boot/container",
  "-ingress-native",
]);

const events = (output) =>
  output
    .split("\n")
    .filter(Boolean)
    .map((line) => JSON.parse(line));

/**
 * The counts of a passing run. Other tests of the two packages pass without the
 * flag, so a zero exit does not show that the gated ones ran: each names the
 * flag when it skips, and no test may do that here.
 */
export function ingressNativeCounts(output) {
  const counts = goCounts(output, ingressNativePackages);
  if (counts.failed || !counts.reportedSuccess)
    throw Error("INGRESS_NATIVE_FAILED");
  const run = events(output);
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
  const run = spawnSync("go", ingressNativeArgs, {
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
