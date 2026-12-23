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
  fenceFact,
  resourcesFact,
  type DesktopFactsOwner,
} from "../host/facts";
import type { SummaryFenceRecovery } from "../recovery/fence";
import type { DesktopBase } from "./base";
import type { ServiceStep } from "./services";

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
    ServiceStep["installedUpdates"],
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
    measure: () => {
      const core = cells.desk.goCore.get();
      if (!core || home === null) return null;
      const admission = later.desktopAdmission();
      const updates = later.installedUpdates();
      const fence = fenceFact(later.fenceRecovery());
      return {
        quit: admission.quitInProgress,
        update: admission.installedUpdateAdmission,
        agent: later.codexAgentOperationActive(),
        configuring: admission.configurationRequests > 0,
        fresh: core.independentSession,
        ...(fence ? { fence } : {}),
        resources: resourcesFact({
          ...updates.resources(),
          image: updates.resourcesOrigin?.execution,
          home,
          temp: app.getPath("temp"),
          fixture: later.e2eTunnelClientExecutable(),
          runtime: cells.run.ready.get()?.identity,
        }),
      };
    },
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
