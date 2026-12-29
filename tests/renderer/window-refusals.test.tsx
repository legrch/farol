// What the window says when main refuses a command. Every page and sheet is
// mounted with the real components, every command a press of it sends is
// answered with every error main's closed result vocabulary has for that
// command, and the page has to say something new: the sentence written for the
// code where there is one, no success beside it, and no advice that cannot
// work. The open holes are listed exactly: a new one and a closed one fail.
import { act } from "react";
import { describe, expect, it, vi } from "vitest";
import type { Destination } from "../../apps/desktop/renderer/contract/destination";
import {
  ProductConfigurationCommandSchema,
  ProductConfigurationResultSchema,
  ProductSettingsSchema,
  type ProductConfigurationCommand,
  type ProductSettings,
} from "../../apps/desktop/ipc/configuration/contract";
import {
  classifyConfigurationResponse,
  configurationEffectOutcome,
} from "../../apps/desktop/renderer/command/outcome";
import { chatGptPreSubmitRemedy } from "../../apps/desktop/renderer/computer/check/remedy";
import {
  changeRefusal,
  writtenRefusal,
} from "../../apps/desktop/renderer/command/feedback/words";
import { everyStepRefusal } from "../../apps/desktop/renderer/computer/settings/refusals";
import {
  connectorSetupCodes,
  uncertainCodes,
} from "../../apps/desktop/ipc/configuration/receipt";
import { dismissedDialogs } from "../../apps/desktop/renderer/window/configure";
import { openHoles, unsent } from "./window-refusals-open";
import { mount, readySettings, selectionId } from "./setup-fixture";
import { settings } from "./fixture";

HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};
// jsdom scrolls nothing.
HTMLElement.prototype.scrollIntoView = () => undefined;

type Code = string;
const codes: readonly Code[] =
  ProductConfigurationResultSchema.options[1].shape.error.options;
const kinds: readonly string[] = ProductConfigurationCommandSchema.options.map(
  (option) => option.shape.kind.value,
);
// The vocabulary is one list for every command. Which of it a command can be
// given is read from the prefix, and every code belongs to one family at least.
const common = /^(SETTINGS_|AUTHORITY_(CHANGE|STOP)_)/u;
const families: Record<string, RegExp> = {
  chatgpt: /^CHATGPT_/u,
  connector:
    /^(AUTHORITY_STOP_|CONNECTOR_|CONNECTION_CHECK_|TUNNEL_|COMPUTER_FENCE|CHATGPT_APP_|CHATGPT_(SIGN_IN|ROUTE|PAGE|TASK_IN))/u,
  computer: /^(AUTHORITY_STOP_|WORKSPACE_|COMPUTER_|CONNECTOR_(STOP|EARLIER))/u,
  onboarding: /^ONBOARDING_/u,
  support: /^SUPPORT_/u,
  model: /^(MODEL_|FAROL_MODEL_)/u,
  host: /^(CODEX_|ROUTE_B_)/u,
  setup: /^SETUP_/u,
  general: common,
};
// Save and connect has a closed list of its own: its receipt's.
const codesOf = (kind: string): readonly Code[] =>
  (kind === "connector.save-and-connect"
    ? codes.filter((code) =>
        (connectorSetupCodes as readonly string[]).includes(code),
      )
    : codes
  ).filter(
    (code) =>
      kind === "connector.save-and-connect" ||
      common.test(code) ||
      families[kind.split(".")[0]!]?.test(code) === true,
  );
/** Main's reply that refuses this command with this code. */
function refusal(
  command: ProductConfigurationCommand,
  code: Code,
  snapshot: unknown,
) {
  const reply = { ok: false, error: code, snapshot };
  if (command.kind !== "connector.save-and-connect") return reply;
  const state = (uncertainCodes as ReadonlySet<string>).has(code)
    ? "unknown"
    : "refused";
  return {
    ...reply,
    connectorSetup: {
      kind: command.kind,
      operationId: command.operationId,
      buildId: command.buildId,
      state,
      stoppedAt: "connection-admission",
      credentials: "saved",
      connection: "not-started",
      code,
      externalVerification: "not-proven",
    },
  };
}

const GENERAL =
  "The action could not be completed. Check the setup guide before trying again.";
