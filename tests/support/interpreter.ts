import { fileURLToPath } from "node:url";

// The interpreter a test hands the native Computer client in place of the
// attested Apple one. Linux has no `renameatx_np`, so it gets the stand-in
// that runs the same helper bytes over `renameat2`.
export const helperInterpreter =
  process.platform === "linux"
    ? fileURLToPath(new URL("./linuxhelper.py", import.meta.url))
    : "/usr/bin/python3";
