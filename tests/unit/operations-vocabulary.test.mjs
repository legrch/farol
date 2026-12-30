import fs from "node:fs";
import { expect, it } from "vitest";
import { operationCodesByOutcome } from "../../apps/desktop/ipc/operations/outcomes";
import * as historical from "../../apps/desktop/ipc/operations/historical";
import { operationKinds } from "../../apps/desktop/ipc/operations/kinds";
import {
  render,
  target,
} from "../../tooling/generate-operation-vocabulary.mjs";

it("keeps the Go log's closed vocabulary equal to the observers' lists", () => {
  expect(fs.readFileSync(target, "utf8")).toBe(
    render(operationKinds, operationCodesByOutcome, historical),
  );
});

it("keeps an unconfirmed recovery publication unknown in retained logs", () => {
  for (const code of [
    "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN",
    "PRESERVED_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN",
    "PRESERVED_PROFILE_OBSERVATION_UNCONFIRMED",
    "TERMINATED_PROFILE_INSPECTION_OUTPUT_UNCONFIRMED",
  ]) {
    expect(historical.historicalCodesByOutcome.unknown).toContain(code);
    expect(historical.historicalCodesByOutcome.refused).not.toContain(code);
  }
});
