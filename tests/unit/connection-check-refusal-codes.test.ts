import { describe, expect, it } from "vitest";
import { connectionCause } from "../../apps/desktop/connector/connection";
import { mappedOperationOutcome } from "../../apps/desktop/renderer/operation-outcomes";
import { ProductConfigurationResultSchema } from "../../src/pkg/product-settings/contract";
import { readFileSync } from "node:fs";
import { configurationEffectOutcome } from "../../src/ui/outcome";
import { chatGptPreSubmitRemedy, generalCheckCodes } from "../../src/ui/remedy";

// The rule and its order are Go's, with its tests: CheckFacts in
// apps/engine/modules/computer/domain/connector/begin.go.
it("takes over every cause Go names, and nothing else", () => {
  const named = readFileSync(
    "apps/engine/modules/computer/domain/connector/begin.go",
    "utf8",
  ).match(/(?<=CheckRefusal = ")[A-Z_]+(?=")/gu);
  expect(named).toHaveLength(7);
  for (const code of named!) expect(connectionCause(code)).toBe(code);
  expect(connectionCause("CHATGPT_TASK_JOURNAL_FAILED")).toBeNull();
  expect(connectionCause("")).toBeNull();
});

describe("Ping refusal codes", () => {
  const codes = [
    "CONNECTION_CHECK_PREREQUISITES_REQUIRED",
    "CONNECTION_CHECK_HOST_NOT_READY",
    "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP",
    "CONNECTION_CHECK_RUNTIME_NOT_RUNNING",
    "CHATGPT_SIGN_IN_REQUIRED",
    "CHATGPT_ROUTE_UNAVAILABLE",
    "CHATGPT_TASK_IN_PROGRESS",
  ] as const;

  it.each(codes)("%s passes the result schema and is a refusal", (code) => {
    const failureArm = ProductConfigurationResultSchema.options.find(
      (option) => "error" in option.shape,
    );
    const errors =
      failureArm && "error" in failureArm.shape
        ? failureArm.shape.error.options
        : [];
    expect(errors).toContain(code);
    expect(mappedOperationOutcome(code)).toBe("refused");
  });

  it("names a distinct, actionable message per cause", () => {
    const messages = codes.map((code) => chatGptPreSubmitRemedy(code));
    expect(new Set(messages).size).toBe(codes.length);
    expect(messages[2]).toContain("Connect this Mac");
    expect(messages[3]).toContain("not running");
    expect(messages[3]).toContain("Connect this Mac");
    expect(messages[3]).not.toContain("ChatGPT page");
    expect(messages[1]).toContain("Try again in a moment");
    expect(messages[1]).toContain("open Setup");
  });
});

// Every refusal a check can answer is either told in its own words or listed
// as one the general sentence serves.
it("has a sentence for every code of the checks", () => {
  const codes = new Set(
    [
      "apps/desktop/connector/check.ts",
      "apps/desktop/connector/verify.ts",
      "apps/desktop/connector/connection.ts",
      "apps/desktop/configuration/deep.ts",
    ].flatMap(
      (file) =>
        readFileSync(file, "utf8").match(
          /(?<=")(?:CONNECTION_CHECK|CONNECTOR|CHATGPT|SETTINGS)_[A-Z_]+(?=")/gu,
        ) ?? [],
    ),
  );
  const untold = [...codes].filter(
    (code) =>
      // An unknown outcome is shown as unknown, never as a refusal.
      configurationEffectOutcome({
        kind: "refused",
        result: { ok: false, error: code },
      } as never) !== "unknown" &&
      !code.endsWith("_OUTCOME_UNKNOWN") &&
      chatGptPreSubmitRemedy(code) === null &&
      !generalCheckCodes.includes(code),
  );
  expect(untold).toEqual([]);
});
