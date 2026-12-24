import { afterEach, describe, expect, it, vi } from "vitest";
import {
  createDesktopFacts,
  measureFacts,
  resourcesFact,
  type DesktopFacts,
  type FactsLink,
} from "./facts";

const open: DesktopFacts = {
  quit: false,
  update: false,
  agent: false,
  configuring: false,
  fresh: true,
};

function harness() {
  let facts: DesktopFacts | null = open;
  const pushed: DesktopFacts[] = [];
  const counters: string[] = [];
  const answers: ((value: Awaited<ReturnType<FactsLink["push"]>>) => void)[] =
    [];
  const make = (): FactsLink & { enter: ReturnType<typeof vi.fn> } => ({
    push: vi.fn(async ({ counter, ...snapshot }) => {
      counters.push(counter);
      pushed.push(snapshot as DesktopFacts);
      return new Promise((resolve) => answers.push(resolve));
    }) as FactsLink["push"],
    enter: vi.fn(async () => "entered" as const),
    leave: vi.fn(async () => "left" as const),
  });
  let link: ReturnType<typeof make> | null = make();
  const owner = createDesktopFacts({ link: () => link, measure: () => facts });
  return {
    owner,
    pushed,
    counters,
    answers,
    make,
    link: () => link!,
    set: (next: Partial<DesktopFacts> | null) =>
      (facts = next && { ...open, ...next }),
    core: (next: ReturnType<typeof make> | null) => (link = next),
  };
}
const settle = async () => {
  for (let turn = 0; turn < 20; turn += 1) await Promise.resolve();
};

afterEach(() => vi.useRealTimers());

describe("the facts Go holds of the desktop", () => {
  it("are pushed one at a time, in order, with one counter", async () => {
    const h = harness();
    const first = h.owner.changed();
    h.set({ configuring: true });
    void h.owner.changed();
    h.set({ quit: true });
    const last = h.owner.changed();
    await settle();
    expect(h.pushed).toEqual([open]);
    h.answers.shift()!("applied");
    await settle();
    // What changed meanwhile is one push, measured after the first answer.
    expect(h.pushed).toEqual([open, { ...open, quit: true }]);
    expect(h.counters).toEqual(["1", "2"]);
    h.answers.shift()!("applied");
    await expect(Promise.all([first, last])).resolves.toEqual([true, true]);
  });

  it("are not pushed again while Go holds the same", async () => {
    const h = harness();
    const first = h.owner.changed();
    h.answers.shift()!("applied");
    await first;
    await expect(h.owner.changed()).resolves.toBe(true);
    expect(h.pushed).toHaveLength(1);
  });

  it("are pushed whole to another core, under a higher counter", async () => {
    const h = harness();
    const first = h.owner.changed();
    h.answers.shift()!("applied");
    await first;
    h.core(h.make());
    const second = h.owner.changed();
    await settle();
    h.answers.shift()!("applied");
    await expect(second).resolves.toBe(true);
    expect(h.counters).toEqual(["1", "2"]);
  });

  it.each(["unknown", "refused", "older"] as const)(
    "are not proven by an answer of %s, and the next change pushes again",
    async (answer) => {
      const h = harness();
      const first = h.owner.changed();
      h.answers.shift()!(answer);
      await expect(first).resolves.toBe(false);
      const second = h.owner.changed();
      h.answers.shift()!("applied");
      await expect(second).resolves.toBe(true);
    },
  );

  it("are measured and pushed once more where they changed during a push that failed", async () => {
    const h = harness();
    const first = h.owner.changed();
    h.set({ agent: true });
    const second = h.owner.changed();
    h.answers.shift()!("unknown");
    await settle();
    expect(h.pushed).toEqual([open, { ...open, agent: true }]);
    h.answers.shift()!("applied");
    await expect(Promise.all([first, second])).resolves.toEqual([true, true]);
  });

  it("are pushed once for each change at most to a core that keeps refusing", async () => {
    const h = harness();
    const first = h.owner.changed();
    void h.owner.changed();
    void h.owner.changed();
    h.answers.shift()!("refused");
    await settle();
    h.answers.shift()!("refused");
    await expect(first).resolves.toBe(false);
    await settle();
    expect(h.pushed).toHaveLength(2);
  });

  it("are asked again where the push never left", async () => {
    vi.useFakeTimers();
    const h = harness();
    const pushed = h.owner.changed();
    h.answers.shift()!("unsent");
    await vi.runAllTimersAsync();
    h.answers.shift()!("applied");
    await expect(pushed).resolves.toBe(true);
    expect(h.counters).toEqual(["1", "2"]);
  });

  it("are proven by nothing while there is no core or no measure", async () => {
    const h = harness();
    h.set(null);
    await expect(h.owner.changed()).resolves.toBe(false);
    h.set({});
    h.core(null);
    await expect(h.owner.changed()).resolves.toBe(false);
    expect(h.pushed).toEqual([]);
  });

  it("are pushed again after Go wrote over them, also behind a push under way", async () => {
    const h = harness();
    const first = h.owner.changed();
    await settle();
    const again = h.owner.again();
    h.answers.shift()!("applied");
    await settle();
    expect(h.pushed).toEqual([open, open]);
    h.answers.shift()!("applied");
    await expect(Promise.all([first, again])).resolves.toEqual([true, true]);
  });
});

