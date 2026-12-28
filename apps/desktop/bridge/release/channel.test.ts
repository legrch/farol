import { describe, expect, it, vi } from "vitest";
import { UpdateChannel } from "./channel.ts";
import type { Outcome } from "../wire.ts";

const answer = { status: "ok" } as unknown as Outcome;

describe("update channel", () => {
  it("passes a request and its reply on unchanged", async () => {
    const request = vi.fn(async () => answer);
    const channel = new UpdateChannel({ request });
    await expect(
      channel.request("release.update.status", {}, { timeoutMs: 5 }),
    ).resolves.toBe(answer);
    expect(request).toHaveBeenCalledExactlyOnceWith(
      "release.update.status",
      {},
      { timeoutMs: 5 },
    );
  });

  it("ends only once every request that is out was answered or lost", async () => {
    const settle: ((error?: Error) => void)[] = [];
    const channel = new UpdateChannel({
      request: () =>
        new Promise<Outcome>((resolve, reject) => {
          settle.push((error) => (error ? reject(error) : resolve(answer)));
        }),
    });
    const next = channel.request("release.update.next", {});
    const lost = channel.request("release.update.answer", {});
    void lost.catch(() => {});
    let ended = false;
    const ending = channel.end().then(() => {
      ended = true;
    });
    await new Promise((resolve) => setImmediate(resolve));
    expect(ended).toBe(false);
    settle[1]!(new Error("gone"));
    await new Promise((resolve) => setImmediate(resolve));
    expect(ended).toBe(false);
    settle[0]!();
    await ending;
    await expect(next).resolves.toBe(answer);
    await expect(lost).rejects.toThrow("gone");
  });

  it("waits for nothing once cut off, and sends nothing", async () => {
    const request = vi.fn(() => new Promise<Outcome>(() => undefined));
    const channel = new UpdateChannel({ request });
    void channel.request("release.update.next", {});
    const ending = channel.end();
    channel.cut();
    await ending;
    await channel.end();
    await expect(
      channel.request("release.update.answer", {}),
    ).rejects.toMatchObject({ code: "backend_unavailable" });
    expect(request).toHaveBeenCalledOnce();
  });

  it("sends nothing after its end", async () => {
    const request = vi.fn(async () => answer);
    const channel = new UpdateChannel({ request });
    await channel.end();
    await expect(
      channel.request("release.update.next", {}),
    ).rejects.toMatchObject({ code: "backend_unavailable" });
    expect(request).not.toHaveBeenCalled();
  });
});
