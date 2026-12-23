import { expect, it } from "vitest";
import { composition, lends } from "../support/composition";

// The local runtime step is tested in apps/desktop/runtime/start.test.ts with
// injected ports. Nothing else checks which cells and owners main lends it, so
// this asserts the wiring as text; it executes nothing from the composition.

it("lends the runtime start its cells and the owners main already holds", () => {
  const views = composition("views").replace(/\s+/g, " ");
  const begin = views.indexOf("const startRuntime = createRuntimeStart({");
  expect(begin).toBeGreaterThanOrEqual(0);
  const call = views.slice(begin, views.indexOf("});", begin));
  expect(call).toContain(lends("runtimeStopping"));
  for (const lent of [
    "desktopAdmission: done.desktopAdmission",
    "setRuntime: cells.run.ready.set",
    "setRuntimeState: cells.run.state.set",
    "activeDesktopIdentity",
    "installedUpdates: done.installedUpdates",
  ])
    expect(call).toContain(` ${lent},`);
});
