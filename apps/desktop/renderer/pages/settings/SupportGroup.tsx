import { Group } from "../../kit/Group";
import { Command } from "../../command/controls/Command";
import { type Actions } from "../../command/dispatch/actions";
// Also shown where the settings were never read and no page can stand.
export function SupportGroup({ actions }: { actions: Actions }) {
  return (
    <Group title="Something wrong?">
      <p className="description">
        Save a support file and attach it to a GitHub issue. It holds no
        messages, keys or file contents.
      </p>
      <Command actions={actions} command={{ kind: "support.export" }}>
        Save support file…
      </Command>
    </Group>
  );
}
