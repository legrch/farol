import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";

// Source text of the desktop composition for the wiring tests, by its path below
// boot: "chat" or "window/status". Each step is one
// function, so one level of indentation is removed: a port object then starts
// at column zero, as it did when the wiring was module code.

export const compositionPath = (name: string): string =>
  path.resolve(import.meta.dirname, `../../apps/desktop/boot/${name}.ts`);

export function composition(name: string): string {
  return readFileSync(compositionPath(name), "utf8").replace(/^ {2}/gm, "");
}

/** The process entry, which lends the module classes to the composition. */
export function entry(): string {
  return readFileSync(
    path.resolve(import.meta.dirname, "../../apps/desktop/boot/run.ts"),
    "utf8",
  );
}

/** The entry and every step, for what none of them may hold. */
export function everyStep(): string {
  return [
    entry(),
    ...readdirSync(path.dirname(compositionPath("host")), {
      encoding: "utf8",
      recursive: true,
    })
      .filter((name) => name.endsWith(".ts") && name !== "run.ts")
      .map((name) => composition(name.slice(0, -3))),
  ].join("\n");
}

// Where each value the host lends now lives: the cell, by the name the ports
// still use.
const cellOf = {
  window: "view.window",
  runtime: "run.ready",
  runtimeState: "run.state",
  runtimeStopping: "run.stopping",
  section: "surface.section",
  selectedTaskId: "surface.selectedTaskId",
  setupOpen: "surface.setupOpen",
  shellOverlay: "surface.overlay",
  browserHomeSurfaceOpen: "surface.browserHomeOpen",
  chatGptRoute: "chat.route",
  chatGptHomeUrl: "chat.homeUrl",
  chatGptE2eOrigin: "chat.e2eOrigin",
  goChatStartupProfile: "chat.startupProfile",
  goReadonlyConversation: "chat.readonlyConversation",
  directChatStart: "chat.directStart",
  desktopGoCore: "desk.goCore",
  configuration: "desk.configuration",
  processAuditObserver: "desk.processAuditObserver",
  processAuditCollector: "desk.processAuditCollector",
  pendingWorkspacePick: "work.pick",
  pendingWorkspaceEdit: "work.edit",
} as const;

export type Lent = keyof typeof cellOf;

/** The late getter of `name` on its cell, as a port reads it. */
export const cell = (name: Lent): string => `cells.${cellOf[name]}.get`;

/** The line that lends `name` to the port of the same or the given name. */
export const lends = (name: Lent, port: string = name): string =>
  ` ${port}: ${cell(name)},`;
