# Query Optimization Implementation Plan

1. Correct the proposal using the source audit: nested paths and multiple relation names are missing, pool methods are not part of this ORM layer, and relation correctness comes before optimization.
2. Surface eager-loading failures, reject unknown relation names, honor `TableName()`, apply soft-delete filters and global scopes to related models, and isolate relation constraints so `OrWhere` cannot escape the required parent membership predicate.
3. Batch belongs-to, has-one, and has-many loading with `IN` queries; split oversized key lists for database parameter limits; preserve today's per-parent `Limit`/`Offset` constraint semantics by deliberately falling back to per-parent relation queries for those constraints.
4. Batch many-to-many loading as one pivot-membership query plus one related-model query per key batch, then distribute rows in memory.
5. Implement nested eager-loading paths on top of the batched tree (`Posts.Comments`) and treat additional string arguments to `With("Posts", "Profile")` as independent relations.
6. Correct `WithCount`/`WithExists` relation table resolution, soft-delete filtering, constraint grouping, and computed-alias projection.
7. Leave automatic join collapsing out: joining multiple has-many relations multiplies rows and batched loading already removes the N+1 problem.
8. Move performance monitoring ownership to `query-analyzer.md`; split connection-pool health checks into a separate proposal.
9. Add acceptance coverage for exact query counts, nested loading, error propagation, soft deletes, constraint grouping, per-parent limits, custom table names, and many-to-many distribution; run focused tests, full tests, and lint.
