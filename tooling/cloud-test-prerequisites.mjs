// Explicit host-resource boundaries for the Cloud SOURCE profile.
// Full native CI and its coverage thresholds remain unchanged.
export const cloudDeferredFiles = Object.freeze(
  [
    ...[
      "promotion-apply.test.mjs",
      "core-profile-storage.test.ts",
      "go-core-startup.test.ts",
      "update-archive.test.mjs",
      "update-package-resource-types.test.mjs",
      "native-verification-command.test.ts",
      "readonly-computer-mcp.test.ts",
    ].map((name) => ({
      file: "tests/integration/" + name,
      prerequisite:
        "Darwin native owner, Apple tools or reviewed native compiler",
      mixed: false,
    })),
    ...[
      "replace-installed-preview.test.mjs",
      "sandboxed-workspace-shell.test.ts",
      "installed-update-helper.test.mjs",
      "installed-update-helper-closed.test.mjs",
      "installed-update-helper-readiness.test.mjs",
      "package-platform.test.mjs",
      "runtime-contract.test.mjs",
      "native-mutable-workspace.test.ts",
      "mutable-computer-action.test.ts",
      "mutable-computer-mcp.test.ts",
      "repository-config-access.test.ts",
      "workspace-snapshot.test.ts",
      "workspace-bootstrap-mcp.test.ts",
    ].map((name) => ({
      file: "tests/integration/" + name,
      prerequisite:
        "Mixed integration suite needs Darwin lease, atomic exchange, APFS or Apple runtime resources",
      mixed: true,
    })),
    {
      file: "src/modules/computer/infra/native/snapshot.test.ts",
      prerequisite:
        "Mixed integration suite needs Darwin lease, atomic exchange, APFS or Apple runtime resources",
      mixed: true,
    },
    ...[
      "supervised-update-backup.test.mjs",
      "supervised-update-resources.test.mjs",
    ].map((name) => ({
      file: "tests/integration/" + name,
      prerequisite:
        "Physical ancestor owner chain (UID0/effective UID) and installed resource custody",
      mixed: true,
    })),
    {
      file: "apps/desktop/update/execution.test.ts",
      prerequisite:
        "Physical ancestor owner chain (UID0/effective UID) and installed resource custody",
      mixed: true,
    },
    ...["dev-mcp-proof.test.ts"].map((name) => ({
      file: "tests/integration/" + name,
      prerequisite:
        "Legacy helper fixtures require supported Python3.9; Apple interpreter attestation remains separate",
      mixed: true,
    })),
    {
      file: "src/modules/computer/infra/native/readonly.test.ts",
      prerequisite:
        "Legacy helper fixtures require supported Python3.9; Apple interpreter attestation remains separate",
      mixed: true,
    },
    {
      file: "src/modules/computer/app/service/readonly.test.ts",
      prerequisite:
        "Legacy helper fixtures require supported Python3.9; Apple interpreter attestation remains separate",
      mixed: true,
    },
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
    // The other cases of these three run over the substituted Linux lock
    // (to be proven hosted); these still reach a macOS program or call.
    {
      file: "tests/integration/promotion-flow.test.mjs",
      excludedTests: [
        "A -> B refused over A -> A removed, B placed -> B removed, A placed again, each ending with its own receipt",
      ],
      prerequisite: "Placement helper calls Darwin renameatx_np",
    },
    {
      file: "tests/integration/promote-preview-cli.test.mjs",
      excludedTests: [
        "(a) plans, then places a drained profile's candidate with a receipt, and refuses to place over it again",
        "(c) refuses while a real separate process holds the lease, and leaves the destination untouched",
        "(d) a run marker decides: a dead pid is an unconfirmed quit, a live pid on this boot is a running app, a live pid on another boot is a crash",
      ],
      prerequisite: "Placement helper calls Darwin renameatx_np",
    },
    {
      file: "tests/integration/installed-update-runtime.test.ts",
      excludedTests: ["measures the installed plist before accepting a"],
      prerequisite: "Slot observer reads the plist with Darwin PlistBuddy",
    },
    {
      file: "tests/integration/go-connector-launch.test.ts",
      includedSuite: "Go connector launch TS loader on disposable native files",
      prerequisite:
        "Cloud stands in Linux's /tmp for the connector's fixed macOS /private/tmp",
    },
    {
      file: "tests/integration/readonly-computer-digest.test.ts",
      includedSuite: "closed full/window public read response",
      prerequisite: "Other suite needs legacy Python3.9 and Darwin atomic edit",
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
// (src/pkg/lock), which is no evidence about the lock the application ships.
// The native scope therefore keeps running them: a file is in both.
export const nativeLockFiles = Object.freeze([
  "apps/desktop/recovery/fence.test.ts",
  "apps/desktop/runtime/lifecycle.test.ts",
  "apps/desktop/update/lease.test.ts",
  "src/apps/desktop/chatgpt/lease.test.ts",
  "src/modules/computer/infra/mcp/fence.test.ts",
  "src/modules/computer/infra/mcp/lifecycle.test.ts",
  "src/pkg/lock/darwin.test.ts",
  "src/pkg/lock/linux.test.ts",
  "src/pkg/lock/open.test.ts",
  "tests/integration/installed-computer-drain.test.ts",
  "tests/integration/private-mcp-crash-reconciliation.test.ts",
  "tests/integration/product-configuration-desktop-wiring.test.ts",
  "tests/integration/product-configuration-workspace-edit-lease.test.ts",
  "tests/integration/promotion-lease-descriptor.test.mjs",
  "tests/integration/promotion-lease-fence.test.ts",
  "tests/integration/saved-chat-bridge.test.ts",
  "tests/integration/startup-promotion-lease-native.test.ts",
  "tests/integration/summary-execution-fence.test.ts",
  "tests/unit/lock-flags.test.ts",
  "tests/unit/promotion-lease-transfer.test.ts",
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