// Whose sentence another command may borrow: a check's words, a Ping's and an
// opening's are about that act alone.
const donors = kinds.filter(
  (kind) =>
    !/^(?:chatgpt\.|connector\.(?:verify|test)|computer\.guide-folder)/u.test(
      kind,
    ),
);
// Surfaces that say a code in their own words.
const ownWords =
  /Full check was not sent|ChatGPT is busy with another check or task/u;
/** The sentence written for a code, as the product's own owners hold it. */
function written(kind: string, code: string): string | null {
  const refused = { id: `settings:${kind}:`, state: "refused", code } as const;
  return (
    everyStepRefusal(refused) ??
    changeRefusal(refused) ??
    writtenRefusal(refused) ??
    (kind === "chatgpt.run-deep-test" ? chatGptPreSubmitRemedy(code) : null)
  );
}

type Place = Readonly<{
  name: string;
  destination: Partial<Destination>;
  sheet?: "connection-tests" | "deep-test" | "unresolved-actions";
}>;
const places: readonly Place[] = [
  { name: "home", destination: { area: "home" } },
  ...(
    ["overview", "signin", "folders", "connection", "attachment"] as const
  ).map((setupStep) => ({
    name: `setup/${setupStep}`,
    destination: { area: "setup" as const, setupStep },
  })),
  {
    name: "settings/general",
    destination: { area: "settings", page: "general" },
  },
  { name: "activity", destination: { area: "activity" } },
  { name: "chatgpt", destination: { area: "chatgpt" } },
  // The two check sheets are the ChatGPT page's own.
  ...(["connection-tests", "deep-test"] as const).map((sheet) => ({
    name: sheet,
    destination: { area: "chatgpt" as const },
    sheet,
  })),
  {
    name: "unresolved-actions",
    destination: { area: "home" },
    sheet: "unresolved-actions",
  },
];
// The states that show different controls: each command is sent from the first
// state in which a press sends it.
function changed(edit: (value: ProductSettings) => void) {
  const value = readySettings(true);
  edit(value);
  return ProductSettingsSchema.parse(value);
}
const finished = (edit: (value: ProductSettings) => void) =>
  changed((value) => {
    value.setup.journey.dismissed = true;
    edit(value);
  });
const fixtures: readonly (readonly [
  () => ProductSettings,
  "signed_out" | "authenticated" | "unknown",
  "as-stored"?,
])[] = [
  [() => readySettings(true), "authenticated"],
  [
    () =>
      changed((value) => {
        value.computer.filePolicy = "approved-roots-v1";
      }),
    "authenticated",
  ],
  [
    () =>
      changed((value) => {
        value.computer.pendingEdit = {
          operationId: selectionId,
          workspaceId: value.computer.workspaces[0]!.workspaceId,
          relativePath: "notes.txt",
          computerGeneration: value.computer.generation,
          submittedAt: "2026-01-01T00:00:00.000Z",
        };
      }),
    "authenticated",
  ],
  // The stored key stays: the form is left as it is, so Connect starts with it.
  [
    () =>
      changed((value) => {
        value.connectors.secureMcp.runtime = null;
        value.connectors.secureMcp.attachment = null;
      }),
    "authenticated",
    "as-stored",
  ],
  [
    () =>
      changed((value) => {
        value.connectors.secureMcp.runtime = null;
        value.connectors.secureMcp.attachment = null;
      }),
    "authenticated",
  ],
  [
    () =>
      changed((value) => {
        value.connectors.secureMcp.runtime!.state = "unreachable";
      }),
    "authenticated",
  ],
  [() => readySettings(false), "authenticated"],
  [
    () =>
      changed((value) => {
        delete value.computer.workspaces[0]!.accessCheck;
        value.setup.computer.verified = null;
      }),
    "authenticated",
  ],
  [() => settings(), "signed_out"],
  [() => settings(), "unknown"],
  [() => finished(() => undefined), "authenticated"],
  [() => finished(() => undefined), "signed_out"],
  [
    () =>
      finished((value) => {
        value.connectors.secureMcp.runtime = null;
        value.connectors.secureMcp.attachment = null;
      }),
    "authenticated",
  ],
  [
    () =>
      changed((value) => {
        value.connectors.secureMcp.runtime = null;
        value.connectors.secureMcp.attachment = null;
        value.connectors.secureMcp.tunnelClient = null;
      }),
    "authenticated",
  ],
];

