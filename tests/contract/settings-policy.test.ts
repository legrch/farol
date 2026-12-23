// Go's settings and connector record rules over the real bridge: every recorded
// row is asked of `farol serve`. The rows where Go answers otherwise on purpose
// are replayed by the domain tests.
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

import type { SettingsChange } from "../../apps/desktop/configuration/policy";
import {
  settingsCommand,
  SettingsPatchSchema,
} from "../../apps/desktop/configuration/policy";
import { goSettingsRules } from "../support/rules";

type Json = Record<string, unknown>;
const NOW = "2026-12-23T10:00:00.000Z";

const rows = <Row>(name: string): Row[] =>
  (
    JSON.parse(
      readFileSync(
        new URL(`../fixtures/${name}.json`, import.meta.url),
        "utf8",
      ),
    ) as { cases: Row[] }
  ).cases;

async function ask(facts: Json, kind: string, input: Json) {
  return goSettingsRules(
    facts.revision as number,
    JSON.stringify(facts),
    settingsCommand({ kind, now: NOW, input } as SettingsChange),
  );
}

describe("computer.settings.policy", () => {
  it("answers every Computer settings row", async () => {
    const cases = rows<{
      name: string;
      state: Json;
      command: Json & { kind: string };
      refusal?: string;
      patch?: Json;
      difference?: string;
    }>("computer-settings-cases");
    let asked = 0;
    for (const row of cases) {
      if (row.difference !== undefined || row.command.kind === "load") continue;
      asked += 1;
      const { kind, connector, ...input } = row.command;
      const facts: Json = { ...row.state };
      const record = connector as
        | { runtime: string; connectUnknown: boolean; appPending: boolean }
        | undefined;
      if (record) {
        facts.connector = {
          ...(record.runtime ? { runtime: { state: record.runtime } } : {}),
          appVerificationPending: record.appPending,
        };
        facts.connect = { outcomeUnknown: record.connectUnknown };
      }
      const ruling = await ask(facts, kind, input);
      if (row.refusal !== undefined)
        expect(ruling, row.name).toEqual({
          status: "refused",
          code: row.refusal,
        });
      else {
        expect(ruling.status, row.name).toBe("answered");
        if (ruling.status === "answered") {
          const patch = JSON.parse(ruling.patch) as Json;
          expect(patch, row.name).toEqual(row.patch ?? {});
          // The desktop applies only this shape.
          expect(SettingsPatchSchema.parse(patch), row.name).toEqual(patch);
        }
      }
    }
    expect(asked).toBeGreaterThan(50);
  }, 120_000);

  it("answers every connector record row", async () => {
    const widen = (row: Json) => {
      const computer = row.computer as Json;
      return {
        revision: row.revision,
        computer: {
          generation: computer.generation,
          workspaces: computer.workspaces,
        },
        step: { verified: computer.verified },
        connector: row.connector,
        connect: row.connect,
      };
    };
    let asked = 0;
    for (const row of rows<{
      name: string;
      op: string;
      settings: Json;
      input?: Json;
      answer: { delta?: Json; refusal?: string };
      difference?: string;
    }>("connector-record-cases")) {
      // Invalidation is a step of apply, not a rule of its own.
      if (row.difference !== undefined || row.op === "invalidate") continue;
      asked += 1;
      const input = { ...row.input };
      for (const name of ["next", "after"])
        if (input[name]) input[name] = widen(input[name] as Json);
      const ruling = await ask(widen(row.settings), row.op, input);
      expect(
        ruling.status === "answered"
          ? { delta: JSON.parse(ruling.patch) as Json }
          : { refusal: ruling.code },
        row.name,
      ).toEqual(row.answer);
      if (ruling.status === "answered") {
        const patch = JSON.parse(ruling.patch) as Json;
        expect(SettingsPatchSchema.parse(patch), row.name).toEqual(patch);
      }
    }
    expect(asked).toBeGreaterThan(100);
  }, 120_000);

  it("refuses a request outside the closed set", async () => {
    await expect(ask({ revision: 1 }, "confirm", {})).resolves.toEqual({
      status: "refused",
      code: "invalid_ingress_request",
    });
  });
});
