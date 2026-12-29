import { it, expect, vi } from "vitest";
import { ModelBridge } from "./model";
import type { Client } from "../client";

it.each(["ok", "crossed", "lost", "invalid", "partial", "repeated"])(
  "sends one empty effect and checks the receipt (%s)",
  async (mode) => {
    const context = { profileId: "profile", backendGeneration: "generation" };
    const data = {
      status: "done",
      providerBlockRestored: true,
      providerSelectionRestored: false,
    };
    const request = vi.fn(
      async (
        _method: string,
        _body: unknown,
        options: { id: string; operationId: string },
      ) => {
        if (mode === "lost") throw new Error("lost");
        return {
          context,
          requestId: options.id,
          operationId: mode === "crossed" ? "other" : options.operationId,
          status: mode === "repeated" ? "unknown" : "ok",
          data:
            mode === "partial"
              ? { status: "done" }
              : mode === "invalid"
                ? { ...data, path: "/unexpected" }
                : data,
        };
      },
    );
    const bridge = new ModelBridge({
      request,
      verifiedContext: context,
    } as unknown as Client);
    if (mode === "ok") await expect(bridge.rollback()).resolves.toEqual(data);
    else await expect(bridge.rollback()).rejects.toThrow();
    expect(request).toHaveBeenCalledExactlyOnceWith(
      "task.model.rollback",
      {},
      expect.objectContaining({ operationId: expect.any(String) }),
    );
  },
);
