import { app } from "electron";
import type { AuthorityCommands } from "../configuration/authority";
import { createAuthorityCommands } from "../configuration/authority";
import type { DesktopAdmission } from "../host/admission";
import {
  createDesktopAuthority,
  type DesktopAuthority,
} from "../host/authority";
import {
  createDesktopFacts,
  measureFacts,
  type DesktopFactsOwner,
} from "../host/facts";
import type { SummaryFenceRecovery } from "../recovery/fence";
import type { createInstalledUpdateHost } from "../update/host";
import type { DesktopBase } from "./base";

// What Go is told of the desktop, and the desktop's one way to change the
// Computer's authority or to hold it. Everything in `later` is built after this
// step and read only when a push or a call runs.

export type AuthorityStepPorts = Readonly<{
  desktopAdmission: () => Pick<
    DesktopAdmission,
    | "quitInProgress"
    | "installedUpdateAdmission"
    | "configurationRequests"
    | "occupied"
  >;
  codexAgentOperationActive: () => boolean;
  fenceRecovery: () => SummaryFenceRecovery | null;
  installedUpdates: () => Pick<
    ReturnType<typeof createInstalledUpdateHost>,
    "resources" | "resourcesOrigin"
  >;
  e2eTunnelClientExecutable: () => string | undefined;
}>;

export type AuthorityStep = Readonly<{
  desktopFacts: DesktopFactsOwner;
  /**
   * The first push, once the core runs and the home of its tunnel client is
   * known. Go admits nothing before it.
   */
  openDesktopFacts: (clientHome: string) => Promise<boolean>;
  desktopAuthority: DesktopAuthority;
  authorityCommands: AuthorityCommands;
}>;

export function composeAuthority(
  base: DesktopBase,
  later: AuthorityStepPorts,
): AuthorityStep {
  const { cells } = base;
  let home: string | null = null;
  const desktopFacts = createDesktopFacts({
    link: () => cells.desk.goCore.get()?.facts ?? null,
    measure: () =>
      measureFacts({
        core: cells.desk.goCore.get(),
        home,
        admission: later.desktopAdmission,
        agent: later.codexAgentOperationActive,
        fence: later.fenceRecovery,
        app: () => ({
          ...later.installedUpdates().resources(),
          image: later.installedUpdates().resourcesOrigin?.execution,
          temp: app.getPath("temp"),
          fixture: later.e2eTunnelClientExecutable(),
          runtime: cells.run.ready.get()?.identity,
        }),
      }),
  });
  const desktopAuthority = createDesktopAuthority({
    link: () => cells.desk.goCore.get()?.documents ?? null,
    facts: desktopFacts,
    activeKind: cells.authority.activeKind,
    agentRunning: later.codexAgentOperationActive,
    transitions: cells.authority.transitions,
    connectorTask: () => later.desktopAdmission().occupied("connector-task"),
    warn: (event, detail) => console.warn(event, detail),
  });
  return {
    desktopFacts,
    openDesktopFacts: (clientHome) => {
      home = clientHome;
      return desktopFacts.changed();
    },
    desktopAuthority,
    authorityCommands: createAuthorityCommands({
      configuration: cells.desk.configuration.get,
      configurationFailure: base.configurationFailure,
      authority: desktopAuthority,
    }),
  };
}