// What main answers an accepted command with, as far as a flow needs it to go
// on to its next one.
function accepted(
  command: ProductConfigurationCommand,
  snapshot: { settings: ProductSettings },
) {
  const reply = { ok: true, snapshot };
  if (command.kind === "computer.choose-workspace")
    return {
      ...reply,
      evidence: { kind: "computer.workspace-pick", selectionId },
    };
  if (command.kind === "computer.add-workspace")
    return {
      ...reply,
      evidence: {
        kind: "computer.workspace-selection",
        workspaceId: snapshot.settings.computer.workspaces[0]?.workspaceId,
      },
    };
  if (command.kind === "chatgpt.deep-test-status")
    return {
      ...reply,
      evidence: {
        kind: "chatgpt.deep-test-status",
        attempts: [
          { operationId: selectionId, state: "outcome_unknown", code: null },
        ],
      },
    };
  return reply;
}
async function settle() {
  await act(async () => new Promise((done) => setTimeout(done, 0)));
}
async function open(
  place: Place,
  fixture: number,
  answer: (command: ProductConfigurationCommand) => Code | null,
  stored = false,
) {
  const [value, signIn, draft] = fixtures[fixture]!;
  const form = stored ? "as-stored" : draft;
  const h = await mount({ shell: true, value: value(), signIn });
  h.reply(async (command) => {
    const code = answer(command);
    return code
      ? refusal(command, code, h.configuration())
      : accepted(command, h.configuration());
  });
  await act(async () => h.c.navigate(place.destination as Destination));
  if (place.sheet) await act(async () => h.c.overlay(place.sheet!));
  await settle();
  if (!form) await fill();
  const spy = vi.mocked(h.f.api.configure);
  const sentNow = () => [
    ...new Set(
      spy.mock.calls
        .map(([command]) => command.kind)
        .filter((kind) => kind !== "chatgpt.observe-sign-in"),
    ),
  ];
  return { h, sentNow, spy, form };
}

const controls = () =>
  [
    ...document.body.querySelectorAll<HTMLElement>(
      "button, select, input[type=checkbox], input[type=radio]",
    ),
  ].filter(
    (control) =>
      !control.closest("[hidden], [inert]") &&
      !(control as HTMLButtonElement).disabled,
  );
const label = (control: HTMLElement) =>
  `${control.tagName} ${control.getAttribute("aria-label") ?? (control as HTMLInputElement).labels?.[0]?.textContent ?? control.textContent}`
    .replace(/\s+/gu, " ")
    .trim();
const marks = () => {
  const seen = new Map<string, number>();
  return controls().map((control) => {
    const name = label(control);
    const nth = seen.get(name) ?? 0;
    seen.set(name, nth + 1);
    return { control, mark: `${name}#${nth}` };
  });
};
function change(element: HTMLElement, property: string, value: string) {
  Object.getOwnPropertyDescriptor(
    Object.getPrototypeOf(element),
    property,
  )!.set!.call(element, value);
  element.dispatchEvent(new Event("input", { bubbles: true }));
  element.dispatchEvent(new Event("change", { bubbles: true }));
}
// A control that waits for its field is pressable only once it holds something.
async function fill() {
  await act(async () => {
    for (const input of document.body.querySelectorAll<HTMLInputElement>(
      "input[type=text], input[type=password], input:not([type])",
    ))
      if (!input.value && !input.disabled)
        change(
          input,
          "value",
          input.type === "password" ? "k".repeat(40) : "tunnel_synthetic",
        );
  });
}
async function press(mark: string, form?: "as-stored") {
  if (!form) await fill();
  const target = marks().find((entry) => entry.mark === mark)?.control;
  if (!target) return false;
  await act(async () => {
    if (target instanceof HTMLSelectElement) {
      const other = [...target.options].find(
        (option) => option.value !== target.value && !option.disabled,
      );
      if (other) change(target, "value", other.value);
    } else target.click();
  });
  await settle();
  return true;
}

