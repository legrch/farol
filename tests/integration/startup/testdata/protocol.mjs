// This synthetic exchange checks producer bytes and correlations only.
// Descriptor ownership and installed execution require separate evidence.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

// What the engine and the helper that it starts say to each other. Request and
// reply fields are in the order of their producer.
const contract = {
  helper: "run-owned-release-helper",
  helperRequest: "farol.installed-update/1",
  helperRequestLimit: 8192,
  helperFrameLimit: 4096,
  helperRequestFields: [
    "action",
    "drain",
    "home",
    "installLocation",
    "leaseIdentity",
    "operationId",
    "pid",
    "predecessor",
    "processStart",
    "relaunch",
    "schema",
    "source",
    "stagedIdentity",
    "target",
    "waitSeconds",
  ],
  // Nested key sets are compared sorted, whoever wrote them.
  helperBuildFields: ["buildId", "digest", "version"],
  drainFields: ["acceptedSource", "acceptedTarget", "status"],
  predecessorFields: ["kind", "lastQuitSha256", "startedAt", "stateIdentity"],
  identityFields: ["device", "inode"],
  stagedFields: ["birthtimeNs", "device", "inode"],
  handoff: "farol.installed-update-handoff/1",
  ready: "closed_predecessor_ready",
  handoffFields: [
    "schema",
    "phase",
    "operationId",
    "action",
    "source",
    "target",
    "pid",
    "processStart",
    "predecessor",
    "leaseIdentity",
  ],
  continuation: "farol.installed-update-continue/1",
  continuationFields: [
    "schema",
    "operationId",
    "action",
    "source",
    "target",
    "pid",
    "processStart",
    "predecessor",
    "leaseIdentity",
  ],
  terminal: "verified",
  terminalFields: ["phase", "operationId"],
};

function verify(exchange) {
  assert.deepEqual(Object.keys(exchange).sort(), [
    "ack",
    "continuation",
    "helper",
    "request",
    "terminal",
  ]);
  assert.equal(exchange.helper, contract.helper);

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
  const continuation = frame(
    exchange.continuation,
    contract.continuationFields,
  );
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
  assert.deepEqual(Object.keys(request.drain).sort(), contract.drainFields);
  assert.deepEqual(
    Object.keys(request.stagedIdentity).sort(),
    contract.stagedFields,
  );
  for (const message of [request, ack, continuation]) {
    for (const build of [message.source, message.target])
      assert.deepEqual(Object.keys(build).sort(), contract.helperBuildFields);
    assert.deepEqual(
      Object.keys(message.predecessor).sort(),
      contract.predecessorFields,
      "predecessor fields",
    );
    assert.equal(message.predecessor.kind, "confirmed_closed");
    assert.match(message.predecessor.lastQuitSha256, /^[a-f0-9]{64}$/u);
    for (const identity of [
      message.predecessor.stateIdentity,
      message.leaseIdentity,
    ])
      assert.deepEqual(Object.keys(identity).sort(), contract.identityFields);
  }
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
}

const observed = JSON.parse(readFileSync(0, "utf8"));
verify(observed);

// Correlation by itself would accept matching drift in all three messages.
const changed = { ...observed };
for (const name of ["request", "ack", "continuation"]) {
  changed[name] = observed[name].replace('"lastQuitSha256"', '"oldQuitSha256"');
  assert.notEqual(changed[name], observed[name]);
}
assert.throws(() => verify(changed), /predecessor fields/u);
