// This synthetic exchange checks producer bytes and correlations only.
// Descriptor ownership and installed execution require separate evidence.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { closedUpdateContract as contract } from "../../../../tooling/supervised-update-contract.mjs";

const exchange = JSON.parse(readFileSync(0, "utf8"));
assert.deepEqual(Object.keys(exchange).sort(), [
  "ack",
  "continuation",
  "helper",
  "request",
  "terminal",
]);
assert.equal(exchange.helper, contract.helper);
assert.deepEqual(contract.helperRoles, [
  "request",
  "ack",
  "promotion-lease",
  "continuation",
  "profile-lifetime",
  "computer-drain",
  "applications-slot",
]);

function frame(raw, fields, limit = contract.helperFrameLimit) {
  assert.equal(typeof raw, "string");
  assert.ok(Buffer.byteLength(raw) <= limit);
  const value = JSON.parse(raw);
  assert.deepEqual(Object.keys(value), fields);
  return value;
}

const request = frame(
  exchange.request,
  contract.helperRequestFields,
  contract.helperRequestLimit,
);
const ack = frame(exchange.ack, contract.handoffFields);
const continuation = frame(exchange.continuation, contract.continuationFields);
const terminal = frame(exchange.terminal, contract.terminalFields);

assert.equal(request.schema, contract.helperRequest);
assert.equal(request.action, "apply");
assert.equal(request.relaunch, false);
assert.match(request.operationId, /^[0-9a-f]{32}$/);
assert.deepEqual(request.drain, {
  status: "reconciled",
  acceptedSource: request.source.buildId,
  acceptedTarget: request.target.buildId,
});
assert.deepEqual(Object.keys(request.stagedIdentity), [
  "birthtimeNs",
  "device",
  "inode",
]);
for (const value of Object.values(request.stagedIdentity)) {
  assert.match(value, /^[0-9]+$/);
}

const {
  operationId,
  action,
  source,
  target,
  pid,
  processStart,
  predecessor,
  leaseIdentity,
} = request;
const correlation = {
  operationId,
  action,
  source,
  target,
  pid,
  processStart,
  predecessor,
  leaseIdentity,
};
assert.deepEqual(ack, {
  schema: contract.handoff,
  phase: contract.ready,
  ...correlation,
});
assert.deepEqual(continuation, {
  schema: contract.continuation,
  ...correlation,
});
assert.deepEqual(terminal, { phase: contract.terminal, operationId });
assert.equal(
  exchange.terminal,
  `{"phase": "${contract.terminal}", "operationId": "${operationId}"}\n`,
);
