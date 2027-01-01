import { describe, expect, it } from "vitest";
import {
  guideHistoryKey,
  unresolvedWorkspaceRootChange,
  workspaceRootChangeRemedy,
} from "./root";

const refused = {
  id: "settings:computer.guide-folder:workspace-a:withdrawal",
  state: "refused",
  code: "WORKSPACE_ROOT_CHANGED",
};
const verified = {
  id: "settings:computer.guide-folder:workspace-a",
  state: "applied",
  code: null,
};

describe("workspace root change presentation (not native authority)", () => {
  it("names both possible causes without asserting one, and asks for no re-add ritual", () => {
    const message = workspaceRootChangeRemedy("WORKSPACE_ROOT_CHANGED");
    expect(message).toContain("folder or its saved settings changed");
    expect(message).toContain("nothing continued against the changed state");
    expect(message).not.toContain("Nothing else changed");
    expect(message).toContain("unknown operation");
    expect(message).not.toContain("Remove this folder");
    expect(workspaceRootChangeRemedy("OTHER_ERROR")).toBeNull();
    expect(workspaceRootChangeRemedy(null)).toBeNull();
  });

  it.each([
    undefined,
    {},
    { [refused.id]: 0, [verified.id]: 2 },
    { [refused.id]: -1, [verified.id]: 2 },
    { [refused.id]: NaN, [verified.id]: 2 },
    { [refused.id]: 2, [verified.id]: NaN },
    { [refused.id]: 2, [verified.id]: Infinity },
    { [refused.id]: 2, [verified.id]: 2.5 },
    { [refused.id]: 2, [verified.id]: 2 },
    { [refused.id]: 3, [verified.id]: 2 },
  ])(
    "never infers supersession from missing, invalid or older order: %s",
    (order) => {
      expect(unresolvedWorkspaceRootChange([refused, verified], order)).toBe(
        refused,
      );
    },
  );

  it("accepts only a newer confirmed verification for the identical workspace", () => {
    expect(
      unresolvedWorkspaceRootChange([refused, verified], {
        [refused.id]: 2,
        [verified.id]: 3,
      }),
    ).toBeUndefined();
  });

  it("never clears one workspace with another's newer verification", () => {
    const other = {
      ...verified,
      id: "settings:computer.guide-folder:workspace-b",
    };
    expect(
      unresolvedWorkspaceRootChange([refused, other], {
        [refused.id]: 1,
        [other.id]: 50,
      }),
    ).toBe(refused);
  });

  it("a successful folder-only probe does not supersede a verified-root refusal", () => {
    const badVerify = { ...refused, id: verified.id };
    const goodProbe = {
      ...refused,
      id: "settings:computer.verify-workspace:workspace-a",
      state: "applied",
      code: null,
    };
    expect(
      unresolvedWorkspaceRootChange([badVerify, goodProbe], {
        [badVerify.id]: 1,
        [goodProbe.id]: 2,
      }),
    ).toBe(badVerify);
  });

  it("uses the guide's failing folder even when another folder started it", () => {
    const failed = { ...refused, guide: { workspaceId: "workspace-b" } };
    const order = { [failed.id]: 1, [verified.id]: 2 };
    expect(
      unresolvedWorkspaceRootChange([failed, verified], order, [
        "workspace-a",
        "workspace-b",
      ]),
    ).toBe(failed);
    expect(
      unresolvedWorkspaceRootChange([failed], order, ["workspace-b"]),
    ).toBe(failed);
    expect(
      unresolvedWorkspaceRootChange([failed], order, ["workspace-a"]),
    ).toBeUndefined();
    const later = { ...verified, guide: { workspaceId: "workspace-b" } };
    expect(
      unresolvedWorkspaceRootChange([failed, later], order),
    ).toBeUndefined();
  });

  it("does not display a refusal for a removed workspace", () => {
    expect(
      unresolvedWorkspaceRootChange([refused], {}, ["workspace-b"]),
    ).toBeUndefined();
    expect(unresolvedWorkspaceRootChange([refused], {}, ["workspace-a"])).toBe(
      refused,
    );
    expect(unresolvedWorkspaceRootChange([refused], {}, [])).toBeUndefined();
  });

  it("never recasts unknown, pending or unrelated commands as root refusals", () => {
    for (const state of ["unknown", "pending", "applied"]) {
      expect(
        unresolvedWorkspaceRootChange([{ ...refused, state }], {}),
      ).toBeUndefined();
    }
    expect(
      unresolvedWorkspaceRootChange(
        [{ ...refused, id: "settings:computer.add-workspace:workspace-a" }],
        {},
      ),
    ).toBeUndefined();
    expect(
      unresolvedWorkspaceRootChange(
        [{ ...refused, id: "settings:computer.guide-folder:" }],
        {},
      ),
    ).toBeUndefined();
  });
});

it("keeps a guide refusal tied to its own workspace", () => {
  const guide = {
    ...refused,
    id: "settings:computer.guide-folder:workspace-a",
  };
  const later = {
    ...verified,
    id: "settings:computer.guide-folder:workspace-b",
  };
  expect(
    unresolvedWorkspaceRootChange([guide, later], {
      [guide.id]: 1,
      [later.id]: 2,
    }),
  ).toBe(guide);
});

it("clears the refusal of the folder a guide was asked for, whichever it checked last", () => {
  const id = "settings:computer.guide-folder:workspace-a";
  const guide = { ...refused, id: `${id}:prior:refused` };
  const later = { ...verified, id, guide: { workspaceId: "workspace-b" } };
  expect(guideHistoryKey(later)).toBe(`${id}:prior:applied`);
  expect(
    unresolvedWorkspaceRootChange([guide, later], {
      [guide.id]: 1,
      [later.id]: 2,
    }),
  ).toBeUndefined();
});
