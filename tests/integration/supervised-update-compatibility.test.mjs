// Synthetic verified resource observations only. Never open a profile or run a target.
import { createHash } from "node:crypto";
import { afterEach, expect, it, vi } from "vitest";
import { createBuildIdentity } from "../../tooling/build-identity-contract.mjs";
import { closedUpdateContract as contract } from "../../tooling/supervised-update-contract.mjs";

const mocks = vi.hoisted(() => ({
  capture: vi.fn(),
  qualify: vi.fn(),
  spawn: vi.fn(),
}));
vi.mock("../../tooling/supervised-update-resources.mjs", () => ({
  captureClosedUpdateResources: mocks.capture,
}));
vi.mock("../../tooling/supervised-update-profile.mjs", () => ({
  qualifyClosedProfile: mocks.qualify,
}));
vi.mock("node:child_process", () => ({ spawn: mocks.spawn }));

const identity = createBuildIdentity({
  version: "0.3.0-owner.beta.1",
  updateChannel: "github-owner-beta",
  buildVersion: "18",
  builtAt: "2026-10-20T00:00:00.000Z",
  sourceCommit: "a".repeat(40),
  sourceTreeDigest: "b".repeat(64),
  sourceDirty: false,
});
const artifact = {
  version: identity.version,
  buildVersion: identity.buildVersion,
  buildId: identity.buildId,
  sourceCommit: identity.sourceCommit,
  sourceTreeDigest: identity.sourceTreeDigest,
  artifactSha256: "c".repeat(64),
};
const core = {
  schema: "farol-core-artifact/1",
  build: {
    buildId: identity.buildId,
    sourceSHA: identity.sourceCommit,
    sourceTreeDigest: identity.sourceTreeDigest,
    platform: { goos: "darwin", goarch: "arm64" },
  },
  binary: { path: "farol-backend", size: 4096, sha256: "d".repeat(64) },
};
const captured = { artifact, goCore: { identity, core } };
const selection = {
  appPath: "/fixture/Farol.app",
  artifactFile: "/fixture/artifact.json",
  expected: artifact,
};
const approved = {
  buildId: artifact.buildId,
  artifactSha256: artifact.artifactSha256,
  binarySha256: core.binary.sha256,
};
const approval = Object.freeze({
  schema: "farol.closed-update-approval/1",
  ...approved,
  contractSha256:
    "11f84d97c3f34490bfef8c6750dd458d6444d72e5de5d3316313d055f93ab2a8",
});

function digest(value) {
  return createHash("sha256").update(JSON.stringify(value)).digest("hex");
}

async function supervisor(records, resources) {
  vi.resetModules();
  vi.doMock("../../tooling/supervised-update-approvals.mjs", () => ({
    closedUpdateApprovals: records,
  }));
  mocks.capture.mockResolvedValue(resources);
  const { requireClosedUpdateCompatibility } =
    await import("../../tooling/supervised-update-compatibility.mjs");
  const { prepareClosedUpdate } =
    await import("../../tooling/supervised-update-launch.mjs");
  return { requireClosedUpdateCompatibility, prepareClosedUpdate };
}

afterEach(() => {
  vi.doUnmock("../../tooling/supervised-update-approvals.mjs");
  expect(mocks.qualify).not.toHaveBeenCalled();
  expect(mocks.spawn).not.toHaveBeenCalled();
  vi.resetAllMocks();
});

async function refuse(records, resources = captured) {
  const { requireClosedUpdateCompatibility, prepareClosedUpdate } =
    await supervisor(records, resources);
  expect(() => requireClosedUpdateCompatibility(resources)).toThrow();
  await expect(prepareClosedUpdate(selection)).rejects.toThrow(
    /^UPDATE_CLOSED_LAUNCH_REFUSED$/u,
  );
  expect(mocks.capture).toHaveBeenCalledExactlyOnceWith(selection);
}

