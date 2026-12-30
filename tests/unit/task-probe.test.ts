import { expect, it } from "vitest";
import { taskProbeScript } from "../support/probe";

it("quotes the prompt and the baseline message IDs independently", () => {
  const text = 'line 1\n"quoted"';
  const ids = ['a"b', "c"];
  const script = taskProbeScript(text, ids);
  expect(script).toContain(JSON.stringify(text));
  expect(script).toContain(JSON.stringify(ids));
});
