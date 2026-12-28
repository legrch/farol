import { describe, expect, it } from "vitest";
import { folderWindow } from "../../../../../tests/fixtures/folders";
import {
  connected,
  flowResumes,
  folderSetup,
  hold,
  noteStopped,
  stillOwed,
} from "./flow";

const stop = { kind: "connector.stop", resume: true } as const;
const start = { kind: "connector.start", resume: true } as const;

describe("the folder flow of a window", () => {
  it("is one per window and tells its listeners of each change", () => {
    const w = folderWindow();
    expect(folderSetup(w.facade)).toBe(w.flow);
    let heard = 0;
    const leave = w.flow.subscribe(() => heard++);
    hold(w.flow, true);
    hold(w.flow, false);
    leave();
    hold(w.flow, true);
    expect([heard, w.flow.revision()]).toEqual([2, 3]);
  });

  it("resumes only while a change under way means to", () => {
    const w = folderWindow();
    expect(flowResumes(w.facade)).toBe(false);
    hold(w.flow, true);
    expect(flowResumes(w.facade)).toBe(false);
    let wish = true;
    hold(w.flow, true, () => wish);
    expect(flowResumes(w.facade)).toBe(true);
    wish = false;
    expect(flowResumes(w.facade)).toBe(false);
    hold(w.flow, false);
    expect(flowResumes(w.facade)).toBe(false);
  });

  it("owes the connection until it is back and no change is under way", () => {
    const w = folderWindow();
    noteStopped(w.flow, w.port.snapshot(), true);
    expect(w.flow.stopped).toBe(false);
    w.apply(stop);
    expect(connected(w.port.snapshot())).toBe(false);
    noteStopped(w.flow, w.port.snapshot(), true);
    expect(stillOwed(w.flow, w.port.snapshot())).toBe(true);
    w.flow.busy = true;
    w.apply(start);
    expect(w.flow.stopped).toBe(true);
    expect(stillOwed(w.flow, w.port.snapshot())).toBe(false);
    w.flow.busy = false;
    w.move({});
    expect(w.flow.stopped).toBe(false);
  });
});
