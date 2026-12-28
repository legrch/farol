import { expect, it } from "vitest";
import type { WindowSnapshot } from "../contract/snapshot";
import { initial } from "../window/snapshot";
import { setupRows } from "./unresolved";

it("reports Farol's check of an unknown file outcome, then the folder's failure, without asking the owner to look", () => {
  // The window takes the owner's word, whatever the folders hold.
  const marked = (folderCheck?: string) =>
    ({
      ...initial,
      configuration: {
        status: "ready",
        folderCheck,
        settings: {
          setup: { computer: { outcomeUnknown: true } },
          computer: { pendingEdit: null, workspaces: [{ accessCheck: {} }] },
          connectors: { secureMcp: { runtime: null } },
        },
      },
    }) as unknown as WindowSnapshot;
  const rows = (check?: string) =>
    setupRows(marked(check)).map(({ state, cause }) => ({
      state,
      cause,
    }));
  for (const check of ["checking", "waiting"])
    expect(rows(check)).toEqual([
      { state: "pending", cause: "Farol is checking folder access." },
    ]);
  for (const check of ["failed", undefined])
    expect(rows(check)).toEqual([
      {
        state: "unknown",
        cause: "Workspace access has not passed its check.",
      },
    ]);
  expect(rows("stop-unconfirmed")).toEqual([
    {
      state: "unknown",
      cause:
        "The connection stop is not confirmed, so folder access is not checked.",
    },
  ]);
});

it("asks to refresh for another step only while the engine runs", () => {
  const lost = (engine?: "stopped") =>
    ({
      ...initial,
      engine,
      configuration: {
        status: "ready",
        settings: { setup: { chatgpt: { outcomeUnknown: true } } },
      },
    }) as unknown as WindowSnapshot;
  expect(setupRows(lost())).toMatchObject([
    {
      id: "setup:chatgpt",
      label: "ChatGPT sign-in",
      cause: expect.stringContaining("Refresh status"),
    },
  ]);
  expect(setupRows(lost("stopped"))[0]?.cause).toBe(
    "The saved setup check has no confirmed outcome.",
  );
  expect(setupRows(initial)).toEqual([]);
});
