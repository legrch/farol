import { unresolvedStageCodes } from "../modules/release/contract/installed";

const messages: Readonly<Record<string, string>> = {
  UPDATE_CONNECTOR_ACTIVE:
    "Disconnect the active connector in Connection before restarting.",
  UPDATE_TASK_ROUTE_NEEDS_DRAIN:
    "Wait for the current task to finish before restarting.",
  UPDATE_BROWSER_OPEN:
    "Close open ChatGPT tabs before restarting so browser work is not interrupted.",
  UPDATE_BROWSER_BUSY:
    "Wait for the active ChatGPT response, check or voice session to finish before restarting.",
  UPDATE_BROWSER_DRAFT:
    "Send or clear the unsent ChatGPT draft and attachments before restarting.",
  UPDATE_BROWSER_STATE_UNKNOWN:
    "Farol could not confirm that ChatGPT is idle. Installation has not started. Keep your current work and review this result in Diagnostics. Do not retry this update action until the unknown state is resolved.",
  UPDATE_BROWSER_RELEASE_UNCONFIRMED:
    "Farol could not confirm that ChatGPT resumed. Quit Farol and reopen it before updating.",
  UPDATE_WORK_PENDING:
    "Farol could not confirm that current work has stopped. Installation has not started. Review Activity before trying again.",
  UPDATE_DISK_FULL:
    "The disk is full, so Farol could not check the downloaded update. Free disk space, then quit and reopen Farol.",
  UPDATE_WORK_DRAIN_UNCONFIRMED:
    "Farol could not confirm that local work has finished. Review its current result before restarting.",
  UPDATE_HELPER_GO_CORE_REQUIRED:
    "This Farol build can’t update itself any more. Install the current Farol build manually.",
  UPDATE_BASELINE_ADOPTION_REQUIRED:
    "This copy of Farol isn’t a published release, so it can’t update itself. Download Farol from its releases page.",
  UPDATE_ADOPTION_RELEASE_NOT_FOUND:
    "This copy of Farol isn’t a published release, so it can’t update itself. Download Farol from its releases page.",
  UPDATE_ADOPTION_TREE_MISMATCH:
    "This copy of Farol doesn’t match its published release. Download it again.",
  UPDATE_ADOPTION_NETWORK_FAILURE:
    "Farol couldn’t check its release. Check your connection and try again.",
  UPDATE_RELEASE_FORMAT_NEWER:
    "A newer Farol is available that this version can’t install by itself. Download it from the releases page.",
  UPDATE_STATE_UNREADABLE: "Farol couldn’t read its update status.",
  UPDATE_VERIFICATION_RECOVERY_REQUIRED:
    "An earlier package check did not finish. Its files are saved. Review Diagnostics to recover that check before updating.",
  UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED:
    "Farol could not confirm that an interrupted update download left no unfinished package check. Its files are kept. Review Diagnostics before updating again; do not repeat the download.",
  UPDATE_DOWNLOAD_STAGE_CHANGED:
    "The folder of an interrupted update download changed while Farol was cleaning it up. Nothing was deleted. Review Diagnostics before updating again.",
  UPDATE_DOWNLOAD_STAGE_DISPLACED:
    "Farol moved an interrupted update download aside to clean it up and could not put it back. Its files are kept. Review Diagnostics before updating again.",
  UPDATE_WORK_DRAIN_UNCONFIRMED:
    "Farol could not confirm that local work has finished. Review its current result before restarting.",
  UPDATE_HELPER_GO_CORE_REQUIRED:
    "This Farol build can’t update itself any more. Install the current Farol build manually.",
  UPDATE_BASELINE_ADOPTION_REQUIRED:
    "This copy of Farol isn’t a published release, so it can’t update itself. Download Farol from its releases page.",
  UPDATE_ADOPTION_RELEASE_NOT_FOUND:
    "This copy of Farol isn’t a published release, so it can’t update itself. Download Farol from its releases page.",
  UPDATE_ADOPTION_TREE_MISMATCH:
    "This copy of Farol doesn’t match its published release. Download it again.",
  UPDATE_ADOPTION_NETWORK_FAILURE:
    "Farol couldn’t check its release. Check your connection and try again.",
  UPDATE_RELEASE_FORMAT_NEWER:
    "A newer Farol is available that this version can’t install by itself. Download it from the releases page.",
  UPDATE_STATE_UNREADABLE: "Farol couldn’t read its update status.",
  UPDATE_VERIFICATION_RECOVERY_REQUIRED:
    "An earlier package check did not finish. Its files are saved. Review Diagnostics to recover that check before updating.",
  UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED:
    "Farol could not confirm that an interrupted update download left no unfinished package check. Its files are kept. Review Diagnostics before updating again; do not repeat the download.",
  UPDATE_DOWNLOAD_STAGE_CHANGED:
    "The folder of an interrupted update download changed while Farol was cleaning it up. Nothing was deleted. Review Diagnostics before updating again.",
  UPDATE_DOWNLOAD_STAGE_DISPLACED:
    "Farol moved an interrupted update download aside to clean it up and could not put it back. Its files are kept. Review Diagnostics before updating again.",
};

