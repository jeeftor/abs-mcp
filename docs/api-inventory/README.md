# Audiobookshelf API Inventory

This directory holds source-generated API route inventory files for Audiobookshelf.

Generate from a full Audiobookshelf checkout:

```bash
ABS_SOURCE_DIR=/path/to/audiobookshelf ABS_SOURCE_REF=<commit-or-tag> make abs-api-inventory
```

Generate from a single router file:

```bash
ABS_ROUTER_FILE=/path/to/ApiRouter.js ABS_SOURCE_REF=<commit-or-tag> make abs-api-inventory-from-router
```

Outputs:

- `generated/abs-api-inventory.json`
- `generated/abs-api-inventory.md`
- `baseline/abs-api-inventory.json`

Compare the current generated inventory to the baseline:

```bash
make abs-api-inventory-diff
```

Fail when the generated inventory differs from the baseline:

```bash
make abs-api-inventory-check
```

Check the latest upstream Audiobookshelf release without needing a local ABS source checkout:

```bash
make abs-api-release-drift
```

The release drift checker writes generated inventory, diff, metadata, and a reusable GitHub issue body under `/tmp/abs-mcp-api-drift` by default. Override `ABS_DRIFT_OUTPUT` to choose another directory. Use the failing form when drift should stop a local validation or CI command:

```bash
make abs-api-release-drift-check
```

Normal CI runs `make abs-api-inventory-check` to ensure the committed baseline and generated inventory stay consistent. Integration CI runs each fixture suite against both the pinned validated ABS image and the moving `latest` image; update the pinned tag only after validating a reviewed upstream release. The `.github/workflows/abs-api-drift.yml` workflow runs the latest-release check daily, uploads the artifacts, and creates or updates one open `abs-api-drift` issue when the latest upstream release differs from the committed baseline.

The generated inventory is an input to MCP tool design. Do not expose every route as a tool. Use `docs/API_TOOL_ANALYSIS.md` to classify routes into tools, resources, prompts, or deferred endpoints.
