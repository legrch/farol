import fs from "node:fs";
import { expect, it } from "vitest";
import { operationCodesByOutcome } from "../../apps/desktop/renderer/operation-outcomes";
import { operationKinds } from "../../apps/desktop/renderer/operations-vocabulary";
import {
  render,
  target,
} from "../../tooling/generate-operation-vocabulary.mjs";

it("keeps the Go log's closed vocabulary equal to the observers' lists", () => {
  expect(fs.readFileSync(target, "utf8")).toBe(
    render(operationKinds, operationCodesByOutcome),
  );
});
