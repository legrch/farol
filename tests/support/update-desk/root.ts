// The disposable machine a process of the update suite runs in: the nearest
// folder above its own file that holds desk.json. The bundles of one build are
// the same on every machine, so they find it at run time.
import { existsSync } from "node:fs";
import path from "node:path";

export function deskRoot(from: string): string {
  for (let at = from; at !== path.dirname(at); at = path.dirname(at))
    if (existsSync(path.join(at, "desk.json"))) return at;
  throw new Error("update desk outside a disposable tree");
}
