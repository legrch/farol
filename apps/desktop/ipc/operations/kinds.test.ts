import { expect, it } from "vitest";
import { recordableOperationCode } from "./kinds";

it("records a listed code as it is and any other as a provider error", () => {
  expect(recordableOperationCode("completed")).toBe("completed");
  expect(recordableOperationCode("unlisted")).toBe("provider_error");
  expect(recordableOperationCode(null)).toBeNull();
  expect(recordableOperationCode(undefined)).toBeNull();
});
