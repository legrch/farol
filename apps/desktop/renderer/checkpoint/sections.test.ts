import { expect, it } from "vitest";
import { setupSections, visibleSetupSection } from "./sections";

it("shows the place that was asked for, and the welcome for any other", () => {
  for (const [step] of setupSections)
    expect(visibleSetupSection(step)).toBe(step);
  for (const step of ["finish", null, undefined, 17, {}])
    expect(visibleSetupSection(step)).toBe("overview");
});
