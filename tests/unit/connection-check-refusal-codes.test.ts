import { expect, it } from "vitest";
import { readFileSync } from "node:fs";
import { mappedOperationOutcome } from "../../apps/desktop/ipc/operations/outcomes";
import { ProductConfigurationResultSchema } from "../../apps/desktop/ipc/configuration/contract";

// Every code Ping names itself is one the window can be told, and only a lost
// click is told as an unknown outcome.
it("answers only declared codes, and unknown for the lost click alone", () => {
  const source = readFileSync(
    "apps/desktop/computer/connector/ping.ts",
    "utf8",
  );
  const codes = new Set(
    source.match(
      /(?<=")(?:CONNECTION_CHECK|CONNECTOR|CHATGPT|SETTINGS)_[A-Z_]+(?=")/gu,
    ),
  );
  const arm = ProductConfigurationResultSchema.options[1]!.shape.error;
  for (const code of codes) {
    expect(arm.safeParse(code).success, code).toBe(true);
    expect(mappedOperationOutcome(code), code).toBe(
      code === "CONNECTION_CHECK_OUTCOME_UNKNOWN" ? "unknown" : "refused",
    );
  }
  expect(codes.size).toBeGreaterThan(5);
});
