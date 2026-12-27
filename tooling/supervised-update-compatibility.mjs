import { createHash } from "node:crypto";
import { closedUpdateApprovals } from "./supervised-update-approvals.mjs";
import { closedUpdateContract } from "./supervised-update-contract.mjs";
import { selectSupervisedGoCore } from "./supervised-update-go-core.mjs";

const contractSha256 = createHash("sha256")
  .update(JSON.stringify(closedUpdateContract))
  .digest("hex");
const fields = [
  "schema",
  "buildId",
  "artifactSha256",
  "binarySha256",
  "contractSha256",
];

function digest(value) {
  return typeof value === "string" && /^[a-f0-9]{64}$/u.test(value);
}

function approvedRecord(row) {
  if (
    !row ||
    Object.getPrototypeOf(row) !== Object.prototype ||
    !Object.isFrozen(row) ||
    Reflect.ownKeys(row).length !== fields.length ||
    !fields.every((key) => {
      const field = Object.getOwnPropertyDescriptor(row, key);
      return field?.enumerable && "value" in field;
    })
  )
    return false;
  return (
    row.schema === "farol.closed-update-approval/1" &&
    digest(row.buildId) &&
    digest(row.artifactSha256) &&
    digest(row.binarySha256) &&
    digest(row.contractSha256)
  );
}

function approvedTarget(buildId, artifactSha256, binarySha256) {
  const rows = closedUpdateApprovals;
  if (
    !Array.isArray(rows) ||
    Object.getPrototypeOf(rows) !== Array.prototype ||
    !Object.isFrozen(rows) ||
    Reflect.ownKeys(rows).length !== rows.length + 1
  )
    return false;
  let matches = 0;
  for (let index = 0; index < rows.length; index++) {
    const field = Object.getOwnPropertyDescriptor(rows, index);
    if (
      !field?.enumerable ||
      !("value" in field) ||
      !approvedRecord(field.value)
    )
      return false;
    const row = field.value;
    if (
      row.buildId === buildId &&
      row.artifactSha256 === artifactSha256 &&
      row.binarySha256 === binarySha256 &&
      row.contractSha256 === contractSha256
    )
      matches++;
  }
  return matches === 1;
}

// The resource observer has measured the whole package and its declared core.
// A valid declaration alone says nothing about either command or the private
// frames. Only the trusted supervisor supplies the qualification records.
export function requireClosedUpdateCompatibility(resources) {
  const { artifact, goCore } = resources;
  const { goCoreArtifact } = selectSupervisedGoCore({
    goCore,
    expected: artifact,
  });
  const buildId = goCoreArtifact.build.buildId;
  const binarySha256 = goCoreArtifact.binary.sha256;
  const artifactSha256 = artifact.artifactSha256;
  if (
    !digest(artifactSha256) ||
    !approvedTarget(buildId, artifactSha256, binarySha256)
  )
    throw new Error("UPDATE_CLOSED_TARGET_UNQUALIFIED");
  return Object.freeze({ buildId, artifactSha256, binarySha256 });
}
