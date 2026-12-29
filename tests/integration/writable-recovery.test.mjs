import { expect, it, vi } from "vitest";
import {
  lifecycleStatus,
  finishProvider,
} from "../e2e/writable-recovery.e2e.mjs";

const normal = { name: "normal", status: "PASS" };
const crash = { name: "crash", status: "PASS" };
const both = ["normal", "crash"];

it("qualifies exactly the complete file lifecycle", () => {
  expect(lifecycleStatus(both, [normal, crash])).toBe("PASS_FILE_LIFECYCLE");
  for (const row of [normal, crash]) {
    expect(lifecycleStatus([row.name], [row])).toBe("SELECTED");
    expect(
      lifecycleStatus([row.name], [{ ...row, status: "FAILED_OR_UNKNOWN" }]),
    ).toBe("FAILED_OR_BLOCKED");
  }
  for (const rows of [
    [],
    [normal],
    [crash],
    [normal, normal],
    [normal, crash, crash],
    [normal, { ...crash, status: "running" }],
  ])
    expect(lifecycleStatus(both, rows)).toBe("FAILED_OR_BLOCKED");
});

it.each([
  ["refused", { attemptedSends: 1, ledger: [{ accepted: false }] }],
  [
    "accepted during final quit",
    {
      attemptedSends: 1,
      acceptedSends: 1,
      ledger: [{ accepted: true }],
      turns: [{}],
    },
  ],
  ["unreported attempt", { ledger: [{}] }],
  ["unexpected turn", { turns: [{}] }],
])("saves a failed terminal ledger for %s", async (_, change) => {
  const ledger = { attemptedSends: 0, acceptedSends: 0, ledger: [], turns: [] };
  const site = {
    driver: { snapshot: () => structuredClone(ledger) },
    close: vi.fn(async () => {
      Object.assign(ledger, change);
    }),
  };
  const row = { status: "running" };
  await expect(finishProvider(site, row)).rejects.toThrow();
  expect(site.close).toHaveBeenCalledOnce();
  expect(row.status).toBe("FAILED_OR_UNKNOWN");
  expect(row.terminalLedger).toEqual(ledger);
});
