import { expect, it, vi } from "vitest";
import {
  storedPage,
  storedReply,
  storedSummary,
} from "../../../../../tests/fixtures/recovery-archive";
import { reads } from "./reads";

const context = { profileId: "profile", backendGeneration: "current" };

it("asks each operation of the session and the bridge it was given", async () => {
  const session = { open: () => ({ context, superseded: () => false }) };
  const send = vi.fn(async ({ query }: { query: { kind: string } }) => ({
    context,
    result: {
      status: "ok",
      data:
        query.kind === "archive-list"
          ? { kind: "archive-list", after: "", ...storedPage() }
          : { kind: "archive-read", ...storedReply() },
    },
  }));
  const archive = reads(session, send);
  const { key, digest } = storedSummary();
  expect((await archive.list("")).entries).toHaveLength(1);
  expect((await archive.read(key, digest)).summary.key).toBe(key);
  expect(send.mock.calls.map(([request]) => request.query)).toEqual([
    { kind: "archive-list", after: "" },
    { kind: "archive-read", key, digest },
  ]);
});
