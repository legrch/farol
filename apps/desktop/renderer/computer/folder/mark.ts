// The saved mark of an unknown file outcome, which Farol's own check settles.
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Intent } from "../../contract/intent";
import { dependencyFences } from "../../command/admission/fences";

// The only unknown outcome is the saved file mark, which Farol settles itself,
// so the window asks the owner nothing about it.
export function onlyFileMark(
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
) {
  const fences = (settling: boolean) =>
    dependencyFences(snapshot, "computer", local, false, false, settling)
      .unknown;
  return fences(false) && !fences(true);
}

// What Farol's own check of that mark is doing, as its owner says it.
export function folderCheck(snapshot: WindowSnapshot) {
  const configuration = snapshot.configuration;
  const check =
    configuration?.status === "ready" ? configuration.folderCheck : undefined;
  return check === "waiting" ? "checking" : check;
}
