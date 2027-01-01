import { createHash } from "node:crypto";
import { expect, it } from "vitest";
import { validate } from "../../apps/desktop/engine/bridge/wire.ts";

// The wire alone, on every platform. That Go gives the digest of the real file
// is proven by tests/engine/content_test.go, and the two together over a pipe,
// on macOS only, by computer-core.test.ts.
const text = "A🌊éZ\n";
const file = createHash("sha256").update(text).digest("hex");
const part = {
  ownerId: "owner",
  sessionId: "session",
  taskId: "task",
  taskEpoch: "1",
  participantId: "participant",
  turnId: "turn",
  generation: "1",
  callId: "call",
  workspaceId: "workspace",
  relativePath: "note.md",
  text: "éZ",
  bytes: "3",
  sha256: "",
  fileSha256: file,
  page: { offset: "5", size: "9", nextOffset: "8" },
};

it("takes a part of a file with the digest of the whole file", () => {
  expect(validate("ComputerReadResponse", part)).toBe(true);
});

it.each(["", file.slice(1), file.toUpperCase()])(
  "refuses %j as the digest of the whole file",
  (fileSha256) => {
    expect(validate("ComputerReadResponse", { ...part, fileSha256 })).toBe(
      false,
    );
  },
);
