// Where the application that `task dev` starts lies. Only this image is a whole
// package: the build beside it refuses to start. Importing this builds nothing.
import path from "node:path";
import { DEV_CORE_EXECUTABLE_SUFFIX } from "../../tooling/dev-runtime.mjs";

export function devImage(root) {
  return {
    buildRoot: path.join(root, "_output/dev-core/Contents/Resources/app"),
    executable: root + DEV_CORE_EXECUTABLE_SUFFIX,
  };
}
