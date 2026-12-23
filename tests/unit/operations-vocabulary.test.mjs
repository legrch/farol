import fs from "node:fs";
import { expect, it } from "vitest";
import {
  operationKinds,
  recordableOperationCodes,
} from "../../apps/desktop/renderer/operations-vocabulary";
import { operationCodesByOutcome } from "../../apps/desktop/renderer/operation-outcomes";
import {
  classesTarget,
  render,
  renderClasses,
  target,
} from "../../tooling/generate-operation-vocabulary.mjs";

it("keeps the Go log's closed vocabulary equal to the observers' lists", () => {
  expect(fs.readFileSync(target, "utf8")).toBe(
    render(operationKinds, recordableOperationCodes),
  );
  expect(fs.readFileSync(classesTarget, "utf8")).toBe(
    renderClasses(operationCodesByOutcome),
  );
});
