import { expect, it, vi } from "vitest";
import { benchCall } from "../../../../tests/fixtures/mcp-tools.ts";
import { callGate } from "./gate.ts";

const metadata = () => ({
  source: "ChatGPT" as const,
  kind: "computer_workspace_write" as const,
  target: {},
});

it("dispatches once, marks a resent effect and records each call", async () => {
  const record = vi.fn();
  const release = vi.fn();
  const run = callGate(
    {
      operations: { record },
      lifecycle: {
        isStopping: async () => false,
        enterHandler: () => release,
      },
    },
    benchCall.context,
  );
  const operation = vi.fn(async () => ({ status: "unknown" }));
  const signal = new AbortController().signal;
  for (let call = 0; call < 2; call++)
    await run(metadata(), signal, operation, "op", undefined, true);
  expect(operation.mock.calls.map((call) => call.at(1))).toEqual([false, true]);
  expect(release).toHaveBeenCalledTimes(2);
  expect(record).toHaveBeenCalledTimes(2);
});

it("refuses an aborted call without entering or dispatching it", async () => {
  const enterHandler = vi.fn(() => () => {});
  const operation = vi.fn();
  const aborted = new AbortController();
  aborted.abort();
  const out = await callGate(
    { lifecycle: { isStopping: async () => false, enterHandler } },
    benchCall.context,
  )(metadata(), aborted.signal, operation);
  expect(out.structuredContent).toMatchObject({
    status: "refused",
    code: "computer_mcp_aborted_before_dispatch",
  });
  expect(enterHandler).not.toHaveBeenCalled();
  expect(operation).not.toHaveBeenCalled();
});

it("keeps an unknown effect for the process to report", async () => {
  const onEffectUnknown = vi.fn();
  await callGate({ onEffectUnknown }, benchCall.context)(
    metadata(),
    new AbortController().signal,
    async () => ({ status: "unknown" }),
    "op",
    undefined,
    true,
  );
  expect(onEffectUnknown).toHaveBeenCalledOnce();
});

it.each([
  "computer_connection_status",
  "computer_workspace_catalogue",
] as const)(
  "explains a withheld shell on %s without another operation",
  async (kind) => {
    const run = callGate(
      { shellRefusal: "executable_integrity" },
      benchCall.context,
    );
    const operation = vi.fn(async () => ({ status: "ok", data: {} }));
    const answer = await run(
      { ...metadata(), kind },
      new AbortController().signal,
      operation,
    );
    expect(operation).toHaveBeenCalledOnce();
    expect(answer.structuredContent).toMatchObject({
      status: "ok",
      message:
        "Commands are on but unavailable right now because Farol could not verify the system or the files it needs to run commands.",
    });
    expect(answer.content[0]).toMatchObject({
      type: "text",
      text: JSON.stringify(answer.structuredContent),
    });
  },
);
