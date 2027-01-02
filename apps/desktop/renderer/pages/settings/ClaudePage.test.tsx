import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { ClaudePage, type ClaudeProps } from "./ClaudePage";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

const choice: ClaudeProps["choice"] = {
  enabled: false,
  folders: [],
  commands: "none",
};
const folders: ClaudeProps["folders"] = [
  { workspaceId: "private-id", name: "Notes", root: "/Notes", access: "write" },
];
const selected = [{ workspaceId: "private-id", access: "read" }] as const;
const host = document.createElement("div");
let root: ReturnType<typeof createRoot>;
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

function mount(overrides: Partial<ClaudeProps> = {}) {
  document.body.append(host);
  root = createRoot(host);
  const props: ClaudeProps = {
    choice,
    folders,
    state: "off",
    saving: false,
    canTurnOff: true,
    environment: "preview",
    workspaceAvailable: false,
    onChange: vi.fn(),
    onAddFolder: vi.fn(),
    onCopySetupCommand: vi.fn(async () => {}),
    ...overrides,
  };
  function render(next: Partial<ClaudeProps>) {
    act(() => root.render(<ClaudePage {...props} {...next} />));
  }
  render({});
  return { props, render };
}

function toggle() {
  return host.querySelector<HTMLInputElement>('[role="switch"]')!;
}

it.each([
  ["off", "Off"],
  ["starting", "Starting Claude…"],
  ["ready", "On"],
  ["stopping", "Stopping Claude…"],
  ["unavailable", "Farol can’t confirm Claude access right now."],
  ["commands", "Access disabled. Some commands may still be running."],
  [
    "commands-unconfirmed",
    "Access disabled. Some commands may still be running.",
  ],
] as const)("reports %s independently of the saved switch", (state, words) => {
  mount({ state });
  expect(host.querySelector('[role="status"]')?.textContent).toBe(words);
  expect(toggle().checked).toBe(false);
});

it("requires a folder to enable access and names who else can use it", () => {
  const { props, render } = mount();
  expect(host.querySelector("h2")?.textContent).toBe("Claude");
  expect(toggle().labels?.[0]?.textContent).toBe("Allow Claude");
  expect(
    document.getElementById(toggle().getAttribute("aria-describedby")!)
      ?.textContent,
  ).toBe("Other programs running as your Mac user can also use this access.");
  expect(toggle().disabled).toBe(true);
  expect(host.textContent).toContain("Choose a folder to allow access.");
  expect(host.textContent).toContain(
    "Workspace commands aren’t available for this folder.",
  );
  expect(host.querySelector('select[aria-label="Commands"]')).toBeTruthy();
  expect(host.textContent).not.toMatch(
    /coding tasks|verification|private-id/iu,
  );
  render({ choice: { ...choice, folders: selected }, folders: [] });
  expect(toggle().disabled).toBe(true);
  render({ choice: { ...choice, folders: selected } });
  act(() => toggle().click());
  expect(props.onChange).toHaveBeenCalledExactlyOnceWith({
    ...choice,
    folders: selected,
    enabled: true,
  });
  expect(toggle().checked).toBe(false);
});

it("keeps turning off available while saving even after losing all folders", () => {
  const { props } = mount({
    saving: true,
    choice: { ...choice, enabled: true },
  });
  expect(toggle().checked).toBe(true);
  act(() => toggle().click());
  expect(props.onChange).toHaveBeenCalledExactlyOnceWith(choice);
  expect(host.querySelector("details button")?.matches(":disabled")).toBe(true);
});

