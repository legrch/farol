import { expect, it, vi } from "vitest";
import type { OperationMetadata } from "../../operations/recorder";
import { closeLog, openLog } from "./log.ts";

const origin = { buildId: "build", runtimeId: "runtime" };
const metadata = (kind: OperationMetadata["kind"]): OperationMetadata => ({
  source: "ChatGPT",
  kind,
  target: {},
});

it("begins a command's record with the references of its command", () => {
  const beginExecution = vi.fn((_metadata, _references) => vi.fn());
  openLog(
    {
      executionOrigin: origin,
      operations: { beginExecution, record: vi.fn() },
    },
    metadata("computer_shell_cancel"),
    "request",
    "started",
    "cancel",
  );
  const reference = (operationId: string) => ({
    owner: "computer.process",
    operationId,
    ...origin,
    binding: "requested",
  });
  expect(beginExecution.mock.calls[0]![1]).toEqual({
    operationRef: reference("cancel"),
    subjectRef: reference("started"),
  });
});

it("records how a read ended with its diagnostic and request ID", () => {
  const record = vi.fn();
  const read = metadata("computer_workspace_read");
  const finish = openLog(
    { operations: { record } },
    read,
    "request",
    undefined,
    undefined,
  );
  closeLog(
    finish,
    read,
    {
      status: "refused",
      refusal: {
        stage: "policy",
        reason: "policy_denied",
        diagnosticBinding: "a".repeat(64),
      },
    },
    performance.now(),
  );
  expect(record).toHaveBeenCalledOnce();
  expect(record.mock.calls[0]![0]).toMatchObject({
    requestId: "request",
    diagnosticBinding: "a".repeat(64),
  });
});
