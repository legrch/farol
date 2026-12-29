// What only the desktop knows of a fault, for the support report. Every member
// is one of the report's closed words or numbers: whatever does not fit the
// wire's shape is left out, so nothing of the owner's can ride along and an odd
// value never refuses the whole report.
import type { InstalledUpdateView } from "../../../../src/modules/release/contract/installed";
import {
  validate,
  type SupportEnd,
  type SupportExportRequest,
  type SupportTunnel,
  type SupportUpdate,
} from "../../bridge/wire";

export type SupportHostFacts = Partial<
  Pick<
    SupportExportRequest,
    "osVersion" | "engineSha256" | "update" | "tunnel" | "ends"
  >
>;

export type SupportHostPorts = Readonly<{
  systemVersion: () => string | undefined;
  // The engine this application was built with.
  engine: () => Readonly<{ binary: Readonly<{ sha256: string }> }>;
  update: () => InstalledUpdateView;
  // The tunnel as last known; null before the desktop has one.
  tunnel: () => Readonly<{
    // False where no engine answers: then the rest is what was last known.
    current: boolean;
    running?: boolean;
    wasRunning?: boolean;
    unresolved: boolean;
    exit?: Readonly<{ exited: boolean; code?: number; signal?: string }>;
  }> | null;
  ends: () => readonly SupportEnd[];
}>;

// The patterns of the wire's two plain members, which validate() cannot be
// asked about alone.
const systemVersionShape = /^[0-9]{1,3}(\.[0-9]{1,4}){0,3}$/u;
const sha256Shape = /^[a-f0-9]{64}$/u;

// The required members of a definition, with every optional one that fits it.
function closed<T extends object>(
  name: "SupportUpdate" | "SupportTunnel" | "SupportEnd",
  required: object,
  optional: Readonly<Record<string, unknown>>,
): T | undefined {
  if (!validate(name, required)) return undefined;
  let value: object = required;
  for (const [key, each] of Object.entries(optional)) {
    if (each === undefined || each === null) continue;
    const next = { ...value, [key]: each };
    if (validate(name, next)) value = next;
  }
  return value as T;
}

export function supportHostFacts(ports: SupportHostPorts): SupportHostFacts {
  const facts: {
    -readonly [K in keyof SupportHostFacts]: SupportHostFacts[K];
  } = {};
  // One owner that cannot answer costs its own fact, not the report.
  const read = (add: () => void) => {
    try {
      add();
    } catch {
      // The report is wanted most when something is broken.
    }
  };
  read(() => {
    const version = ports.systemVersion();
    if (version !== undefined && systemVersionShape.test(version))
      facts.osVersion = version;
  });
  read(() => {
    const { sha256 } = ports.engine().binary;
    if (sha256Shape.test(sha256)) facts.engineSha256 = sha256;
  });
  read(() => {
    const view: Readonly<Record<string, unknown>> = ports.update();
    const update = closed<SupportUpdate>(
      "SupportUpdate",
      { phase: view.phase },
      {
        code: view.code,
        blockedBy: view.blockedBy,
        version: view.version,
      },
    );
    if (update) facts.update = update;
  });
  read(() => {
    const seen = ports.tunnel();
    if (!seen) return;
    const tunnel = closed<SupportTunnel>(
      "SupportTunnel",
      { current: seen.current, unresolved: seen.unresolved },
      {
        // Never "running" of a tunnel that nobody read now.
        running: seen.current ? seen.running : undefined,
        wasRunning: seen.current ? undefined : seen.wasRunning,
        exited: seen.exit?.exited,
        exitCode: seen.exit?.code,
        signal: seen.exit?.signal,
      },
    );
    if (tunnel) facts.tunnel = tunnel;
  });
  read(() => {
    const ends = ports.ends().flatMap((end) => {
      const { at, source, phase, event, code, state, forced } = end;
      const kept = closed<SupportEnd>(
        "SupportEnd",
        { at, source, phase, event, code, state, forced },
        { exitCode: end.exitCode, signal: end.signal },
      );
      return kept ? [kept] : [];
    });
    if (ends.length > 0) facts.ends = ends;
  });
  return facts;
}
