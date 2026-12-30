import { expect, it } from "vitest";
import {
  commandsUnavailable,
  nativeRefusalReasons,
  NativeRefusalReasonSchema,
} from "./refusal";

it.each(nativeRefusalReasons)(
  "explains %s without exposing native text",
  (reason) => {
    const sentence = commandsUnavailable(reason);
    expect(sentence).toMatch(
      /^Commands are on but unavailable right now because [^.]+\.$/u,
    );
    expect(sentence).not.toContain(reason);
  },
);

it("rejects a native path as a refusal reason", () => {
  expect(NativeRefusalReasonSchema.safeParse("/private/path").success).toBe(
    false,
  );
});
