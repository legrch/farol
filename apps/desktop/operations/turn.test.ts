import { describe, expect, it, vi } from "vitest";
import type {
  FarolModelCompactionHandler,
  FarolModelTurnHandler,
} from "../../../src/apps/desktop/farol-model-endpoint";
import type { OperationsRecorder } from "../renderer/operations-contract";
import { recordedCompaction, recordedModelTurn } from "./turn";

function recorder() {
  const record = vi.fn<OperationsRecorder["record"]>();
  return { record, port: { record } as unknown as OperationsRecorder };
}
const request = {} as never;

describe("recorded model turn", () => {
  it("reports the first terminal frame and passes every frame on", async () => {
    const f = recorder();
    const events = [
      { event: "response.output_text.delta", data: { delta: "private" } },
      { event: "response.completed", data: { response: {} } },
      { event: "response.failed", data: {} },
    ];
    const handler = (async () => ({
      ok: true,
      events,
    })) as unknown as FarolModelTurnHandler;
    await expect(
      recordedModelTurn(f.port, handler)(request),
    ).resolves.toMatchObject({ events });
    expect(f.record).toHaveBeenCalledOnce();
    expect(f.record.mock.calls[0]?.[1]).toMatchObject({
      stream: { repeated: true, broken: false },
    });
    expect(JSON.stringify(f.record.mock.calls)).not.toContain("private");
  });

  it("marks a stream that broke and keeps its error", async () => {
    const f = recorder();
    const broken = Error("broken");
    const handler = (async () => ({
      ok: true,
      stream: (async function* () {
        yield { event: "response.created", data: {} };
        throw broken;
      })(),
    })) as unknown as FarolModelTurnHandler;
    const result = await recordedModelTurn(f.port, handler)(request);
    if (!("stream" in result)) throw Error("no stream");
    await expect(
      (async () => {
        for await (const _ of result.stream);
      })(),
    ).rejects.toBe(broken);
    expect(f.record.mock.calls[0]?.[1]).toEqual({
      stream: { repeated: false, broken: true },
    });
  });

  it("records a compaction under its own kind", async () => {
    const f = recorder();
    const handler = (async () => ({
      ok: true,
    })) as unknown as FarolModelCompactionHandler;
    await recordedCompaction(f.port, handler)(request);
    await Promise.resolve();
    expect(f.record.mock.calls[0]?.[0]).toMatchObject({
      kind: "model.responses.compact",
    });
  });
});