// Why a check or a download stopped, each with its one next step. Nothing was
// installed: these are said only of a result that needs no recovery.
const stopped: Readonly<Record<string, string>> = {
  UPDATE_INTERRUPTED:
    "The connection to GitHub stopped before Farol had everything, so nothing was installed. Check for updates again.",
  UPDATE_DOWNLOAD_TIMED_OUT:
    "The download ran past Farol’s 15 minute limit, so it was stopped and nothing was installed. Check for updates again on a faster connection.",
  UPDATE_RELEASE_WITHDRAWN:
    "GitHub no longer has this release’s files, so nothing was installed. Check for updates again to see the current release.",
  UPDATE_CHECKSUM_MISMATCH:
    "The downloaded file did not match the published release, so it was removed and not installed. Check for updates to download it again.",
  UPDATE_DISK_FULL:
    "The disk is full, so the update could not be downloaded and prepared. Nothing was installed. Free disk space, then check for updates again.",
  UPDATE_ADOPTION_RELEASE_WITHDRAWN:
    "GitHub no longer has this version’s release file, so Farol couldn’t check this copy. Download Farol from its releases page.",
};

// GitHub's limit names the time it ends, when GitHub gave one.
const limited: Readonly<Record<string, string>> = {
  UPDATE_RATE_LIMITED: "GitHub is limiting requests, so nothing was installed.",
  UPDATE_ADOPTION_RATE_LIMITED:
    "GitHub is limiting requests, so Farol couldn’t check its release.",
};

function checkAgain(retryAt: number | undefined): string {
  if (retryAt === undefined) return "Check for updates again in a few minutes.";
  const time = new Date(retryAt).toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
  });
  return `Check for updates again after ${time}.`;
}

const stageRecoveryCodes: ReadonlySet<string> = new Set(unresolvedStageCodes);

// These failures carry their own guidance, not the generic copy: first-launch
// adoption failures and a newer release format this version cannot read.
const adoptionResultCodes: ReadonlySet<string> = new Set([
  "UPDATE_ADOPTION_RELEASE_NOT_FOUND",
  "UPDATE_BASELINE_ADOPTION_REQUIRED",
  "UPDATE_ADOPTION_TREE_MISMATCH",
  "UPDATE_ADOPTION_NETWORK_FAILURE",
  "UPDATE_RELEASE_FORMAT_NEWER",
]);

export function updateBlockMessage(
  code: string,
  fallback = "Farol can’t restart safely yet. Review active work and Diagnostics before updating.",
): string {
  return messages[code] ?? fallback;
}

/** A failure projection is not evidence that the installed slot changed. */
export function updateResultMessage(
  phase: "failed" | "unavailable",
  recoveryRequired = false,
  code?: string,
  retryAt?: number,
): string {
  if (phase === "unavailable")
    return "Farol cannot confirm update availability in this session. Review Diagnostics before another check.";
  if (code === "UPDATE_NETWORK_FAILURE")
    return "Farol couldn't get update data from GitHub. Check your connection before trying again.";
  if (code === "UPDATE_VERIFICATION_RECOVERY_REQUIRED") return messages[code]!;
  if (code !== undefined && stageRecoveryCodes.has(code))
    return messages[code]!;
  if (code !== undefined && adoptionResultCodes.has(code))
    return messages[code]!;
  if (!recoveryRequired && code !== undefined) {
    if (limited[code]) return `${limited[code]} ${checkAgain(retryAt)}`;
    if (stopped[code]) return stopped[code];
  }
  // Recovery verifies the retained package again, at the next start.
  if (code === "UPDATE_DISK_FULL") return messages[code]!;
  return recoveryRequired
    ? "The update result needs recovery. Check Diagnostics and the installed version before another update action."
    : "The update did not finish. Check Diagnostics and the installed version before trying again.";
}
