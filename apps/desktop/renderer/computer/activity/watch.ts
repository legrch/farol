import type { Change } from "../../kit/change";
import { list, type Log } from "./list";

const readEveryMs = 1500;

/** Reads the log now and then again, until it is told to stop. */
export function watchLog(
  log: Log,
  closed: () => boolean,
  publish: (change: Change) => void,
): () => void {
  const read = list(log, closed, publish);
  void read();
  // A window nobody can see needs no refresh; it reads again once shown.
  const seen = () => {
    if (document.visibilityState !== "hidden") void read();
  };
  const timer = setInterval(seen, readEveryMs);
  document.addEventListener("visibilitychange", seen);
  return () => {
    clearInterval(timer);
    document.removeEventListener("visibilitychange", seen);
  };
}
