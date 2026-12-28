import { describe, expect, it } from "vitest";
import type { ProductSettings } from "../../../../../src/pkg/product-settings/contract";
import { codexNotice } from "./codex";

const settings = (code: string, unavailable: string | null = null) =>
  ({
    nativeHosts: {
      codex: {
        version: "0.177.4",
        taskSource: {
          evidence: { handoff: { status: "unavailable", code } },
        },
      },
    },
    setup: { hosts: { unavailable } },
  }) as unknown as ProductSettings;

describe("codexNotice", () => {
  it("names a version whose schema could not be proven", () => {
    expect(codexNotice(settings("CODEX_HOST_SCHEMA_UNSAFE", "Other."))).toBe(
      "This Codex version (0.177.4) is not supported yet.",
    );
  });
  it("says what setup recorded of any other check", () => {
    expect(codexNotice(settings("CODEX_HOST_TIMEOUT", "Recorded."))).toBe(
      "Recorded.",
    );
    expect(codexNotice(settings("CODEX_HOST_TIMEOUT"))).toBeNull();
  });
});
