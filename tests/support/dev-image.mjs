// Where the application that `task dev` starts lies. Only this image is a whole
// package: the build beside it refuses to start. Importing this builds nothing.
import assert from "node:assert/strict";
import path from "node:path";
import { readPreparedDevCore } from "../../tooling/dev-core-resources.mjs";
import { DEV_CORE_EXECUTABLE_SUFFIX } from "../../tooling/dev-runtime.mjs";

export function devImage(root) {
  return {
    buildRoot: path.join(root, "_output/dev-core/Contents/Resources/app"),
    executable: root + DEV_CORE_EXECUTABLE_SUFFIX,
  };
}

/**
 * Proves the whole image before a start and after a run: its receipt, sealed
 * resources, embedded runtime and signature, and that it holds this build.
 */
export async function qualifyDevImage(root, buildId) {
  const image = await readPreparedDevCore(root);
  assert.equal(image.executable, devImage(root).executable, "DEV_IMAGE_MOVED");
  assert.equal(image.buildId, buildId, "DEV_IMAGE_HOLDS_ANOTHER_BUILD");
  return image;
}
