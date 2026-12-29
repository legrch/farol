import { mkdtemp, rm } from "node:fs/promises";
import * as fs from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { expect, it } from "vitest";
import { treeDigest } from "../../tooling/artifact-digest.mjs";
import fixture from "../fixtures/installed-image-tree.json" with { type: "json" };

// Go rechecks the private copy of the installed image against the digest that
// this code authenticates; apps/engine/modules/computer/infra/peers/image builds the same
// tree and expects the same digest.
it("digests the recorded image tree as recorded", async () => {
  const root = await mkdtemp(path.join(tmpdir(), "farol-image-tree-"));
  try {
    for (const entry of fixture.entries) {
      const name = path.join(root, entry.path);
      if ("link" in entry) {
        await fs.symlink(entry.link, name);
        // A link's mode follows the umask on macOS and is 777 on Linux.
        if (process.platform === "darwin") await fs.lchmod(name, 0o777);
        continue;
      }
      if ("text" in entry) await fs.writeFile(name, entry.text);
      else await fs.mkdir(name);
      await fs.chmod(name, parseInt(entry.mode, 8));
    }
    expect(await treeDigest(root)).toBe(fixture.digest);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
