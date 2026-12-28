import { expect, it } from "vitest";
import { nativeRefusalReason } from "./refusal";

it("keeps a reason only of a native refusal, as a listed word", () => {
  const code = "PROCESS_NATIVE_REFUSED";
  expect(nativeRefusalReason(code, "cwd_fence")).toBe("cwd_fence");
  expect(nativeRefusalReason(code, "/private/path")).toBe("unclassified");
  expect(nativeRefusalReason("PROCESS_OUTCOME_UNKNOWN", "cwd_fence")).toBe(
    undefined,
  );
});
