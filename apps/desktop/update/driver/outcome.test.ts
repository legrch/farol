import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  choices,
  failed,
  holding,
  named,
  pipe,
  ready,
} from "../../../../tests/support/update-pipe";

describe("what a lost core leaves unknown", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it.each(["the ready package stays", "the ready package is replaced"])(
    "names a lost local import as its own after its announcement, when %s",
    async (how) => {
      const wire = how.endsWith("replaced") ? await holding() : pipe();
      if (!how.endsWith("replaced")) await wire.ready(choices);
      await wire.publish("3", { phase: "downloading" });
      await wire.effect({ effect: "4", kind: "prepareLocal" });
      await wire.lose();
      expect(wire.driver.snapshot()).toMatchObject(
        failed("UPDATE_LOCAL_IMPORT_UNKNOWN"),
      );
    },
  );

  it("names a lost retention of an import as the import", async () => {
    const wire = pipe({
      prepareLocal: vi.fn(async () => ({ ok: true, update: ready })),
    });
    await wire.ready(choices);
    // The command that asked for the import is still out.
    void wire.driver.prepareLocal();
    await wire.publish("1", { phase: "downloading" });
    await wire.effect({ effect: "2", kind: "prepareLocal" });
    await wire.answered("2");
    await wire.effect({ effect: "3", kind: "retain", package: named });
    await wire.lose();
    expect(wire.driver.snapshot()).toMatchObject(
      failed("UPDATE_LOCAL_IMPORT_UNKNOWN"),
    );
  });
});