type Send = Readonly<{
  place: Place;
  fixture: number;
  path: readonly string[];
  kind: string;
}>;
/** Every command a press, or a press and its confirmation, sends from a place. */
async function discover(): Promise<Send[]> {
  const found = new Map<string, Send>();
  for (const [fixture] of fixtures.entries())
    for (const place of places) {
      const first = await open(place, fixture, () => null);
      const top = marks().map((entry) => entry.mark);
      await first.h.dispose();
      const queue = top.map((mark) => [mark]);
      for (const path of queue) {
        // Stop is now the Disconnect button itself. Exercise it on the
        // saved form, without first filling in a replacement key.
        const page = await open(
          place,
          fixture,
          () => null,
          path.at(-1) === "BUTTON Disconnect#0",
        );
        const before = page.h.c.getSnapshot().destination;
        let known = true;
        for (const mark of path.slice(0, -1))
          known &&= await press(mark, page.form);
        const shown = new Set(marks().map((entry) => entry.mark));
        page.spy.mockClear();
        if (known && (await press(path.at(-1)!, page.form))) {
          const sent = page.sentNow();
          for (const kind of sent) {
            const key = `${place.name} | ${kind}`;
            if (!found.has(key)) found.set(key, { place, fixture, path, kind });
          }
          // What an accepted command shows is pressed too.
          if (path.length < 3 && page.h.c.getSnapshot().destination === before)
            for (const { mark } of marks())
              if (!shown.has(mark)) queue.push([...path, mark]);
        }
        await page.h.dispose();
      }
    }
  return [...found.values()];
}

const words = () => {
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  const found: string[] = [];
  while (walker.nextNode()) {
    const node = walker.currentNode;
    const text = node.textContent?.trim();
    if (text && !node.parentElement?.closest("[hidden]")) found.push(text);
  }
  return found;
};

describe("a refusal from main", () => {
  it(
    "is said on the page that sent the command, apart from the listed holes",
    { timeout: 900_000 },
    async () => {
      for (const code of codes)
        expect(
          common.test(code) ||
            Object.values(families).some((family) => family.test(code)),
          `no family holds ${code}`,
        ).toBe(true);
      const sends = await discover();
      const holes = new Map<string, Set<Code>>();
      const samples: Record<string, string> = {};
      for (const { place, fixture, path, kind } of sends)
        for (const code of codesOf(kind)) {
          let answering = false;
          let asked: ProductConfigurationCommand | undefined;
          const page = await open(
            place,
            fixture,
            (command) => {
              if (!answering || command.kind !== kind) return null;
              asked = command;
              return code;
            },
            kind === "connector.stop",
          );
          for (const mark of path.slice(0, -1)) await press(mark, page.form);
          const before = words();
          answering = true;
          await press(path.at(-1)!, page.form);
          // A press that opens another page is judged by what the page it was
          // pressed on shows on the way back.
          if (
            page.h.c.getSnapshot().destination.area !== place.destination.area
          ) {
            await act(async () =>
              page.h.c.navigate(place.destination as Destination),
            );
            if (place.sheet)
              await act(async () => page.h.c.overlay(place.sheet!));
            await settle();
          }
          const shown = words();
          const rest = [...before];
          const added = shown.filter((text) => {
            const at = rest.indexOf(text);
            if (at < 0) return true;
            rest.splice(at, 1);
            return false;
          });
          const said = added
            .filter((text) => text !== "Saving or checking…")
            .join(" ");
          const all = shown.join(" ");
          const hole = (what: string) => {
            const key = `${what} | ${place.name} | ${kind}`;
            holes.set(key, (holes.get(key) ?? new Set()).add(code));
            samples[key] ??= `${code}: ${said.slice(0, 300)}`;
          };
          const sentence = written(kind, code);
          // The general words where another command's code has its own.
          const elsewhere =
            !sentence &&
            said.includes(GENERAL) &&
            donors.some((other) => written(other, code));
          // A dialog the owner closed is their own choice: nothing to say.
          if (!said) {
            if (!dismissedDialogs.has(code)) hole("silent");
          } else if (
            elsewhere ||
            (sentence && !all.includes(sentence) && !ownWords.test(said))
          )
            hole("general");
          if (
            !dismissedDialogs.has(code) &&
            /Ready to continue|✓ Sign-in checked|(^| )Saved\./u.test(all)
          )
            hole("success");
          const unknown =
            configurationEffectOutcome(
              classifyConfigurationResponse({
                settled: "fulfilled",
                value: refusal(asked!, code, page.h.configuration()),
              }),
            ) === "unknown";
          if (
            (unknown &&
              /try(ing)? (it )?again|before trying|\bconnect again|retry/iu.test(
                // Ending a connection is safe to say: the retry comes after it.
                said.replace(/Disconnect[^.]{0,20}, then connect again/giu, ""),
              )) ||
            (/^(support|model|general|host)\./u.test(kind) &&
              /setup guide before/iu.test(said))
          )
            hole("advice");
          await page.h.dispose();
        }
      const observed = Object.fromEntries(
        [...holes]
          .sort(([a], [b]) => a.localeCompare(b))
          .map(([key, set]) => {
            const kind = key.split(" | ")[2]!;
            // The shorter of the codes that are open and the ones that are not.
            const rest = codesOf(kind).filter(
              (code) => !set.has(code) && !dismissedDialogs.has(code),
            );
            return [
              key,
              rest.length === 0
                ? "*"
                : rest.length < set.size
                  ? `* but ${rest.sort().join(" ")}`
                  : [...set].sort().join(" "),
            ];
          }),
      );
      const reached = new Set(sends.map((send) => send.kind));
      const missed = kinds.filter((kind) => !reached.has(kind)).sort();
      // Printed so a change of the list can be copied from the run's log.
      console.log(
        `REFUSALS ${JSON.stringify({
          sends: sends.map(
            (s) => `${s.place.name} | ${s.kind} | ${s.path.join(" > ")}`,
          ),
          observed,
          samples,
          missed,
        })} END`,
      );
      expect(observed).toEqual(openHoles);
      expect(missed).toEqual(unsent);
    },
  );
});

