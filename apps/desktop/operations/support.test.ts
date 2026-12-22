import { expect, it } from "vitest";
import type { OperationEntry } from "../renderer/operations-contract";
import { supportOperationMetadata } from "./support";

const reference = {
  owner: "computer.process",
  operationId: "op",
  buildId: "build",
  runtimeId: "runtime",
  binding: "binding",
  secret: "private",
};
const base = {
  id: "id",
  at: 1,
  source: "Computer",
  kind: "process.start",
  target: {
    workspace: "Project",
    workspaceIdentity: "identity",
    relativePath: "a.txt",
    command: "make",
    handle: "h",
    start: 3,
    extra: "private",
  },
  outcome: "ok",
  code: null,
  durationMs: 4,
  lifecycle: { id: "life", phase: "end", extra: "private" },
  auditDetails: { stdout: "private" },
};

it("keeps only allowlisted metadata of a first-version entry", () => {
  const projected = supportOperationMetadata(base as unknown as OperationEntry);
  expect(projected).toEqual({
    id: "id",
    at: 1,
    source: "Computer",
    kind: "process.start",
    target: {
      workspace: "Project",
      workspaceIdentity: "identity",
      relativePath: "a.txt",
      command: "make",
      handle: "h",
      start: 3,
    },
    outcome: "ok",
    code: null,
    durationMs: 4,
    lifecycle: { id: "life", phase: "end" },
  });
  expect(JSON.stringify(projected)).not.toContain("private");
});

it("allowlists every nested part of a versioned entry", () => {
  const entry = {
    ...base,
    schema: 2,
    operationRef: reference,
    subjectRef: null,
    timing: { requestedAt: 1, startedAt: 2, endedAt: 3, extra: "private" },
    exit: { kind: "signal", value: "SIGKILL", extra: "private" },
    executionFacts: {
      rootWaited: true,
      outputDrained: false,
      groupCleanup: "confirmed",
      descendantCleanup: "unverified",
      timedOut: false,
      authorityLost: true,
      extra: "private",
    },
    nativeRefusalReason: "unclassified",
  };
  const projected = supportOperationMetadata(
    entry as unknown as OperationEntry,
  );
  expect(projected).toMatchObject({
    schema: 2,
    operationRef: { operationId: "op", binding: "binding" },
    subjectRef: null,
    timing: { requestedAt: 1, startedAt: 2, endedAt: 3 },
    exit: { kind: "signal", value: "SIGKILL" },
    executionFacts: { authorityLost: true, groupCleanup: "confirmed" },
    nativeRefusalReason: "unclassified",
  });
  expect(projected).not.toHaveProperty("auditDetails");
  expect(JSON.stringify(projected)).not.toContain("private");
});
