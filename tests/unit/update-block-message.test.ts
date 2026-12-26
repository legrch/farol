import { describe, expect, it } from "vitest";
import {
  updateBlockMessage,
  updateHoldMessage,
  updateResultMessage,
} from "../../src/ui/update-block-message";
import {
  unresolvedStageCodes,
  updateOutcomeUnresolved,
} from "../../src/modules/release/contract/installed";
import {
  unresolvedStageCodes as domainStageCodes,
  updateOutcomeUnresolved as domainUnresolved,
} from "../../src/modules/release/domain/installed";

describe("update block messages", () => {
  it("tells the owner a build without the Go core cannot update itself", () => {
    const message = updateBlockMessage("UPDATE_HELPER_GO_CORE_REQUIRED");
    expect(message).toMatch(/can.t update itself/u);
    expect(message).toMatch(/Install the current Farol build manually/u);
    expect(message).not.toBe(updateBlockMessage("UPDATE_UNKNOWN_CODE"));
  });

  it("says that a helper which did not start changed nothing", () => {
    expect(updateBlockMessage("UPDATE_HELPER_NOT_STARTED")).toBe(
      "Nothing was installed or changed, and the downloaded update is kept.",
    );
  });

  it("tells a recipient of an unpublished copy where to get Farol", () => {
    for (const code of [
      "UPDATE_BASELINE_ADOPTION_REQUIRED",
      "UPDATE_ADOPTION_RELEASE_NOT_FOUND",
    ])
      expect(updateBlockMessage(code)).toBe(
        "This copy of Farol isn’t a published release, so it can’t update itself. Download Farol from its releases page.",
      );
  });

  it("tells a recipient of a mismatched copy to download it again", () => {
    expect(updateBlockMessage("UPDATE_ADOPTION_TREE_MISMATCH")).toBe(
      "This copy of Farol doesn’t match its published release. Download it again.",
    );
  });

  it("asks for a connection check when the release could not be reached", () => {
    expect(updateBlockMessage("UPDATE_ADOPTION_NETWORK_FAILURE")).toMatch(
      /Check your connection/u,
    );
  });

  it.each([
    "UPDATE_ADOPTION_RELEASE_NOT_FOUND",
    "UPDATE_BASELINE_ADOPTION_REQUIRED",
    "UPDATE_ADOPTION_TREE_MISMATCH",
    "UPDATE_ADOPTION_NETWORK_FAILURE",
  ])(
    "shows the specific guidance for a failed %s result, not the generic copy",
    (code) => {
      expect(updateResultMessage("failed", false, code)).toBe(
        updateBlockMessage(code),
      );
      expect(updateResultMessage("failed", false, code)).not.toMatch(
        /did not finish/u,
      );
    },
  );

  it("keeps the generic result copy for every other code", () => {
    expect(updateResultMessage("failed", false, "UPDATE_FAILED")).toMatch(
      /did not finish/u,
    );
    expect(
      updateResultMessage("failed", false, "UPDATE_ADOPTION_RELEASE_MISMATCH"),
    ).toMatch(/did not finish/u);
    expect(
      updateResultMessage("failed", true, "UPDATE_ADOPTION_TREE_MISMATCH"),
    ).toBe(updateBlockMessage("UPDATE_ADOPTION_TREE_MISMATCH"));
    expect(
      updateResultMessage(
        "unavailable",
        false,
        "UPDATE_ADOPTION_TREE_MISMATCH",
      ),
    ).toMatch(/cannot confirm update availability/u);
  });

  it.each([
    [
      false,
      "Farol could not confirm the update result. Quit Farol and open it again before updating.",
    ],
    [
      true,
      "The update result needs recovery. Farol checks it again the next time it starts.",
    ],
  ])(
    "never asks to repeat an unresolved result, recovery required: %s",
    (recovery, said) => {
      expect(
        updateResultMessage("failed", recovery, "UPDATE_HANDOFF_UNKNOWN"),
      ).toBe(said);
    },
  );

  // The engine decides updates, so without it only another copy helps.
  it("names the way out where updates have no engine", () => {
    const message = updateResultMessage(
      "unavailable",
      false,
      "UPDATE_RESTART_REQUIRED",
    );
    expect(message).toBe(updateBlockMessage("UPDATE_RESTART_REQUIRED"));
    expect(message).toMatch(/need Farol’s engine/u);
    expect(message).toMatch(/Quit Farol and open it again/u);
    expect(message).toMatch(/releases page/u);
  });

  it("tells the owner a newer Farol needs a manual download", () => {
    const message = updateBlockMessage("UPDATE_RELEASE_FORMAT_NEWER");
    expect(message).toBe(
      "A newer Farol is available that this version can’t install by itself. Download it from the releases page.",
    );
    expect(
      updateResultMessage("failed", false, "UPDATE_RELEASE_FORMAT_NEWER"),
    ).toBe(message);
    expect(
      updateResultMessage("failed", true, "UPDATE_RELEASE_FORMAT_NEWER"),
    ).toBe(message);
    expect(
      updateResultMessage("failed", false, "UPDATE_RELEASE_FORMAT_NEWER"),
    ).not.toMatch(/did not finish/u);
    expect(
      updateResultMessage("unavailable", false, "UPDATE_RELEASE_FORMAT_NEWER"),
    ).toMatch(/cannot confirm update availability/u);
  });
});

