import { expect, it, vi } from "vitest";
import type { InstalledUpdaterPorts } from "../../../src/modules/release/contract/updater";
import type { OperationsRecorder } from "../renderer/operations-contract";
import { recordedUpdaterPorts } from "./updater";

function fixture(applyOnQuit = true) {
  const port = () => vi.fn(async (..._args: unknown[]) => undefined);
  const calls = {
    recover: port(),
    discover: port(),
    download: port(),
    restart: port(),
    ...(applyOnQuit ? { applyOnQuit: port() } : {}),
  };
  const ports = {
    now: () => 1,
    ...calls,
  } as unknown as InstalledUpdaterPorts;
  const record = vi.fn<OperationsRecorder["record"]>();
  const wrapped = recordedUpdaterPorts({ record }, ports);
  return { calls, ports, record, wrapped };
}

it("leaves the ports untouched without a recorder", () => {
  const { ports } = fixture();
  expect(recordedUpdaterPorts(undefined, ports)).toBe(ports);
});

it("records each actual port call once under its own kind", async () => {
  const { calls, record, wrapped } = fixture();
  const progress = () => {};
  await wrapped.recover();
  await wrapped.discover();
  await wrapped.download("build", progress);
  await wrapped.restart("update" as never, "confirmation" as never);
  await wrapped.applyOnQuit!("update" as never, "context" as never);
  expect(record.mock.calls.map(([metadata]) => metadata)).toEqual(
    [
      "update.recovery-check",
      "update.check",
      "update.download",
      "update.apply",
      "update.apply-on-quit",
    ].map((kind) => ({ source: "Updater", kind, target: {} })),
  );
  for (const call of Object.values(calls)) expect(call).toHaveBeenCalledOnce();
  expect(calls.download).toHaveBeenCalledWith("build", progress);
  expect(calls.restart).toHaveBeenCalledWith("update", "confirmation");
  expect(wrapped.now()).toBe(1);
});

it("does not invent apply-on-quit for a host without it", () => {
  expect(fixture(false).wrapped.applyOnQuit).toBeUndefined();
});
