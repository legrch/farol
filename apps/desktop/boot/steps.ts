import type { RunWitness } from "../../../src/apps/desktop/run-marker";
import type { AuthorityStep } from "./authority";
import type { ChatStep } from "./chat";
import type { composeConfiguration } from "./configuration";
import type { NavigationStep } from "./navigation";
import type { ServiceStep } from "./services";
import type { ShellStep } from "./shell";
import type { StatusStep } from "./status";
import type { TaskStep } from "./tasks";
import type { ViewStep } from "./views";

// What the composition hands to the startup steps.

/** Everything the composition steps built. */
export type DesktopSteps = AuthorityStep &
  TaskStep &
  ShellStep &
  ServiceStep &
  NavigationStep &
  ChatStep &
  ViewStep &
  StatusStep &
  ReturnType<typeof composeConfiguration>;

/** What admission behind the promotion lease found about this launch. */
export type Admission = Readonly<{
  stateRoot: string;
  runWitness: RunWitness;
  freshStartup: boolean;
  previousHostAdmissionReady: boolean;
}>;
