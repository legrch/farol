import { expect, it } from "vitest";
import type { WindowSnapshot } from "../../contract/snapshot";
import { initial } from "../../window/snapshot";
import { updateRows } from "./unresolved";

const rows = (
  update: WindowSnapshot["update"],
  engine?: WindowSnapshot["engine"],
) => updateRows({ ...initial, update, ...(engine ? { engine } : {}) });

it("lists an update under way or in need of recovery", () => {
  expect(rows({ phase: "idle", checkedAt: null })).toEqual([]);
  expect(rows({ phase: "applying", version: "0.1.8" })).toMatchObject([
    { id: "update-progress", state: "pending" },
  ]);
  const failed = (recoveryRequired: boolean) =>
    rows({ phase: "failed", code: "UPDATE_OUTCOME_UNKNOWN", recoveryRequired });
  expect(failed(true)).toMatchObject([
    { id: "update-recovery", code: "UPDATE_OUTCOME_UNKNOWN" },
  ]);
  expect(failed(false)).toEqual([]);
});

it("lists a choice nobody confirmed, without a step the engine cannot take", () => {
  const update: WindowSnapshot["update"] = {
    phase: "idle",
    checkedAt: null,
    installOnQuitPreference: {
      status: "unknown",
      enabled: false,
      code: "UNKNOWN",
    },
  };
  expect(rows(update)).toMatchObject([
    {
      id: "install-on-quit",
      code: "UNKNOWN",
      cause: expect.stringContaining("Refresh status"),
    },
  ]);
  expect(rows(update, "stopped")[0]?.cause).toBe(
    "The saved update preference could not be confirmed.",
  );
});
