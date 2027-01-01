// The expected cases of every evidence lane, declared independently of what a
// run happens to record.  A run proves a case only by executing it; a case the
// runner could not execute must appear among its blocked cases with a reason.
// A case that is neither executed nor blocked is missing, however green the
// run's own label is.  tests/integration/evidence-cases-contract.test.mjs keeps
// this list and the runner's push sites from drifting apart silently.
//
// The boundary vector says what a lane can prove at all.  Every current lane
// drives local fixtures for the provider and the native host, so none of them
// can satisfy a requirement whose minimum boundary is a live provider,
// connector or installed host.

// These assertions require an admitted the product-backed Product Agent. The
// current production route is intentionally disabled, so they remain a
// visible qualification gap, separate from the default-off product lanes.
const PRODUCT_AGENT_POSITIVE_CASES = Object.freeze([
  "live-task-native-agent-product-objective",
  "live-task-native-agent-same-child-rejoin",
  "live-task-native-agent-result-delivery-acknowledged",
  "live-task-native-agent-private-input",
  "live-task-native-agent-content-free-recovery",
  "live-task-native-agent-owner-exact-path-narrowing",
  "live-task-native-agent-cancel-confirmed",
  "live-task-native-agent-expiry-cancelled-after-restart",
  "n11-agent-denied-subfolder-refused",
  "n11-agent-subfolder-narrows-delivered-root",
  "n11-agent-exclusion-reaches-the-delivered-assignment",
  "n12-agent-draft-survives-to-a-single-submission",
]);

const DEFAULT_OFF_PRODUCT_AGENT_QUALIFICATION = Object.freeze({
  status: "NOT_QUALIFIED",
  reason: "FAROL_BACKED_PRODUCT_AGENT_ENABLED=false",
  cases: PRODUCT_AGENT_POSITIVE_CASES,
});

const SHARED_PRODUCT_CASES = Object.freeze([
  "second-launch-waits-for-complete-primary-startup",
  "ordinary-launch-has-no-synthetic-tasks",
  "isolated-start-order-legacy-then-next",
  "isolated-start-order-farol-then-legacy",
  "start-held-by-unreadable-execution-fence",
  "connector-start-admitted-when-fence-reconciled",
  "quit-terminates-exact-owned-processes",
]);

const SEALED_PACKAGE_CASES = Object.freeze([
  "malformed-artifact-rejected",
  "copied-destination-verified",
  "rewritten-build-identity-rejected",
  "manifest-redirected-artifact-rejected",
  "tampered-artifact-rejected",
  "legacy-private-resource-rejected",
  "wrong-helper-bundle-rejected",
  "tampered-launcher-rejected",
  "tampered-runtime-rejected",
]);

const LOCAL_FIXTURE_BOUNDARY = Object.freeze({
  filesystem: "real-temporary",
  process: "real-owned",
  provider: "fixture",
  connector: "fixture",
  nativeHost: "fixture",
  display: "hidden",
});

const LIFECYCLE_SOAK_CASES = Object.freeze([
  "fifty-task-create-close-cycles",
  "five-concurrent-task-surfaces",
  "alternating-task-menu-and-quick-switcher-overlays",
  "two-same-state-application-recoveries",
  "zero-provider-surfaces-after-each-batch",
  "single-shared-download-guard",
  "no-runtime-child",
  "bounded-process-fd-resource-and-memory-trend",
  "zero-task-restart",
]);

// The outputs a lane's runner records for every attempt; acceptance re-reads
// them and refuses an attempt whose recorded bytes are gone or different.
const PRODUCT_REPORT = Object.freeze(["report.json"]);

export const EVIDENCE_LANES = Object.freeze({
  "development-build": Object.freeze({
    root: "_output/evidence/e2e-dev",
    requiredByproducts: PRODUCT_REPORT,
    cases: Object.freeze([
      "development-build-identity",
      ...SHARED_PRODUCT_CASES,
    ]),
    productAgentQualification: DEFAULT_OFF_PRODUCT_AGENT_QUALIFICATION,
    boundary: Object.freeze({
      ...LOCAL_FIXTURE_BOUNDARY,
      build: "development-electron",
    }),
  }),
  "sealed-package": Object.freeze({
    root: "_output/evidence/e2e",
    requiredByproducts: PRODUCT_REPORT,
    cases: Object.freeze([...SEALED_PACKAGE_CASES, ...SHARED_PRODUCT_CASES]),
    productAgentQualification: DEFAULT_OFF_PRODUCT_AGENT_QUALIFICATION,
    boundary: Object.freeze({
      ...LOCAL_FIXTURE_BOUNDARY,
      build: "sealed-package",
    }),
  }),
  "lifecycle-soak": Object.freeze({
    root: "_output/evidence/lifecycle-soak",
    requiredByproducts: PRODUCT_REPORT,
    cases: LIFECYCLE_SOAK_CASES,
    boundary: Object.freeze({
      ...LOCAL_FIXTURE_BOUNDARY,
      build: "development-electron",
      display: "hidden",
    }),
  }),
  "persistence-fault": Object.freeze({
    root: "_output/evidence/persistence-fault",
    requiredByproducts: PRODUCT_REPORT,
    cases: Object.freeze([
      "conversation-url-save-failure-is-visible",
      "lifecycle-save-failure-is-outcome-unknown",
      "later-mutation-fails-closed",
      "last-durable-snapshot-is-not-advanced",
    ]),
    boundary: Object.freeze({
      ...LOCAL_FIXTURE_BOUNDARY,
      build: "development-electron",
      display: "hidden",
      fault: "simulated",
    }),
  }),
  hunt: Object.freeze({
    root: "_output/evidence/hunt",
    requiredByproducts: Object.freeze(["path.json"]),
    cases: Object.freeze([
      "tests/hunt/selftest.test.ts",
      "tests/hunt/proof.test.ts",
      "tests/hunt/model.test.ts",
    ]),
    boundary: Object.freeze({
      filesystem: "none",
      process: "hermetic-model",
      provider: "none",
      connector: "none",
      nativeHost: "none",
      display: "none",
      build: "development",
    }),
  }),
});

// An observation a run records about itself is not always a claim that the
// run failed. A run that lost the application before its own close could
// inspect it has proved nothing about quitting and must stay FAIL; a run
// that merely saw a surface move under the driver while every assertion
// passed has proved what it claims, and failing the lane for that would
// downgrade ledger rows for something no case asserted.
//
// Severity is explicit and its absence means blocking, so a kind added
// without thinking about this keeps the stricter behaviour rather than
// quietly losing it.
export function blockingObservations(observations) {
  return observations.filter((entry) => entry.severity !== "informational");
}

export function laneContract(lane) {
  const contract = EVIDENCE_LANES[lane];
  if (contract === undefined) throw new Error(`EVIDENCE_LANE_UNKNOWN:${lane}`);
  return contract;
}

// Cases a lane requires that a run neither executed nor explicitly blocked.
export function missingCases(lane, executed, blocked = []) {
  const seen = new Set([...executed, ...blocked.map((entry) => entry.name)]);
  return laneContract(lane).cases.filter((name) => !seen.has(name));
}
