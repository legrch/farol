import type { ProductConfigurationSnapshot } from "../../../src/pkg/product-settings/contract";
import type { SettingsRules } from "../configuration/policy";
import { resumeComputerConnector, type MarkStep } from "./resumption";

// The resume Farol runs by itself: at launch, and again after a command or a
// delay, when only a saved file mark gives it something to do. One run at a
// time. The owner's Stop is taken at once: it cancels an automatic start, and
// the ordinary Stop then ends whatever this run's connector part still did.

type Resume = typeof resumeComputerConnector;
type ResumeInput = Parameters<Resume>[0];
type ResumePorts = Omit<Parameters<Resume>[1], "checkMark">;

export type AutomaticResumePorts = Readonly<{
  snapshot: () => ProductConfigurationSnapshot | undefined;
  closed: () => boolean;
  verifyWorkspace: ResumePorts["verifyWorkspace"];
  startConnector: ResumePorts["start"];
  /** The present cancellation of a connector start. */
  cancelConnectorStart: () => void;
  /** Go's rules, which decide whether a resume starts. */
  rules: SettingsRules;
  /** The step over an unknown file mark; null without one. */
  checkMark: () => Promise<MarkStep>;
}>;

export function createAutomaticResume(ports: AutomaticResumePorts) {
  // Fixed by the launch: what the resume needs besides the settings.
  let launch: Omit<ResumeInput, "snapshot"> | null = null;
  let queue: Promise<unknown> = Promise.resolve();
  let connectorPart: Promise<unknown> | null = null;
  let stopping = 0;

  /** A drain or a start: what an owner's Stop has to wait for. */
  function connector<T>(work: () => Promise<T>): Promise<T> {
    const done = work().finally(() => {
      connectorPart = null;
    });
    connectorPart = done.catch(() => undefined);
    return done;
  }

  function resume(
    input: ResumeInput,
    run: ResumePorts,
    atLaunch = true,
  ): ReturnType<Resume> {
    const { snapshot: _snapshot, ...fixed } = input;
    launch = fixed;
    const next = queue.then(() =>
      resumeComputerConnector(input, {
        ...run,
        // Only the launch goes on to the plain resume without a mark.
        checkMark: async () =>
          (await ports.checkMark()) ?? (atLaunch ? null : "skipped"),
        start: async () =>
          stopping > 0 ? { ok: false } : connector(() => run.start()),
      }),
    );
    queue = next.catch(() => undefined);
    return next;
  }

  // Before the launch there is nothing to do: its resume looks itself.
  async function again(): Promise<void> {
    const snapshot = ports.snapshot();
    if (!launch || !snapshot) return;
    await resume(
      { ...launch, snapshot },
      {
        rules: ports.rules,
        current: () => ports.snapshot()!,
        mayContinue: () => !ports.closed(),
        verifyWorkspace: ports.verifyWorkspace,
        start: ports.startConnector,
      },
      false,
    ).catch(() => undefined);
  }

  /** Every product command: the owner's Stop first, the mark after its reply. */
  function around<T>(value: unknown, run: () => Promise<T>): Promise<T> {
    let result: Promise<T>;
    if ((value as { kind?: unknown } | null)?.kind === "connector.stop") {
      stopping++;
      if (connectorPart) ports.cancelConnectorStart();
      result = (connectorPart ? connectorPart.then(run) : run()).finally(() => {
        stopping--;
      });
    } else result = run();
    const observe = () => void again();
    void result.then(observe, observe);
    return result;
  }

  return Object.freeze({
    around,
    again,
    resume: (input: ResumeInput, run: ResumePorts) => resume(input, run),
    connector,
    stopping: () => stopping > 0,
  });
}
