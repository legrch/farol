import { describe, expect, it, vi } from "vitest";
import {
  snapshot,
  workspaceId,
} from "../../../../tests/renderer/adopt-fixture";
import type { ProductConfigurationCommand } from "../../../../src/pkg/product-settings/contract";
import type { Begin } from "../kit/steps";
import { createKinds, type KindPorts } from "./kinds";

function owner() {
  const navigate = vi.fn();
  const checks = new Map();
  const state = snapshot();
  const kinds = createKinds({
    snapshot: () => state,
    patch: vi.fn(),
    navigate,
    navigationRevision: () => 0,
    presentBrowser: vi.fn(),
    checks,
    signin: { startAttempt: vi.fn(), startVerification: () => null },
  } as unknown as KindPorts);
  const steps = (kind: string) =>
    (
      kinds[kind as ProductConfigurationCommand["kind"]] as
        Begin<ProductConfigurationCommand> | undefined
    )?.({ kind, workspaceId } as ProductConfigurationCommand, "i", state) ?? {};
  return { navigate, checks, steps, state };
}

describe("the table of kinds", () => {
  it.each([
    ["chatgpt.open-sign-in", true],
    ["chatgpt.open-browser", true],
    ["connector.verify-app", true],
    ["connector.verify-separate-app", true],
    ["chatgpt.verify", false],
    ["chatgpt.present-browser", false],
    ["connector.test-connection", false],
  ])("%s opens a native surface: %s", (kind, expected) => {
    const { navigate, steps, state } = owner();
    steps(kind).prepare?.(state);
    expect(navigate).toHaveBeenCalledTimes(expected ? 1 : 0);
  });

  it.each([
    ["chatgpt.submit-readonly-task", true],
    ["chatgpt.start-conversation", true],
    ["chatgpt.observe-readonly-conversation", true],
    ["chatgpt.ack-readonly-conversation", true],
    ["chatgpt.follow-readonly-conversation", true],
    ["chatgpt.inspect-chat-account", false],
    ["chatgpt.cancel-readonly-task", false],
    ["chatgpt.verify", false],
  ])("%s is a conversation command: %s", (kind, expected) => {
    const conversation = owner().steps("chatgpt.start-conversation").adopt;
    const { adopt } = owner().steps(kind);
    expect(String(adopt) === String(conversation)).toBe(expected);
  });

  it("asks no proof, build or binding of a kind that has none", () => {
    const { checks, steps, state } = owner();
    const verify = steps("chatgpt.verify");
    expect(verify.confirm).toBeUndefined();
    expect(verify.prepare).toBeUndefined();
    expect(steps("chatgpt.open-browser").settle).toBeUndefined();
    steps("computer.check-folder").prepare?.(state);
    expect(checks.size).toBe(1);
  });
});
