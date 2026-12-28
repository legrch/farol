import { expect, it } from "vitest";
import { connectionRefusal } from "./refusals";

const said = (id: string, code: string) =>
  connectionRefusal({ id, state: "refused", code });

it("says of a connection that it was not made, and of a Stop that nothing changed", () => {
  const code = "AUTHORITY_CHANGE_IN_PROGRESS";
  expect(said("settings:connector.start:", code)).toMatch(/^Not connected:/u);
  expect(said("settings:connector.stop:", code)).toMatch(/^Not changed:/u);
  expect(said("settings:connector.check-health:", code)).toBeNull();
  expect(said("settings:computer.update-access:one", code)).toBeNull();
});

it("says the sentence of every step first, and nothing of a code it does not know", () => {
  expect(
    said("settings:connector.start:", "AUTHORITY_STOP_UNFINISHED"),
  ).toMatch(/^Not connected: an earlier change/u);
  expect(said("settings:connector.start:", "OTHER")).toBeNull();
});
