// What the page says a command it sent came to.
import { folderRefusal } from "../../computer/folder/refusals";
import { everyStepRefusal } from "../../computer/settings/refusals";
import { writtenRefusal } from "../../command/feedback/words";
import type { Intent } from "../../contract/intent";

/** Said after a check of the connection; `at` is when its answer was read. */
export function checkOutcome(result: Intent, at: Date): string {
  return result.state === "applied"
    ? `Connection check finished at ${at.toLocaleTimeString()}.`
    : result.state === "unknown"
      ? "The check has no confirmed result. Review Unresolved actions."
      : (everyStepRefusal(result) ??
        writtenRefusal(result) ??
        "The check could not finish. Review Setup.");
}

/** Said after keeping the saved settings; null where they were kept. */
export function keepOutcome(result: Intent): string | null {
  if (result.state === "applied") return null;
  return result.state === "unknown"
    ? "Farol could not confirm that."
    : (everyStepRefusal(result) ??
        folderRefusal(result) ??
        "Farol did not take that. Open Setup and look at the folders.");
}
