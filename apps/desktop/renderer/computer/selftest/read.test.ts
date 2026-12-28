import { expect, it, vi } from "vitest";
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import { read } from "./read";

const selection = {
  operationId: "e0b07fee-f300-46c6-a6e0-33a31aa25639",
  workspaceId: "ws",
  computerGeneration: "1",
  planVersion: "2" as const,
};
const other = {
  ...selection,
  operationId: "44444444-4444-4444-8444-444444444444",
};
const current = () => false;
function fixture(reply: unknown) {
  const selfTest = vi.fn(async (_command: unknown) => reply);
  return { facade: { selfTest } as unknown as RendererFacade, selfTest };
}
const history = (over: object = {}) => ({
  ok: true,
  kind: "history",
  history: {
    markers: [],
    records: [{ selection, phase: "completed" }],
    unresolved: [other],
    pending: other,
    ...over,
  },
});

it("reads the record once, each operation in it once", async () => {
  const f = fixture(history());
  expect(await read(f.facade, "ws", undefined, current)).toEqual({
    kind: "history",
    records: [
      { selection, phase: "completed" },
      { selection: other, phase: "outcome_unknown" },
    ],
  });
  expect(f.selfTest.mock.calls).toEqual([
    [{ kind: "history", workspaceId: "ws" }],
  ]);
});

it.each([
  [
    "another kind",
    { ok: true, kind: "start", observation: { selection, state: "unknown" } },
    undefined,
  ],
  ["a refusal", { ok: false, code: "SELF_TEST_UNAVAILABLE" }, undefined],
  [
    "another workspace's marker",
    history({
      markers: [
        {
          selection: { ...selection, workspaceId: "else" },
          phase: "settled",
        },
      ],
    }),
    undefined,
  ],
  [
    "another selection's result",
    {
      ok: true,
      kind: "observe",
      observation: { selection: other, state: "unknown" },
    },
    selection,
  ],
])("takes nothing from %s", async (_name, reply, asked) => {
  const f = fixture(reply);
  expect(await read(f.facade, "ws", asked, current)).toEqual({
    kind: "unavailable",
  });
});

it("drops an answer the place has moved past, lost or not", async () => {
  const f = fixture(history());
  expect(await read(f.facade, "ws", undefined, () => true)).toEqual({
    kind: "superseded",
  });
  f.selfTest.mockRejectedValueOnce(new Error("lost"));
  expect(await read(f.facade, "ws", undefined, () => true)).toEqual({
    kind: "superseded",
  });
});
