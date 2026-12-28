import { expect, it } from "vitest";
import { nativeRefusalReason, normalizeNativeRefusalResponse } from "./refusal";

it("keeps a reason only of a native refusal, as a listed word", () => {
  const code = "PROCESS_NATIVE_REFUSED";
  expect(nativeRefusalReason(code, "cwd_fence")).toBe("cwd_fence");
  expect(nativeRefusalReason(code, "/private/path")).toBe("unclassified");
  expect(nativeRefusalReason("PROCESS_OUTCOME_UNKNOWN", "cwd_fence")).toBe(
    undefined,
  );
});

it("normalizes the reason of a refused result only", () => {
  const frame = {
    result: {
      status: "refused",
      code: "PROCESS_NATIVE_REFUSED",
      nativeRefusalReason: "future",
    },
  };
  normalizeNativeRefusalResponse(frame);
  expect(frame.result.nativeRefusalReason).toBe("unclassified");
});
