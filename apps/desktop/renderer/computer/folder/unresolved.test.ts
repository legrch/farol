import { expect, it } from "vitest";
import type { WindowSnapshot } from "../../contract/snapshot";
import { initial } from "../../window/snapshot";
import { editRows } from "./unresolved";

const edited = (
  pending: string | null,
  delivery: string | null,
  change: Partial<WindowSnapshot> = {},
) =>
  ({
    ...initial,
    workspaceEditDelivery: delivery,
    configuration: {
      status: "ready",
      settings: {
        computer: { pendingEdit: pending ? { operationId: pending } : null },
      },
    },
    ...change,
  }) as unknown as WindowSnapshot;

it("names one edit once, and what it still waits for", () => {
  expect(editRows(edited(null, null))).toEqual([]);
  expect(editRows(edited("one", "one"))).toMatchObject([
    {
      id: "workspace-edit:one",
      state: "pending",
      cause: expect.stringContaining("waiting for delivery acknowledgement"),
    },
  ]);
  expect(editRows(edited("one", "two")).map((row) => row.id)).toEqual([
    "workspace-edit:one",
    "workspace-edit:two",
  ]);
});

it("offers no reading while the engine is down", () => {
  expect(editRows(edited("one", null))[0]?.cause).toContain("Read its result");
  expect(editRows(edited("one", null, { engine: "stopped" }))[0]?.cause).toBe(
    "An existing workspace edit has no confirmed result.",
  );
});
