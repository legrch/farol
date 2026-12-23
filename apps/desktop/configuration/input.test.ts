import { describe, expect, it } from "vitest";

import type { ProductSettings } from "../../../src/pkg/product-settings/contract";
import * as input from "./input";
import * as productConfiguration from "./product";

describe("configuration input re-exports", () => {
  it("serves the same values from product-configuration", () => {
    expect(productConfiguration.WORKSPACE_DRIFT_NEEDS_ACTION).toBe(
      input.WORKSPACE_DRIFT_NEEDS_ACTION,
    );
    expect(productConfiguration.workspaceCheckEvidence).toBe(
      input.workspaceCheckEvidence,
    );
  });
});

describe("workspace check evidence", () => {
  const settings = (
    workspaces: unknown[],
    verified?: unknown,
  ): ProductSettings =>
    ({
      computer: { workspaces },
      setup: { computer: verified === undefined ? {} : { verified } },
    }) as unknown as ProductSettings;

  it("names the drift action", () => {
    expect(input.WORKSPACE_DRIFT_NEEDS_ACTION).toContain("Check each folder");
  });

  it("combines the folder check with the Computer verification", () => {
    const evidence = input.workspaceCheckEvidence(
      settings([{ workspaceId: "w1", accessCheck: { ok: 1 } }], { v: 2 }),
      "w1",
    );
    expect(JSON.parse(evidence)).toEqual({
      accessCheck: { ok: 1 },
      verified: { v: 2 },
    });
  });

  it("uses null for a missing folder, check or verification", () => {
    expect(
      input.workspaceCheckEvidence(settings([{ workspaceId: "w1" }]), "w1"),
    ).toBe('{"accessCheck":null,"verified":null}');
    expect(input.workspaceCheckEvidence(settings([]), "missing")).toBe(
      '{"accessCheck":null,"verified":null}',
    );
  });

  it("changes when either input changes", () => {
    const a = input.workspaceCheckEvidence(
      settings([{ workspaceId: "w1", accessCheck: 1 }], 1),
      "w1",
    );
    expect(
      input.workspaceCheckEvidence(
        settings([{ workspaceId: "w1", accessCheck: 2 }], 1),
        "w1",
      ),
    ).not.toBe(a);
    expect(
      input.workspaceCheckEvidence(
        settings([{ workspaceId: "w1", accessCheck: 1 }], 2),
        "w1",
      ),
    ).not.toBe(a);
  });
});