describe("interrupted download recovery outcomes", () => {
  const codes = [
    "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
    "UPDATE_DOWNLOAD_STAGE_CHANGED",
    "UPDATE_DOWNLOAD_STAGE_DISPLACED",
  ];
  it.each(codes)(
    "gives %s its own guidance, kept files and no retry",
    (code) => {
      const message = updateResultMessage("failed", true, code);
      expect(message).toBe(updateBlockMessage(code));
      expect(message).toMatch(
        /Farol checks (it|them) again the next time it starts/u,
      );
      expect(message).not.toMatch(/did not finish/u);
      expect(message).not.toBe(updateResultMessage("failed", true, "UPDATE_X"));
    },
  );
  it.each(codes)("treats %s as an unresolved outcome", (code) => {
    expect(updateOutcomeUnresolved(code)).toBe(true);
  });
  it("keeps recognizing every UNKNOWN code and nothing plain", () => {
    expect(updateOutcomeUnresolved("UPDATE_STAGING_OUTCOME_UNKNOWN")).toBe(
      true,
    );
    expect(updateOutcomeUnresolved("UPDATE_READY_COMMIT_UNKNOWN")).toBe(true);
    expect(updateOutcomeUnresolved("UPDATE_DOWNLOAD_INTERRUPTED")).toBe(false);
    expect(updateOutcomeUnresolved("UPDATE_NETWORK_FAILURE")).toBe(false);
  });
});

describe("the one predicate for an unresolved update outcome", () => {
  it("is mirrored by the contract every layer above the module imports", () => {
    expect(unresolvedStageCodes).toEqual(domainStageCodes);
    for (const code of [
      ...unresolvedStageCodes,
      "UPDATE_STAGING_OUTCOME_UNKNOWN",
      "UPDATE_READY_COMMIT_UNKNOWN",
      "UPDATE_HANDOFF_UNKNOWN",
      "UPDATE_DOWNLOAD_INTERRUPTED",
      "UPDATE_NETWORK_FAILURE",
      "UPDATE_RECORD_INVALID",
      "UPDATE_OPERATION_JOURNAL_INVALID",
      "",
      null,
      undefined,
    ])
      expect(updateOutcomeUnresolved(code), String(code)).toBe(
        domainUnresolved(code),
      );
    expect(unresolvedStageCodes).toEqual([
      "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
      "UPDATE_DOWNLOAD_STAGE_CHANGED",
      "UPDATE_DOWNLOAD_STAGE_DISPLACED",
    ]);
  });
  it("treats an absent code as resolved", () => {
    expect(updateOutcomeUnresolved(null)).toBe(false);
    expect(updateOutcomeUnresolved(undefined)).toBe(false);
  });
  it("has guidance for exactly the stage codes it adds", () => {
    for (const code of unresolvedStageCodes)
      expect(updateBlockMessage(code)).not.toBe(
        updateBlockMessage("UPDATE_NOT_A_CODE"),
      );
  });
});

