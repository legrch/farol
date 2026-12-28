import { expect, it } from "vitest";
import {
  mappedOperationCodes,
  mappedOperationOutcome,
  operationCodesByOutcome,
} from "./outcomes";

it("classifies every listed code once and nothing else", () => {
  expect(mappedOperationCodes).toHaveLength(
    Object.values(operationCodesByOutcome).flat().length,
  );
  expect(mappedOperationOutcome("unlisted")).toBeUndefined();
  expect(mappedOperationOutcome(1)).toBeUndefined();
});