it("prepares workspace commands while off and keeps keyboard order at narrow widths", () => {
  const name = "Projects".repeat(80);
  host.style.width = "280px";
  const { props } = mount({
    choice: { ...choice, folders: selected },
    folders: [
      { workspaceId: "private-id", name, root: `/${name}`, access: "write" },
    ],
    workspaceAvailable: true,
  });
  const chooser = host.querySelector("summary")!;
  act(() => chooser.click());
  const controls = [
    ...host.querySelectorAll<HTMLElement>("input, select, summary, button"),
  ];
  expect(
    controls.map((node) => node.getAttribute("aria-label") ?? node.textContent),
  ).toEqual([
    "",
    name,
    "Choose folders…",
    "",
    "Add folder…",
    "Commands",
    "Copy setup command",
  ]);
  for (const control of controls) {
    expect(control.tabIndex).toBe(0);
    control.focus();
    expect(document.activeElement).toBe(control);
  }
  expect(getComputedStyle(controls[1]!.closest("div")!).minWidth).toBe("0px");
  expect(host.querySelector("h2")?.parentElement?.style.overflowWrap).toBe(
    "anywhere",
  );
  expect(host.textContent).toContain(name);
  const commands = host.querySelector<HTMLSelectElement>(
    'select[aria-label="Commands"]',
  )!;
  expect([...commands.options].map((option) => option.text)).toEqual([
    "Off",
    "Workspace",
  ]);
  expect(commands.value).toBe("none");
  act(() => {
    commands.value = "workspace";
    commands.dispatchEvent(new Event("change", { bubbles: true }));
  });
  expect(props.onChange).toHaveBeenCalledExactlyOnceWith({
    ...choice,
    folders: selected,
    commands: "workspace",
  });
});

function deferred() {
  let resolve!: () => void;
  const promise = new Promise<void>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

it("keeps the result of the newest copy when an older request finishes late", async () => {
  const first = deferred();
  const copy = vi
    .fn()
    .mockReturnValueOnce(first.promise)
    .mockRejectedValueOnce(new Error("private details"));
  const { render } = mount({ onCopySetupCommand: copy });
  const button = host.querySelector<HTMLButtonElement>(
    ".setting-row > button",
  )!;
  act(() => button.click());
  render({ state: "ready" });
  await act(async () => button.click());
  expect(host.textContent).toContain("Couldn’t copy the setup command.");
  await act(async () => first.resolve());
  expect(host.textContent).toContain("Couldn’t copy the setup command.");
  expect(host.textContent).not.toContain("private details");
  expect(host.querySelector('[role="status"]')?.textContent).toBe("On");
});

it("confirms copying only after the action succeeds", async () => {
  const pending = deferred();
  const { props } = mount({ onCopySetupCommand: () => pending.promise });
  act(() =>
    host.querySelector<HTMLButtonElement>(".setting-row > button")!.click(),
  );
  expect(host.textContent).not.toContain("Setup command copied.");
  await act(async () => pending.resolve());
  expect(host.textContent).toContain("Setup command copied.");
  expect(props.onChange).not.toHaveBeenCalled();
});

it.each(["dev", "owner-preview"] as const)(
  "explains where to find the setup command in %s",
  (environment) => {
    mount({ environment });
    expect(host.querySelector(".setting-row > button")).toBeNull();
    expect(
      [...host.querySelectorAll("p.description")].map(
        (line) => line.textContent,
      ),
    ).toContain("The setup command is available in the installed Farol.");
  },
);

it("keeps a saved Workspace visible and lets the owner turn commands off without proof", () => {
  const { props } = mount({
    choice: { ...choice, folders: selected, commands: "workspace" },
  });
  const commands = host.querySelector<HTMLSelectElement>(
    'select[aria-label="Commands"]',
  )!;
  expect(commands).toBeTruthy();
  expect(commands.value).toBe("workspace");
  expect(commands.options[1]?.disabled).toBe(true);
  expect(commands.options[0]?.disabled).toBe(false);
  act(() => {
    commands.value = "none";
    commands.dispatchEvent(new Event("change", { bubbles: true }));
  });
  expect(props.onChange).toHaveBeenCalledExactlyOnceWith({
    ...choice,
    folders: selected,
  });
});
