import fs from "node:fs";
import path from "node:path";
import { expect, it } from "vitest";

// The bundler writes the path of each source file into the bundle, and
// tooling/prepare-release-archive.py refuses a package that holds what looks
// like a path of somebody's home. That check runs only when a package is built,
// so a folder of such a name is refused here.
const homePath = /(?:^|\/)(?:Users|home)\/[^/]+|\/var\/folders\//;

it("names no bundled source file like a path of somebody's home", () => {
  const named = ["apps/desktop", "src"]
    .flatMap((root) =>
      fs
        .readdirSync(root, { recursive: true, withFileTypes: true })
        .filter((entry) => entry.isFile())
        .map((entry) => path.posix.join(entry.parentPath, entry.name)),
    )
    .filter((file) => homePath.test(file));
  expect(named).toEqual([]);
  expect(homePath.test("apps/desktop/renderer/pages/home/home.tsx")).toBe(true);
});
