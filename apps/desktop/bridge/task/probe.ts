import { randomUUID } from "node:crypto";
import type { Client } from "../client.ts";
import {
  validate,
  type Json,
  type TaskCodexHost,
  type TaskCodexProbeResponse,
} from "../wire.ts";

// Go bounds each of the two runs, 5 s and 15 s, and reads the executable around
// them; the wire allows no longer call.
const PROBE_TIMEOUT_MS = 30_000;

export type CodexHostContract = Readonly<{
  version: string;
  protocol: "codex-app-server/v2";
  schemaSha256: string;
  capabilities: Readonly<{
    dynamicTools: true;
    correlatedToolCalls: true;
    descendantObservation: true;
    collabObservation: true;
    compaction: true;
  }>;
}>;

export type CodexHandoffHostContract = Readonly<{
  version: string;
  protocol: "codex-app-server/v2";
  schemaSha256: string;
  projectBoundCreateStatus: true;
}>;

export type CodexSchemaWitness<Kind extends string> = Readonly<{
  kind: Kind;
  protocol: "codex-app-server/v2";
  baseSchemaSha256: string;
  schemaSha256: string;
}>;

type TaskSourceFailure =
  | "CODEX_HOST_SCHEMA_UNSAFE"
  | "CODEX_HOST_SCHEMA_INVALID"
  | "CODEX_HOST_HANDOFF_UNAVAILABLE"
  | "CODEX_HOST_FOLLOWUP_UNAVAILABLE"
  | "CODEX_HOST_TASK_SOURCE_CHANGED"
  | "CODEX_HOST_TASK_SOURCE_UNCONFIRMED";

// What the two further control proofs may be refused with. It is held in memory
// only, so the saved handoff and follow-up codes stay what they are.
type TaskControlRefusal =
  | TaskSourceFailure
  | "CODEX_HOST_MESSAGE_UNAVAILABLE"
  | "CODEX_HOST_INTERRUPT_UNAVAILABLE";

/** Generated source evidence only; neither a serving grant nor Task admission. */
export type CodexTaskSourceWitness<T> = Readonly<{
  executablePath: string;
  executableSha256: string;
  baseSchemaSha256: string;
}> &
  (
    | Readonly<{ status: "supported"; contract: T }>
    | Readonly<{ status: "unavailable"; code: TaskSourceFailure }>
  );

export type CodexHostProbe = CodexHostContract &
  Readonly<{
    executablePath: string;
    executableSha256: string;
    taskSource: Readonly<{
      handoff: CodexTaskSourceWitness<CodexHandoffHostContract>;
      followup: CodexTaskSourceWitness<
        CodexSchemaWitness<"codex-followup-schema/v1">
      >;
    }>;
    // What was proven of the further controls of a handed off task: without the
    // message one it gets no create and no follow-up, without the interrupt one
    // no stop. Go holds them for its publications; no saved form has a place.
    // messageLacking says that Codex was read and has no message proof, which
    // gives a lost message up for good: a read that failed says nothing.
    taskControls: Readonly<{
      messageLacking?: true;
      message?: CodexSchemaWitness<"codex-message-schema/v1">;
      interrupt?: CodexSchemaWitness<"codex-interrupt-schema/v1">;
    }>;
    // Why one is missing although the saved project handoff is supported.
    taskControlsRefused: Readonly<{
      message: TaskControlRefusal | null;
      interrupt: TaskControlRefusal | null;
    }>;
  }>;

export type CodexHostCheck = (
  input: Readonly<{
    executablePath: string;
    expectedDiscovery?: Readonly<{ canonicalPath: string; sha256: string }>;
    /** Gives the check up: it is waited for no more and fails. */
    signal?: AbortSignal;
  }>,
) => Promise<CodexHostProbe>;

const failed = () => new Error("CODEX_HOST_PROBE_FAILED");

// The one message every caller reads, with the baseline check that refused and
// the version it refused: the support row and the owner's sentence need both.
function refusal(answer: TaskCodexProbeResponse): Error {
  if (answer.host !== undefined || answer.code === undefined) return failed();
  if (answer.code !== "CODEX_HOST_INCOMPATIBLE") return new Error(answer.code);
  return Object.assign(new Error(answer.code), {
    refused: {
      code: /^CODEX_HOST_[A-Z_]+$/u.test(answer.check ?? "")
        ? answer.check
        : answer.code,
      version: answer.version ?? null,
    },
  });
}

// A proof carries its contract and a missing one its code, never both.
function closed(host: TaskCodexHost): boolean {
  return [host.taskSource.handoff, host.taskSource.followup].every((source) =>
    source.status === "supported"
      ? source.contract !== undefined && source.code === undefined
      : source.contract === undefined && source.code !== undefined,
  );
}

// Transport only: Task's Go owner runs the program and reads what it proves. A
// check whose answer does not come, or is not understood, failed.
export class CodexProbeBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  readonly probe: CodexHostCheck = async (input) => {
    const { signal } = input;
    if (signal?.aborted) throw failed();
    let giveUp = () => {};
    const given = new Promise<never>((_resolve, reject) => {
      giveUp = () => reject(failed());
      signal?.addEventListener("abort", giveUp, { once: true });
    });
    try {
      return await Promise.race([given, this.asked(input)]);
    } finally {
      signal?.removeEventListener("abort", giveUp);
    }
  };

  private async asked(
    input: Parameters<CodexHostCheck>[0],
  ): Promise<CodexHostProbe> {
    const context = { ...this.client.verifiedContext };
    const id = randomUUID();
    const expected = input.expectedDiscovery;
    let outcome;
    try {
      outcome = await this.client.request(
        "task.codex.probe",
        {
          executablePath: input.executablePath,
          ...(expected ? { expected: { ...expected } } : {}),
        } satisfies Json,
        // A check that outlives its caller ends this call, not the connection.
        { id, timeoutMs: PROBE_TIMEOUT_MS, late: () => undefined },
      );
    } catch {
      throw failed();
    }
    const current = this.client.verifiedContext;
    if (
      !validate("Outcome", outcome) ||
      outcome.requestId !== id ||
      outcome.operationId !== undefined ||
      outcome.context.profileId !== context.profileId ||
      outcome.context.backendGeneration !== context.backendGeneration ||
      current.profileId !== context.profileId ||
      current.backendGeneration !== context.backendGeneration ||
      outcome.status !== "ok" ||
      !validate("TaskCodexProbeResponse", outcome.data)
    )
      throw failed();
    const answer = outcome.data as unknown as TaskCodexProbeResponse;
    if (answer.status === "refused") throw refusal(answer);
    const { host } = answer;
    if (!host || answer.code !== undefined || !closed(host)) throw failed();
    const { taskControlsRefused: refused } = host;
    return {
      ...(host as unknown as Omit<CodexHostProbe, "taskControlsRefused">),
      taskControlsRefused: {
        message: (refused.message ?? null) as TaskControlRefusal | null,
        interrupt: (refused.interrupt ?? null) as TaskControlRefusal | null,
      },
    };
  }
}

/** The check over the engine that runs now; without one it failed. */
export function engineCodexCheck(
  core: () => Readonly<{ codexProbe: CodexProbeBridge }> | null | undefined,
): CodexHostCheck {
  return async (input) => {
    const bridge = core()?.codexProbe;
    if (!bridge) throw failed();
    return bridge.probe(input);
  };
}
