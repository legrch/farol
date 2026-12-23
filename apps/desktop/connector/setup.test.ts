import { describe, expect, it, vi } from "vitest";
import { ConnectorSetupReplies } from "./setup";
import { settings } from "../../../tests/renderer/fixture";
import type { ProductConfigurationResult } from "../../../src/pkg/product-settings/contract";

const identity = {
  operationId: "465a9d2b-2080-4324-8d68-190efb462e01",
};
function harness() {
  return {
    fail: (
      error: Extract<ProductConfigurationResult, { ok: false }>["error"],
    ): ProductConfigurationResult => ({
      ok: false,
      error,
      snapshot: { status: "ready", settings: settings() },
    }),
  };
}

describe("original host IPC reply retention", () => {
  it.each(["known", "unknown"])(
    "joins original %s across repeated IPC and protects retained result bytes",
    async (outcome) => {
      const replies = new ConnectorSetupReplies(),
        h = harness();
      const dispatch = vi.fn(async () =>
        h.fail(
          outcome === "unknown"
            ? "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"
            : "CONNECTOR_START_FAILED",
        ),
      );
      const refuse = vi.fn(async () =>
        h.fail("CONNECTOR_SETUP_BINDING_CHANGED"),
      );
      const first = replies.run(
        identity.operationId,
        "digest",
        dispatch,
        refuse,
      );
      const second = replies.run(
        identity.operationId,
        "digest",
        dispatch,
        refuse,
      );
      const result = await first;
      expect(await second).toEqual(result);
      result.snapshot = { status: "error", error: "SETTINGS_READ_FAILED" };
      expect(
        (await replies.run(identity.operationId, "digest", dispatch, refuse))
          .snapshot.status,
      ).toBe("ready");
      expect(dispatch).toHaveBeenCalledTimes(1);
      expect(refuse).not.toHaveBeenCalled();
      await replies.run(
        identity.operationId,
        "different-digest",
        dispatch,
        refuse,
      );
      expect(dispatch).toHaveBeenCalledTimes(1);
      expect(refuse).toHaveBeenCalledWith("CONNECTOR_SETUP_BINDING_CHANGED");
    },
  );
  it("keeps a lost original dispatch unknown without retry", async () => {
    const replies = new ConnectorSetupReplies(),
      h = harness();
    const dispatch = vi.fn(async () => {
      throw Error("lost reply");
    });
    const refuse = async () => h.fail("CONNECTOR_START_FAILED");
    for (let i = 0; i < 2; i++)
      await expect(
        replies.run(identity.operationId, "digest", dispatch, refuse),
      ).rejects.toThrow("lost reply");
    expect(dispatch).toHaveBeenCalledTimes(1);
  });
  it("refuses bounded exhaustion without evicting the first unknown", async () => {
    const replies = new ConnectorSetupReplies(),
      h = harness();
    const dispatch = vi.fn(async () =>
      h.fail("CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"),
    );
    const refuse = vi.fn(async () => h.fail("CONNECTOR_START_FAILED"));
    for (let i = 0; i < 1024; i++)
      await replies.run(String(i), "digest", dispatch, refuse);
    await replies.run("full", "digest", dispatch, refuse);
    expect(dispatch).toHaveBeenCalledTimes(1024);
    expect(refuse).toHaveBeenCalledWith("CONNECTOR_START_FAILED");
    await replies.run("0", "digest", dispatch, refuse);
    expect(dispatch).toHaveBeenCalledTimes(1024);
  });
});
