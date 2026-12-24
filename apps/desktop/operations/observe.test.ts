import { describe, expect, it, vi } from "vitest";
import type { OperationsRecorder } from "../renderer/operations-contract";
import { observeOperation } from "./observe";

const metadata = { source: "You", kind: "model.select", target: {} } as const;

function recorder() {
  const record = vi.fn<OperationsRecorder["record"]>();
  return { record, port: { record } as unknown as OperationsRecorder };
}

describe("observed operation", () => {
  it("returns the action's own promise and reports its answer once", async () => {
    const f = recorder();
    const answer = Promise.resolve({ ok: true, body: "private" });
    expect(observeOperation(f.port, metadata, () => answer)).toBe(answer);
    await answer;
    await Promise.resolve();
    expect(f.record).toHaveBeenCalledOnce();
    expect(f.record.mock.calls[0]?.[1]).toEqual({
      answered: { value: { ok: true } },
    });
  });

  it("rethrows what the action threw without reading it", () => {
    const f = recorder();
    const thrown = Error("private");
    expect(() =>
      observeOperation(f.port, metadata, () => {
        throw thrown;
      }),
    ).toThrow(thrown);
    expect(f.record.mock.calls[0]?.[1]).toEqual({ thrown: true });
  });

  it("leaves the action alone when observation fails", async () => {
    const port = {
      begin: () => {
        throw Error("log down");
      },
    } as unknown as OperationsRecorder;
    await expect(observeOperation(port, metadata, async () => 7)).resolves.toBe(
      7,
    );
  });
});
