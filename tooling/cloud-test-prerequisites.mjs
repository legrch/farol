// Explicit host-resource boundaries for the Cloud SOURCE profile.
// Full native CI and its coverage thresholds remain unchanged.
export const cloudDeferredFiles = Object.freeze(
  [
    ...["go-core-startup.test.ts", "chat-operation-ledger.test.ts"].map(
      (name) => ({
        file: "tests/integration/" + name,
        prerequisite:
          "Darwin native owner, Apple tools or reviewed native compiler",
        mixed: false,
      }),
    ),
    ...["package-platform.test.mjs", "runtime-contract.test.mjs"].map(
      (name) => ({
        file: "tests/integration/" + name,
        prerequisite:
          "Mixed integration suite needs Darwin lease, atomic exchange, APFS or Apple runtime resources",
        mixed: true,
      }),
    ),
    {
      file: "tests/integration/release-archive.test.mjs",
      prerequisite: "Trusted Node at the producer's fixed clean search paths",
      mixed: true,
    },
    {
      file: "tests/unit/unregistered-app-copy.test.mjs",
      prerequisite:
        "macOS /bin/cp -c (APFS clonefile) to copy an app bundle under a non-package name",
      mixed: false,
    },
  ].map((entry) => Object.freeze(entry)),
);

// Keep the portable cases of these mixed files in Cloud. Test names are literal,
// not a failed-test list. New files are included by default.
export const cloudMixedFiles = Object.freeze(
  [
    {
      file: "tests/integration/build-provenance.test.mjs",
      excludedTests: [
        "finds this checkout's compiler and bundled packages byte-identical to the reviewed install",
        "authenticates this checkout's compiler and refuses a redirected one",
      ],
      prerequisite:
        "Exact independently reviewed platform-specific compiler install",
    },
    {
      file: "tests/integration/go-connector-launch.test.ts",
      includedSuite: "Go connector launch TS loader on disposable native files",
      prerequisite:
        "Cloud stands in Linux's /tmp for the connector's fixed macOS /private/tmp",
    },
  ].map((entry) =>
    Object.freeze({
      ...entry,
      ...(entry.excludedTests
        ? { excludedTests: Object.freeze(entry.excludedTests) }
        : {}),
    }),
  ),
);

// Cloud runs these over the Linux stand-in for the macOS lock
// (apps/desktop/lock), which is no evidence about the lock the application ships.
// The native scope therefore keeps running them: a file is in both.
export const nativeLockFiles = Object.freeze([
  "apps/desktop/lock/darwin.test.ts",
  "apps/desktop/lock/linux.test.ts",
  "apps/desktop/lock/open.test.ts",
  "apps/desktop/runtime/lifecycle.test.ts",
  "apps/desktop/host/startup/lease.test.ts",
  "tests/integration/settings-switch.test.ts",
  "tests/integration/startup-promotion-lease-native.test.ts",
  "tests/unit/lock-flags.test.ts",
]);

// core-profile-storage makes the same real filesystem calls on both systems,
// and a Linux pass is no evidence about them on macOS. The native scope
// therefore keeps running it too.
export const nativeHelperFiles = Object.freeze([
  "tests/integration/core-profile-storage.test.ts",
]);

export function cloudSelection(files) {
  const deferred = new Set();
  for (const entry of [...cloudDeferredFiles, ...cloudMixedFiles]) {
    if (!files.includes(entry.file) || deferred.has(entry.file))
      throw Error("CLOUD_PREREQUISITE_DECLARATION_INVALID:" + entry.file);
    if (!entry.prerequisite) throw Error("CLOUD_PREREQUISITE_REASON_MISSING");
    deferred.add(entry.file);
  }
  const excluded = new Set(cloudDeferredFiles.map((entry) => entry.file));
  return {
    selected: files.filter((file) => !excluded.has(file)),
    deferredFiles: cloudDeferredFiles,
    mixedFiles: cloudMixedFiles,
  };
}

const escapePattern = (value) => value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
export function cloudPattern(entry) {
  if (entry.includedSuite)
    return "^" + escapePattern(entry.includedSuite) + " ";
  if (!entry.excludedTests?.length) throw Error("CLOUD_MIXED_SELECTION_EMPTY");
  return (
    "^(?!.*(?:" + entry.excludedTests.map(escapePattern).join("|") + ")).*$"
  );
}
