import { describe, expect, it } from "vitest";
import {
  admissionCode,
  continuationCode,
  toolCatalogueCode,
} from "./outcome";

describe("provider outcome codes", () => {
  it("passes a tool code through and collapses anything else", () => {
    expect(toolCatalogueCode(new Error("CODEX_TOOL_CALL_INVALID"))).toBe(
      "CODEX_TOOL_CALL_INVALID",
    );
    expect(toolCatalogueCode(new Error("boom"))).toBe(
      "FAROL_TOOL_CATALOGUE_INVALID",
    );
    expect(toolCatalogueCode("CODEX_TOOL_X")).toBe(
      "FAROL_TOOL_CATALOGUE_INVALID",
    );
  });

  it("passes a continuation code through and collapses anything else", () => {
    expect(continuationCode("FAROL_CONTINUATION_CALL_INVALID")).toBe(
      "FAROL_CONTINUATION_CALL_INVALID",
    );
    expect(continuationCode("FAROL_TURN_STATE_INVALID")).toBe(
      "FAROL_CONTINUATION_INVALID",
    );
  });

  it("reports an unrecognized admission as state unknown, never replayed", () => {
    expect(admissionCode("replayed")).toBe("FAROL_TURN_ALREADY_SUBMITTED");
    expect(admissionCode("conflict")).toBe("FAROL_TURN_INTENT_CONFLICT");
    expect(admissionCode("unknown")).toBe("FAROL_TURN_STATE_UNKNOWN");
    expect(admissionCode("anything")).toBe("FAROL_TURN_STATE_UNKNOWN");
  });
});