it("ships an empty frozen approval table and refuses target-supplied authority", async () => {
  const { closedUpdateApprovals } = await vi.importActual(
    "../../tooling/supervised-update-approvals.mjs",
  );
  expect(closedUpdateApprovals).toStrictEqual([]);
  expect(Object.isFrozen(closedUpdateApprovals)).toBe(true);
  await refuse(closedUpdateApprovals, {
    artifact: { ...artifact, approval },
    goCore: { ...captured.goCore, closedUpdateApprovals: [approval] },
    closedUpdateApprovals: [approval],
  });
});

it("prepares only the independently approved package, build and compiled binary", async () => {
  expect(Object.isFrozen(contract)).toBe(true);
  expect(digest(contract)).toBe(approval.contractSha256);
  const { requireClosedUpdateCompatibility, prepareClosedUpdate } =
    await supervisor(Object.freeze([approval]), captured);
  const result = requireClosedUpdateCompatibility(captured);
  expect(result).toStrictEqual(approved);
  expect(Object.isFrozen(result)).toBe(true);
  await expect(prepareClosedUpdate(selection)).resolves.toBeTypeOf("function");
  expect(mocks.capture).toHaveBeenCalledExactlyOnceWith(selection);
});

it("rejects indexed accessors without reading them", async () => {
  const get = vi.fn(() => approval);
  const rows = Object.defineProperty([], 0, { enumerable: true, get });
  await refuse(Object.freeze(rows));
  expect(get).not.toHaveBeenCalled();
});

it.each([
  [
    "a missing index next to the exact approval",
    Object.freeze([approval].concat(new Array(1))),
  ],
  ["absent approvals", undefined],
  ["an empty table", Object.freeze([])],
  ["a non-array table", approval],
  ["a mutable table", [approval]],
  ["a mutable record", Object.freeze([{ ...approval }])],
  ["a null record", Object.freeze([null])],
  ["a malformed neighbor", Object.freeze([approval, Object.freeze({})])],
  [
    "a digest getter",
    Object.freeze([
      Object.freeze({
        ...approval,
        get binarySha256() {
          return approved.binarySha256;
        },
      }),
    ]),
  ],
  [
    "duplicate matches",
    Object.freeze([approval, Object.freeze({ ...approval })]),
  ],
])("refuses %s before touching the profile", async (_name, records) => {
  await refuse(records);
});

it.each(Object.keys(approval))("requires an own %s field", async (key) => {
  const record = { ...approval };
  delete record[key];
  await refuse(Object.freeze([Object.freeze(record)]));
});

it.each([
  ["wrong schema", { schema: "farol.closed-update-approval/2" }],
  ["extra field", { version: identity.version }],
  ["another build", { buildId: "e".repeat(64) }],
  ["another package", { artifactSha256: "e".repeat(64) }],
  ["another executable", { binarySha256: "e".repeat(64) }],
  ["malformed contract digest", { contractSha256: [approval.contractSha256] }],
])("refuses an approval with %s", async (_name, changes) => {
  await refuse(Object.freeze([Object.freeze({ ...approval, ...changes })]));
});

it.each([
  ["missing core", null],
  [
    "old declaration",
    { identity, core: { ...core, schema: "farol-core-artifact/0" } },
  ],
  [
    "inconsistent build",
    {
      identity,
      core: { ...core, build: { ...core.build, sourceSHA: "e".repeat(40) } },
    },
  ],
])(
  "checks the verified Go declaration even with an exact pin: %s",
  async (_name, goCore) => {
    await refuse(Object.freeze([approval]), { artifact, goCore });
  },
);

it.each([
  [
    "only the helper",
    { helper: contract.helper, helperRoles: contract.helperRoles },
  ],
  [
    "both commands with the previous reply",
    {
      ...contract,
      resultFields: contract.resultFields.filter(
        (key) => key !== "profileDigest" && key !== "recoveryId",
      ),
    },
  ],
  [
    "reassigned descriptors",
    {
      ...contract,
      roles: [
        "request",
        "artifact",
        "application",
        "private-directory",
        "recovery-parent",
      ],
    },
  ],
])(
  "requires qualification of the complete contract: %s",
  async (_name, exchange) => {
    const contractSha256 = digest(exchange);
    expect(contractSha256).not.toBe(approval.contractSha256);
    await refuse(
      Object.freeze([Object.freeze({ ...approval, contractSha256 })]),
    );
  },
);