describe("a task entered in Go", () => {
  it("is left once", async () => {
    const h = harness();
    const entry = await h.owner.enter("chatgpt-task");
    if (!entry.entered) throw new Error("not entered");
    await Promise.all([entry.leave(), entry.leave()]);
    expect(h.link().leave).toHaveBeenCalledTimes(1);
    expect(h.link().leave).toHaveBeenCalledWith(
      h.link().enter.mock.calls[0]![1],
    );
  });

  it.each([
    ["busy", "AUTHORITY_CHANGE_IN_PROGRESS"],
    ["closed", "AUTHORITY_CHANGE_IN_PROGRESS"],
    ["refused", "SETTINGS_UNAVAILABLE"],
    ["unknown", "SETTINGS_UNAVAILABLE"],
  ] as const)("is not begun where Go answers %s", async (answer, code) => {
    const h = harness();
    h.link().enter.mockResolvedValue(answer);
    await expect(h.owner.enter("workspace-mutation")).resolves.toEqual({
      entered: false,
      code,
    });
    expect(h.link().enter).toHaveBeenCalledTimes(1);
    // One that may have been entered is left; nothing is done under it.
    expect(h.link().leave).toHaveBeenCalledTimes(answer === "unknown" ? 1 : 0);
  });

  it("is refused without a core", async () => {
    const h = harness();
    h.core(null);
    await expect(h.owner.enter("codex-host-task")).resolves.toEqual({
      entered: false,
      code: "SETTINGS_UNAVAILABLE",
    });
  });
});

describe("the resources of the running app", () => {
  const app = {
    executable: "/a/Farol",
    directory: "/a/resources",
    image: undefined,
    home: "/h",
    temp: "/t",
    fixture: undefined,
    runtime: null,
  };
  it("name the tunnel client the app carries, by its pinned digest", () => {
    expect(resourcesFact(app)).toMatchObject({
      pinned: false,
      client: { path: "/a/resources/tunnel-client" },
    });
    expect(resourcesFact(app)).not.toHaveProperty("digest");
  });
  it("name no client where a test has its own, and say a private copy", () => {
    const facts = resourcesFact({
      ...app,
      image: { digest: "d" },
      fixture: "/fixture",
      runtime: "sha256:r",
    });
    expect(facts).toMatchObject({
      pinned: true,
      digest: "d",
      runtime: "sha256:r",
    });
    expect(facts).not.toHaveProperty("client");
  });
});

describe("the snapshot", () => {
  const desktop = {
    core: { independentSession: false },
    home: "/h",
    admission: () => ({
      quitInProgress: true,
      installedUpdateAdmission: false,
      configurationRequests: 2,
    }),
    agent: () => true,
    fence: () => null,
    app: () => ({
      executable: "/a/Farol",
      directory: "/a/resources",
      image: undefined,
      temp: "/t",
      fixture: undefined,
      runtime: null,
    }),
  };
  it("says all the desktop knows, and no fence recovery before there was one", () => {
    const facts = measureFacts(desktop);
    expect(facts).toMatchObject({
      quit: true,
      update: false,
      agent: true,
      configuring: true,
      fresh: false,
      resources: { home: "/h", pinned: false },
    });
    expect(facts).not.toHaveProperty("fence");
    expect(
      measureFacts({
        ...desktop,
        fence: () =>
          ({ status: "refused", code: "FENCE", held: true }) as never,
      }),
    ).toMatchObject({
      fence: { status: "refused", code: "FENCE", held: true },
    });
    // A launch that never opened the context store: Go gets a record, without
    // which it refuses every start of the connector.
    expect(
      measureFacts({ ...desktop, fence: () => ({ status: "untouched" }) })
        ?.fence,
    ).toEqual({ status: "untouched" });
  });
  it("is not taken before the core and its home are known", () => {
    expect(measureFacts({ ...desktop, core: null })).toBeNull();
    expect(measureFacts({ ...desktop, home: null })).toBeNull();
  });
});
