# Configuration and runtime model discovery

Configured policy is intent.
The selected Codex App Server's `model/list` is a runtime observation, not proof
of account identity, entitlement, quota, or successful inference.

## One configuration file

The filename is **config.json**, in the existing isolated preview state root:
`<Farol userData>/farol-state/config.json`. Bundle IDs, state
roots, browser partitions and V0 paths do not change. Internal
`ProductSettingsStore` and schema names stay stable to avoid an unrelated API
rename. The existing schema/revision and other settings remain in the document.

Only the task policy subsection is shown here. This is illustrative data, not a
claim that these models are currently available on any particular account:

```json
{
  "tasks": {
    "defaultHarness": "codex",
    "harnesses": {
      "codex": {
        "defaultModel": "luna",
        "models": {
          "luna": { "model": "gpt-6-luna", "defaultEffort": "high" },
          "sol": { "model": "gpt-6-sol", "defaultEffort": "high" }
        }
      }
    }
  }
}
```

No lead/worker profiles or compiled model-name enum is added. Explicit selections
may override alias and effort, but never bypass the configured harness/model
mapping. Adding a model to a supported harness needs only a config edit and a
supported restart/reload, not a new binary. A new harness still needs implemented
transport support. The Claude fixture-only route is not enabled by this change.

Close the preview before editing. The store and sealed connector load a snapshot;
editing the file behind a running app is not a supported hot-reload mechanism.
A normal fresh install produces only config.json. If product-settings.json exists,
startup and writes report CONFIG_RENAME_REQUIRED rather than creating defaults,
merging sources, or overwriting either file. With **all preview processes closed**,
the owner may rename the old file to config.json in the same directory if the
new name is absent. If both exist, reconcile them deliberately before reopening.
No automatic migration or installed-profile edit is performed. Promotion also
checks the old filename so pending obligations cannot disappear during the rename.
Do not run an older preview against the renamed state and expect compatibility.

## Runtime catalogue

The desktop reads no catalogue. The reader of the TypeScript task chain, its
display cache and the command behind "Refresh models" were removed on 2026-12-25;
no window sent the command. Go reads `model/list` of the selected Codex before it
hands a task over (`apps/engine/modules/task/infra/clients/codex/catalogue.go`,
using the shared reader in `apps/engine/modules/task/infra/clients/catalogue/page.go`),
in the route that is [switched off as it is](reference/modules/task/handoff.md).

The configured concrete string is matched against **Model.model**, never Model.id,
displayName, substring, upgrade suggestion or another configured alias. A
catalogue that failed or is partial makes availability **unknown**, never absent,
and is never a reason to use a fallback model.

Explicit effort wins, then configured defaultEffort.

Protocol reference: [Codex App Server](https://developers.openai.com/codex/app-server),
model/list and thread/turn lifecycle; checked 2026-09-28. Compare the selected
installed host schema before treating newer documented fields as implemented.
