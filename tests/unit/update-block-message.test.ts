import { describe, expect, it } from "vitest";
import {
  updateBlockMessage,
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
