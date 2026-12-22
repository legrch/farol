import { EventEmitter } from "node:events";
import type { ServerResponse } from "node:http";
import { describe, expect, it, vi } from "vitest";
import { BridgeError } from "../bridge/client.ts";
import { writeGoCallerDelivery } from "./delivery.ts";
import type { ChatCallerDelivery } from "../bridge/wire.ts";
import {
  bridgeFixture,
  delivery,
  handle,
} from "../../../tests/support/delivery.ts";

// Controlled HTTP writable and common-wire replies. No sockets/native/provider.
class Sink extends EventEmitter {
  destroyed = false;
  writableEnded = false;
  write = vi.fn<(s: string, encoding?: string) => boolean>(() => true);
  asResponse() {
    return this as unknown as ServerResponse;
  }
}
function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((r) => {
    resolve = r;
  });
  return { promise, resolve };
}
describe("original Go caller group physical write fence", () => {
  it("refuses an invalid cursor before requesting issuance", async () => {
    const f = bridgeFixture(),
      sink = new Sink();
    await expect(
      writeGoCallerDelivery(
        f.bridge,
        handle,
        sink.asResponse(),
        new AbortController().signal,
        "-1",
      ),
    ).rejects.toMatchObject({
      state: "refused",
      code: "chat_caller_cursor_invalid",
    });
    expect(f.request).not.toHaveBeenCalled();
    expect(sink.write).not.toHaveBeenCalled();
  });
  it("does not write an issued group across a missing preceding frame", async () => {
    const f = bridgeFixture(),
      sink = new Sink();
    await expect(
      writeGoCallerDelivery(
        f.bridge,
        handle,
        sink.asResponse(),
        new AbortController().signal,
        "2",
      ),
    ).rejects.toMatchObject({
      state: "unknown",
      code: "chat_caller_delivery_gap",
    });
    expect(f.request).toHaveBeenCalledTimes(1);
    expect(sink.write).not.toHaveBeenCalled();
    expect(sink.eventNames()).toEqual([]);
  });

  it("writes exact issued bytes once, with no implicit ACK/output/end", async () => {
    const f = bridgeFixture(),
      sink = new Sink(),
      abort = new AbortController();
    expect(
      await writeGoCallerDelivery(
        f.bridge,
        handle,
        sink.asResponse(),
        abort.signal,
        "3",
      ),
    ).toEqual({ issuanceId: "issue", firstSequence: "4", lastSequence: "9" });
    expect(sink.write).toHaveBeenCalledExactlyOnceWith(delivery().data, "utf8");
    expect(f.request).toHaveBeenCalledTimes(1);
    expect(sink.eventNames()).toEqual([]);
  });
  it.each(["abort", "destroyed", "ended"])(
    "does not issue on an already %s response",
    async (fault) => {
      const f = bridgeFixture(),
        sink = new Sink(),
        abort = new AbortController();
      if (fault === "abort") abort.abort();
      else if (fault === "destroyed") sink.destroyed = true;
      else sink.writableEnded = true;
      await expect(
        writeGoCallerDelivery(
          f.bridge,
          handle,
          sink.asResponse(),
          abort.signal,
          "3",
        ),
      ).rejects.toMatchObject({ state: "refused" });
      expect(f.request).not.toHaveBeenCalled();
      expect(sink.write).not.toHaveBeenCalled();
      expect(sink.eventNames()).toEqual([]);
    },
  );
  it.each(["abort", "close", "error"])(
    "discards an in-transit issuance after %s",
    async (fault) => {
      const pending = deferred<ChatCallerDelivery>(),
        issue = vi.fn(() => pending.promise),
        sink = new Sink(),
        abort = new AbortController();
      const write = writeGoCallerDelivery(
        { issue },
        handle,
        sink.asResponse(),
        abort.signal,
        "3",
      );
      if (fault === "abort") abort.abort();
      else sink.emit(fault, new Error("controlled"));
      pending.resolve(delivery());
      await expect(write).rejects.toMatchObject({ state: "unknown" });
      expect(issue).toHaveBeenCalledTimes(1);
      expect(sink.write).not.toHaveBeenCalled();
      expect(sink.eventNames()).toEqual([]);
    },
  );
  it("does not replay a buffered write after abort and late drain", async () => {
    const f = bridgeFixture(),
      sink = new Sink(),
      abort = new AbortController();
    sink.write.mockReturnValue(false);
    const write = writeGoCallerDelivery(
      f.bridge,
      handle,
      sink.asResponse(),
      abort.signal,
      "3",
    );
    await vi.waitFor(() => expect(sink.write).toHaveBeenCalledTimes(1));
    abort.abort();
    sink.emit("drain");
    await expect(write).rejects.toMatchObject({ state: "unknown" });
    expect(sink.write).toHaveBeenCalledTimes(1);
    expect(f.request).toHaveBeenCalledTimes(1);
    expect(sink.eventNames()).toEqual([]);
  });
  it("withdrawal after drain but before continuation still yields unknown", async () => {
    const f = bridgeFixture(),
      sink = new Sink(),
      abort = new AbortController();
    sink.write.mockReturnValue(false);
    const write = writeGoCallerDelivery(
      f.bridge,
      handle,
      sink.asResponse(),
      abort.signal,
      "3",
    );
    await vi.waitFor(() => expect(sink.write).toHaveBeenCalledTimes(1));
    sink.emit("drain");
    abort.abort();
    await expect(write).rejects.toMatchObject({ state: "unknown" });
    expect(sink.write).toHaveBeenCalledTimes(1);
    expect(f.request).toHaveBeenCalledTimes(1);
    expect(sink.eventNames()).toEqual([]);
  });
  it("drain completes only the existing buffered write", async () => {
    const f = bridgeFixture(),
      sink = new Sink(),
      abort = new AbortController();
    sink.write.mockImplementation(() => {
      queueMicrotask(() => sink.emit("drain"));
      return false;
    });
    await expect(
      writeGoCallerDelivery(
        f.bridge,
        handle,
        sink.asResponse(),
        abort.signal,
        "3",
      ),
    ).resolves.toMatchObject({ issuanceId: "issue" });
    expect(sink.write).toHaveBeenCalledTimes(1);
    expect(f.request).toHaveBeenCalledTimes(1);
  });
  it("write throwing after a possible effect stays unknown", async () => {
    const f = bridgeFixture(),
      sink = new Sink();
    sink.write.mockImplementation(() => {
      throw new Error("possible effect");
    });
    await expect(
      writeGoCallerDelivery(
        f.bridge,
        handle,
        sink.asResponse(),
        new AbortController().signal,
        "3",
      ),
    ).rejects.toMatchObject({ state: "unknown" });
    expect(sink.write).toHaveBeenCalledTimes(1);
    expect(f.request).toHaveBeenCalledTimes(1);
  });
  it("unknown issuance cannot be converted into a write or retried", async () => {
    const issue = vi.fn(async () => {
        throw new BridgeError("unknown", "lost-issue");
      }),
      sink = new Sink();
    await expect(
      writeGoCallerDelivery(
        { issue },
        handle,
        sink.asResponse(),
        new AbortController().signal,
        "3",
      ),
    ).rejects.toMatchObject({ code: "lost-issue" });
    expect(issue).toHaveBeenCalledTimes(1);
    expect(sink.write).not.toHaveBeenCalled();
  });
});
