import { expect, it, vi } from "vitest";
import { assembleComputer } from "./assembly";

it("binds the folder picker only on the first computer command", () => {
  const picker = vi.fn();
  const computer = assembleComputer(
    {
      get selectedWorkspace() {
        return picker();
      },
    } as never,
    {} as never,
    () => false,
  );
  expect(computer.configurationHost()).toBe(computer.configurationHost());
  expect(picker).not.toHaveBeenCalled();
  expect(computer.configurationComputer()).toBe(
    computer.configurationComputer(),
  );
  expect(picker).toHaveBeenCalledTimes(1);
});
