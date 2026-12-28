import { expect, it, vi } from "vitest";
import { runFullCheck, type SendPort } from "./send";

function port(configure: () => Promise<unknown>) {
  const facade = {
    configure: vi.fn(configure),
    markDeepTestUnconfirmed: vi.fn(),
    overlay: vi.fn(),
  };
  const busy = { current: false };
  return { busy, facade, port: { busy, facade } as unknown as SendPort };
}

it("runs once at a time and delivers only a retained result", async () => {
  const f = port(async () => ({ state: "applied", deepTestRetained: true }));
  runFullCheck(f.port, "t1");
  runFullCheck(f.port, "t1");
  expect(f.busy.current).toBe(true);
  expect(f.facade.overlay.mock.calls).toEqual([["none"]]);
  await vi.waitFor(() => expect(f.busy.current).toBe(false));
  expect(
    f.facade.configure.mock.calls.map((call: unknown[]) => call[0]),
  ).toEqual([
    expect.objectContaining({ kind: "chatgpt.run-deep-test", taskId: "t1" }),
    expect.objectContaining({ kind: "chatgpt.ack-deep-test" }),
  ]);
});

it("acknowledges nothing that was not retained", async () => {
  const f = port(async () => ({ state: "refused" }));
  runFullCheck(f.port, "");
  await vi.waitFor(() => expect(f.busy.current).toBe(false));
  expect(f.facade.configure).toHaveBeenCalledTimes(1);
});

it("marks a lost run unconfirmed and repeats nothing", async () => {
  const f = port(async () => {
    throw new Error("lost");
  });
  runFullCheck(f.port, "");
  await vi.waitFor(() => expect(f.busy.current).toBe(false));
  expect(f.facade.markDeepTestUnconfirmed).toHaveBeenCalledOnce();
  expect(f.facade.configure).toHaveBeenCalledTimes(1);
});
