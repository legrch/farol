import { describe, expect, it, vi } from "vitest";
import { createTotalOperationsRecorder, type RecorderSink } from "./recorder";

const metadata = { source: "You", kind: "model.select", target: {} } as const;

describe("total operations recorder", () => {
  it("never throws or rejects, and counts what was lost", async () => {
    for (const record of [
      () => {
        throw Error("sync");
      },
      () => Promise.reject(Error("async")),
    ]) {
      const changed = vi.fn();
      const recorder = createTotalOperationsRecorder({ record }, changed);
      recorder.record(metadata, "unknown", null, 1);
      await new Promise((resolve) => setImmediate(resolve));
      expect(recorder.diagnostics()).toMatchObject({
        writeFailures: 1,
        droppedEntries: 1,
        unrecordedUncertainEntries: 1,
      });
      expect(changed).toHaveBeenCalledOnce();
    }
  });

  it("counts a refused shape apart from a failed write", () => {
    const record = vi.fn<RecorderSink["record"]>();
    const recorder = createTotalOperationsRecorder({ record });
    recorder.record(
      { ...metadata, source: "stranger" as "You" },
      "unknown",
      null,
      1,
    );
    expect(record).not.toHaveBeenCalled();
    expect(recorder.diagnostics()).toMatchObject({
      rejectedMetadata: 1,
      writeFailures: 0,
    });
  });
});