describe("a setup guide that did not open", () => {
  it("is said until its section goes", async () => {
    const h = await mount({ step: "overview" });
    h.reply((command) => ({
      ok: command.kind !== "onboarding.open-help",
      ...(command.kind === "onboarding.open-help"
        ? { error: "ONBOARDING_HELP_OPEN_FAILED" }
        : {}),
      snapshot: h.configuration(),
    }));
    const said = "Farol could not open the setup guide in your browser.";
    await h.click("Read the setup guide");
    await settle();
    expect(h.host.textContent).toContain(said);
    await h.navigate("signin");
    await h.navigate("overview");
    expect(h.host.textContent).not.toContain(said);
  });
});

describe("an opening of ChatGPT refused on the sign-in step", () => {
  const id = "settings:chatgpt.open-browser:";
  async function refused(signIn: "unknown" | "authenticated") {
    const h = await mount({ step: "signin", signIn });
    h.reply((command) => ({
      ...(command.kind === "chatgpt.open-browser"
        ? { ok: false, error: "CHATGPT_ROUTE_UNAVAILABLE" }
        : { ok: true }),
      snapshot: h.configuration(),
    }));
    await act(async () => {
      await h.c.configure({ kind: "chatgpt.open-browser" }, id);
    });
    await settle();
    expect(h.c.getSnapshot().intents[id]?.code).toBe(
      "CHATGPT_ROUTE_UNAVAILABLE",
    );
    // The opening shows the ChatGPT page: the refusal is read on the way back.
    await h.navigate("signin");
    return h;
  }
  const said = (host: HTMLElement) =>
    [...host.querySelectorAll('[role="alert"], [role="status"]')].find((node) =>
      node.textContent?.startsWith("The ChatGPT page was not ready."),
    );

  it("is announced once, with its own sentence", async () => {
    const h = await refused("unknown");
    expect(said(h.host)?.getAttribute("role")).toBe("alert");
    await h.navigate("overview");
    await h.navigate("signin");
    expect(said(h.host)?.getAttribute("role")).toBe("status");
  });

  it("goes once a later sign-in was opened", async () => {
    const h = await refused("unknown");
    expect(said(h.host)).toBeDefined();
    await act(async () => {
      await h.c.configure(
        { kind: "chatgpt.open-sign-in" },
        "settings:chatgpt.open-sign-in:",
      );
    });
    await settle();
    expect(said(h.host)).toBeUndefined();
  });

  it("is not said over a page that is signed in", async () => {
    const h = await refused("authenticated");
    expect(said(h.host)).toBeUndefined();
  });
});
