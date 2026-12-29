import { expect, it } from "vitest";
import { installManualAppGateScript } from "./gate";

it("keeps a quoted app name in the manual submission gate", () => {
  const name = 'Farol "Dev"';
  const script = installManualAppGateScript(name);
  expect(script).toContain(JSON.stringify(name));
  expect(script).toContain("preventDefault()");
});
