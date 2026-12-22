import { describe, expect, it, vi } from "vitest";
import { resolveCodexProjectCatalogue } from "./projects";

const project = (id: string, root = "/work") => ({
  id,
  name: id,
  roots: [{ path: root }],
});
const host = (...pages: unknown[]) => ({
  request: vi.fn(async () => {
    const page = pages.shift();
    if (page instanceof Error) throw page;
    return page;
  }),
});
const resolve = (pages: unknown[], preferred?: string) =>
  resolveCodexProjectCatalogue(host(...pages), "/work", preferred);

describe("project catalogue", () => {
  it("resolves the one project of the root across pages", async () => {
    await expect(
      resolve([
        { data: [project("other", "/elsewhere")], nextCursor: "two" },
        { data: [project("mine")] },
      ]),
    ).resolves.toMatchObject({
      status: "resolved",
      pages: 2,
      selectedProjectId: "mine",
      selection: "unique-root",
    });
  });

  it.each([
    [[], undefined, "missing"],
    [[project("a"), project("b")], undefined, "ambiguous"],
    [[project("a"), project("b")], "b", "resolved"],
    [[project("a")], "gone", "stale_preference"],
  ])("answers %o with preference %s as %s", async (data, preferred, status) => {
    await expect(resolve([{ data }], preferred)).resolves.toMatchObject({
      status,
    });
  });

  it.each([
    [[{ data: [project("a"), project("a")] }], "INVALID"],
    [[{ data: [project("a", "/work/../etc")] }], "INVALID"],
    [
      [
        { data: [], nextCursor: "one" },
        { data: [], nextCursor: "one" },
      ],
      "CURSOR_INVALID",
    ],
    [[new Error("lost")], "UNAVAILABLE"],
    [
      Array.from({ length: 33 }, (_, i) => ({ data: [], nextCursor: `${i}` })),
      "PAGE_LIMIT",
    ],
  ])("never proves absence from %o", async (pages, code) => {
    await expect(resolve(pages)).resolves.toEqual({
      status: "unavailable",
      complete: false,
      code: `HANDOFF_PROJECT_CATALOGUE_${code}`,
    });
  });

  it("discards a page read after admission was withdrawn", async () => {
    const answers = [true, false];
    await expect(
      resolveCodexProjectCatalogue(
        host({ data: [project("a")] }),
        "/work",
        undefined,
        undefined,
        () => answers.shift()!,
      ),
    ).resolves.toMatchObject({
      code: "HANDOFF_PROJECT_CATALOGUE_INTERRUPTED",
    });
  });
});