describe("why a download stopped, and the one thing to do", () => {
  const failed = (code: string, retryAt?: number) =>
    updateResultMessage("failed", false, code, retryAt);
  const retryAt = Date.UTC(2026, 11, 24, 12, 5);
  const clock = new Date(retryAt).toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
  });

  it.each([
    ["UPDATE_INTERRUPTED", /connection .* stopped.*Check for updates again/u],
    ["UPDATE_DOWNLOAD_TIMED_OUT", /15 minute limit.*faster connection/u],
    ["UPDATE_RELEASE_WITHDRAWN", /no longer has.*Check for updates again/u],
    ["UPDATE_CHECKSUM_MISMATCH", /removed and not installed/u],
    ["UPDATE_DISK_FULL", /disk is full.*Free disk space/u],
    ["UPDATE_STAGE_UNAVAILABLE", /update folder.*nothing was installed/u],
  ])("says it for %s", (code, text) => {
    expect(failed(code)).toMatch(text);
    expect(failed(code)).not.toMatch(/did not finish|Check your connection/u);
  });

  it("says when GitHub's limit ends", () => {
    for (const code of [
      "UPDATE_RATE_LIMITED",
      "UPDATE_ADOPTION_RATE_LIMITED",
    ]) {
      expect(failed(code, retryAt)).toMatch(/GitHub is limiting requests/u);
      expect(failed(code, retryAt)).toContain(`after ${clock}`);
      expect(failed(code)).not.toContain(clock);
    }
  });

  // A check before the limit ends does nothing, so the named minute is never
  // earlier than the limit's end.
  it("names the first whole minute after GitHub's limit ends", () => {
    const next = new Date(retryAt + 60_000).toLocaleTimeString([], {
      hour: "2-digit",
      minute: "2-digit",
    });
    expect(failed("UPDATE_RATE_LIMITED", retryAt + 40_000)).toContain(
      `after ${next}`,
    );
  });

  it("claims no removal for a result that still needs recovery", () => {
    expect(
      updateResultMessage("failed", true, "UPDATE_CHECKSUM_MISMATCH"),
    ).toMatch(/needs recovery/u);
    expect(updateResultMessage("failed", true, "UPDATE_DISK_FULL")).toMatch(
      /disk is full.*reopen Farol/u,
    );
  });
});

describe("what holds a ready update", () => {
  const holds = [
    "UPDATE_CONNECTOR_ACTIVE",
    "UPDATE_TASK_ROUTE_NEEDS_DRAIN",
    "UPDATE_BROWSER_BUSY",
    "UPDATE_BROWSER_DRAFT",
    "UPDATE_BROWSER_STATE_UNKNOWN",
    "UPDATE_WORK_PENDING",
    "UPDATE_RESTORE_NOT_READY",
    "UPDATE_DISK_FULL",
  ];

  it("says a full disk stopped the check or the preparation", () => {
    expect(updateBlockMessage("UPDATE_DISK_FULL")).toMatch(
      /disk is full.*check or prepare/u,
    );
  });

  it("has its own sentence for each", () => {
    const messages = holds.map((code) => updateBlockMessage(code));
    expect(new Set(messages).size).toBe(holds.length);
    for (const message of messages)
      expect(message).not.toBe(updateBlockMessage("UPDATE_NOT_A_CODE"));
  });

  it("promises to install by itself only when told it will", () => {
    for (const code of holds) {
      expect(updateHoldMessage(code, false)).toBe(updateBlockMessage(code));
      expect(updateHoldMessage(code, true)).toBe(
        `${updateBlockMessage(code)} Farol installs it by itself once this has passed.`,
      );
    }
  });
});

it("never sends the owner to the Diagnostics page, which is gone", () => {
  for (const code of [
    "UPDATE_BROWSER_STATE_UNKNOWN",
    "UPDATE_VERIFICATION_RECOVERY_REQUIRED",
    "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
    "UPDATE_DOWNLOAD_STAGE_CHANGED",
    "UPDATE_DOWNLOAD_STAGE_DISPLACED",
    "UPDATE_X",
  ])
    for (const message of [
      updateBlockMessage(code),
      updateResultMessage("failed", false, code),
      updateResultMessage("failed", true, code),
      updateResultMessage("unavailable", false, code),
    ])
      expect(message).not.toContain("Diagnostics");
});
