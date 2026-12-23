import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import {
  CONNECTOR_VERIFICATION_RECEIPT_BASENAME,
  readConnectorVerificationReceipt,
} from "./receipt";

const roots: string[] = [];

afterEach(async () => {
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

async function receiptRoot(): Promise<string> {
  const root = await fs.mkdtemp(
    path.join(os.tmpdir(), "farol-connector-receipt-"),
  );
  roots.push(root);
  return path.join(root, "private");
}

describe("connector verification receipt", () => {
  it("does not create or repair a root during a bounded read-only probe", async () => {
    const root = await receiptRoot();
    await expect(
      readConnectorVerificationReceipt(root, { readOnly: true }),
    ).resolves.toBeNull();
    await expect(fs.stat(root)).rejects.toMatchObject({ code: "ENOENT" });

    await fs.mkdir(root, { mode: 0o700 });
    // Create the deliberately unsafe fixture explicitly: the caller's umask
    // may otherwise turn mkdir(0755) into a safe 0700 directory.
    await fs.chmod(root, 0o755);
    expect((await fs.stat(root)).mode & 0o777).toBe(0o755);
    await expect(
      readConnectorVerificationReceipt(root, { readOnly: true }),
    ).rejects.toThrow("CONNECTOR_VERIFICATION_RECEIPT_UNSAFE");
    expect((await fs.stat(root)).mode & 0o777).toBe(0o755);
  });

  it("reads a private receipt an older version wrote, and only a private one", async () => {
    const root = await receiptRoot();
    const receipt = {
      schema: 1,
      challengeSha256: "a".repeat(64),
      ownerId: "owner-desktop",
      sessionId: "session-route-a",
      taskId: "task-route-a",
      taskEpoch: 7,
      participantId: "main-route-a",
      turnId: "turn-route-a",
      generation: 7,
      callIdSha256: "b".repeat(64),
      workspaceId: "00000000-0000-4000-8000-000000000003",
      operation: "workspace.list",
      entryCount: 4,
      truncated: false,
      recordedAt: "2026-09-16T00:00:00.000Z",
    };
    const target = path.join(root, CONNECTOR_VERIFICATION_RECEIPT_BASENAME);
    await fs.mkdir(root, { mode: 0o700 });
    await fs.writeFile(target, JSON.stringify(receipt), { mode: 0o600 });

    await expect(readConnectorVerificationReceipt(root)).resolves.toEqual(
      receipt,
    );

    await fs.chmod(target, 0o644);
    await expect(readConnectorVerificationReceipt(root)).rejects.toThrow(
      "CONNECTOR_VERIFICATION_RECEIPT_UNSAFE",
    );
  });
});
