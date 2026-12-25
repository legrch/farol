import { describe, expect, it, vi } from "vitest";
import type { OperationsRecorder } from "../renderer/operations-contract";
import type { CodexHostProbe } from "../provider/probe";
import { recordedCodexProbe } from "./codex";

const input = { executablePath: "/fixture/codex", scratchRoot: "/scratch" };

function fixture(probe: () => Promise<unknown>) {
  const record = vi.fn<OperationsRecorder["record"]>();
  const recorded = recordedCodexProbe(
    () => ({ record }),
    probe as () => Promise<CodexHostProbe>,
  );
  const rows = () =>
    record.mock.calls.map(([metadata, outcome, code]) => ({
      metadata,
      outcome,
      code,
    }));
  return { recorded, rows };
}

const supported = { status: "supported" } as const;
const refused = (code: string) => ({ status: "unavailable", code }) as const;
const probed = (
  handoff: object,
  followup: object,
  taskControlsRefused: object = { message: null, interrupt: null },
) => ({
  version: "0.177.4",
  taskSource: { handoff, followup },
  taskControlsRefused,
});
const row = (inspector: string, code: string, outcome = "refused") => [
  {
    metadata: {
      source: "Codex",
      kind: `host.codex-${inspector}-schema`,
      target: {},
    },
    outcome,
    code,
  },
];

describe("recorded Codex probe", () => {
  it("writes nothing for a host every inspector accepts", async () => {
    const answer = probed(supported, supported);
    const f = fixture(async () => answer);
    await expect(f.recorded(input)).resolves.toBe(answer);
    expect(f.rows()).toEqual([]);
  });

  it.each([
    [
      "handoff",
      "CODEX_HOST_HANDOFF_UNAVAILABLE",
      probed(
        refused("CODEX_HOST_HANDOFF_UNAVAILABLE"),
        refused("CODEX_HOST_HANDOFF_UNAVAILABLE"),
      ),
    ],
    [
      "followup",
      "CODEX_HOST_FOLLOWUP_UNAVAILABLE",
      probed(supported, refused("CODEX_HOST_FOLLOWUP_UNAVAILABLE")),
    ],
    [
      "message",
      "CODEX_HOST_MESSAGE_UNAVAILABLE",
      probed(supported, supported, {
        message: "CODEX_HOST_MESSAGE_UNAVAILABLE",
        interrupt: "CODEX_HOST_INTERRUPT_UNAVAILABLE",
      }),
    ],
    [
      "interrupt",
      "CODEX_HOST_INTERRUPT_UNAVAILABLE",
      probed(supported, supported, {
        message: null,
        interrupt: "CODEX_HOST_INTERRUPT_UNAVAILABLE",
      }),
    ],
  ])("writes one row naming the %s inspector", async (inspector, code, out) => {
    const f = fixture(async () => out);
    await f.recorded(input);
    expect(f.rows()).toEqual(row(inspector, code));
  });

  it("says unknown where the inspector could not confirm", async () => {
    const code = "CODEX_HOST_TASK_SOURCE_UNCONFIRMED";
    const f = fixture(async () => probed(refused(code), refused(code)));
    await f.recorded(input);
    expect(f.rows()).toEqual(row("handoff", code, "unknown"));
  });

  it("names the baseline inspector and hands the refusal on", async () => {
    const error = Object.assign(new Error("CODEX_HOST_INCOMPATIBLE"), {
      refused: {
        code: "CODEX_HOST_COMPACTION_UNAVAILABLE",
        version: "0.177.4",
      },
    });
    const f = fixture(async () => {
      throw error;
    });
    await expect(f.recorded(input)).rejects.toBe(error);
    expect(f.rows()).toEqual(row("base", "CODEX_HOST_COMPACTION_UNAVAILABLE"));
  });

  it("writes no inspector row for a probe that never reached one", async () => {
    const f = fixture(async () => {
      throw new Error("CODEX_HOST_PROBE_FAILED");
    });
    await expect(f.recorded(input)).rejects.toThrow("CODEX_HOST_PROBE_FAILED");
    expect(f.rows()).toEqual([]);
  });
});
