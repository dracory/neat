# Snapshot Testing Implementation Plan

1. Add a reusable `support/assert` snapshot assertion package.
2. Implement `QuerySnapshot` to capture deterministic SQL and query result snapshots.
3. Implement `SchemaSnapshot` to run a migration against its injected schema and capture deterministic table, column, index, foreign-key, and view metadata.
4. Store snapshots as stable JSON files under `testdata/snapshots`, with sanitised test names and optional snapshot names.
5. Add an explicit update mechanism through `UPDATE_SNAPSHOTS=true`; default behavior remains read-only for CI.
6. Add unit coverage for snapshot matching, mismatch detection, updates, query snapshots, and schema snapshots.
7. Document usage in the proposal/README as appropriate, update proposal status, then run formatting, focused tests, full tests, and lint before opening a PR.
