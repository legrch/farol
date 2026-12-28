import { expect, it } from "vitest";
import type { ProductSettings } from "../../apps/desktop/ipc/configuration/contract";
import rows from "../fixtures/computer-approval-cases.json";
import { ownerSettingsComputerApproval } from "../support/approval";

// The rows are frozen: they are what the desktop derived before Go did, and
// `apps/engine/modules/computer/domain/approval` replays them. The tests that ask what a
// change of the settings approves use the same rule, held to them here.
it.each(rows)("derives the recorded approval: $name", (row) => {
  const settings = {
    computer: row.computer,
    setup: { computer: row.readiness },
  } as unknown as ProductSettings;
  expect(JSON.stringify(ownerSettingsComputerApproval(settings, row.now))).toBe(
    row.approval,
  );
});
