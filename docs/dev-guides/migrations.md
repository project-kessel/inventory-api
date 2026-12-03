## Database Migrations

Inventory uses gormigrate on top of GORM

### Running migrations
```sh
make migrate
# or
./bin/inventory-api migrate --config .inventory-api.yaml
```

OpenShift deployments expose the `MIGRATIONS_ENABLED` template parameter. When
multiple namespaces share one database, set it to `true` in exactly one
namespace and `false` in the others. A disabled migration init container exits
successfully without connecting to the database, allowing the application
container to start without competing for the migration advisory lock.

Within the migration-owning namespace, every rolling pod may start its migration
init container. Competing migrators poll `pg_try_advisory_lock` with jitter so
only one runs migrations while the others remain outside PostgreSQL lock waits.
Do not replace this with blocking `pg_advisory_lock`: its waiter can deadlock
with `CREATE INDEX CONCURRENTLY` while PostgreSQL waits for old virtual
transactions.

This parameter controls migration ownership but does not coordinate deployment
ordering. Deploy the migration-owning namespace first and wait for its migration
init container to complete before deploying namespaces where migrations are
disabled.

### Adding a new migration
*  Create a file under `internal/data/migrations/schema/` named `YYYYMMDDHHMMSS_<short_name>.go`.
  * Example: `Oct 23 2025 at 3:00pm` would be `20251023150000`
  * Migration IDs must be strictly increasing. If you create a migration, submit an MR, and another MR is merged before yours is able to be merged, you must update the ID to represent a date later than any previous migration.
* Export a function that returns `*gormigrate.Migration { ID, Migrate, Rollback }`.
* Add your function to `MigrationsList` in `internal/data/migrations/migration.go`.

Tips:
- Your migration's name should be used in the file name and in the function name and should adequately represent the actions your migration is taking. If your migration is doing too much to fit in a name, you should consider creating multiple migrations.
- Use inline structs (or explicit SQL) inside each migration to represent the schema at that point in time.

### Idempotent migrations

Gormigrate runs each migration without a wrapping transaction (`UseTransaction: false` in the engine, required for `CONCURRENTLY` DDL), and no migration opens its own. Each statement commits on its own, so a multi-statement migration that fails partway leaves earlier statements applied.

Gormigrate also treats a migration as successful as soon as its SQL returns success, and it never calls `Rollback` for a migration it has recorded. Not every operation fails atomically with the statement that ran it: work can continue after the statement returns, and a failure that surfaces afterwards leaves the migration recorded as applied while the change never completed. The deadlock during concurrent index creation in production is the motivating example: the migration was recorded as successful even though the index was never validly created, and `Rollback` was never called.

Because gormigrate will not clean up after these failures, write every migration so it recovers from its own partial state:

- `Migrate` should clean up remnants of a previous failed attempt before creating. For an index, drop it first, then create it:

  ```go
  Migrate: func(tx *gorm.DB) error {
      if tx.Name() == "postgres" {
          if err := tx.Exec(`DROP INDEX CONCURRENTLY IF EXISTS my_idx`).Error; err != nil {
              return err
          }
          return tx.Exec(`CREATE INDEX CONCURRENTLY my_idx ON my_table (my_column)`).Error
      }
      return tx.Exec(`CREATE INDEX IF NOT EXISTS my_idx ON my_table (my_column)`).Error
  },
  ```

  Do not rely on `CREATE INDEX CONCURRENTLY IF NOT EXISTS` for this. An index left invalid by a failed build still exists, so `IF NOT EXISTS` skips it and the invalid index stays in place.
- `Rollback` must cleanly reverse the change and be safe to run more than once (`DROP INDEX IF EXISTS`).

See `internal/data/migrations/schema/20261005120000_reporter_representations_history_idx.go` for a complete example.

Idempotency is also what makes it possible to recover a recorded-but-failed migration by re-running it, so treat it as a requirement rather than a nicety.

### Deployment and rollback compatibility

Every migration must remain backward compatible with previously released application versions. Deploy schema changes before the application behavior that depends on them, and use an expand-and-contract sequence when a change cannot be made compatibly in one step. Any exception requires explicit human approval and a documented rollout and recovery plan.

- Keep the migration and its dependent application behavior in separate commits so either application change can be cherry-picked or reverted independently.
- Expand first by adding compatible tables, columns, or indexes. Switch application reads and writes in a later change. Treat any incompatible contract step as an exception requiring explicit human approval.
- Treat applied migrations as immutable. Do not edit, delete, reorder, or roll back an applied migration during incident recovery. Correct it with a new forward migration. A migration that was recorded but not fully applied is the one potential exception; recovery procedures are documented in the internal "Inventory API Database Change Process" in InScope.
- Application rollback must remain possible after a backward-compatible migration. Migration execution and bookkeeping must not make an otherwise compatible older application undeployable.

### Data Backfills
Keep migration files focused on structure (schema) changes and ensure they execute quickly. Because migrations run during the application startup phase, long-running operations will block the service from launching and may cause deployment timeouts. If you need to perform a large data backfill or heavy transformation, use a migration only to add the necessary columns, then handle the actual data processing separately using a background worker or a one-off Kubernetes Job after the deployment succeeds.

### Models in Migrations

Models should be represented inline in the migration file and separately in the data layer code that is used to create/update/delete resources for the associated models.

**Do not import models from the data layer**. When a migration imports from the data layer and uses models defined in it, the migration may work the first time it is run. Eventually, the models could change so that the migration breaks, causing any new deployments to fail on old migrations. Migrations are intended to be self-contained and should not rely on the data layer code. They are snapshots of the associated schema at a given point in time.

## Migration tests

By default our continuous integration pipeline runs all migrations in order against a fresh postgres database in a container. See `.github/workflows/migration-test.yml` for more details.

In addition due to the nature of migrations being run at application startup, migrations will also be run during our e2e tests.

In most cases, it shouldn't be necessary to create an explicit test for a migration. However, if a migration poses a significant risk you can write targeted tests using the migration helpers.

- Use `data.MigrateTo(db, logger, "<migration_id>")` to migrate up to and including a specific migration (for e2e, this is Postgres-only)
- Insert any rows needed to exercise your migration logic
- Run the remaining migrations by calling `data.Migrate(db, logger)` to apply all subsequent migrations up to the latest.

This pattern lets you test that your migration behaves correctly when applied on top of existing data.

### Performance testing complex changes

CI migration tests run against a fresh, empty database. They validate that migrations apply correctly, not how they behave against production-scale data.

For complex schema changes, index builds on large tables, or any change that may take a long time when large datasets are involved, validate in the performance environment before promotion:

1. Create an appropriate Jira card describing the change and what needs to be validated.
2. Reach out in the perf team in Slack for assistance getting started.
3. Validate that the migration:
   - Completes within deployment timeouts
   - Does not cause lock contention or deadlocks under load
   - Leaves the service able to start and serve traffic afterwards

For more details on performance testing, review the **Inventory API Database Change Process** guide available in our InScope docs.

## Auditing applied migrations

Gormigrate tracks migrations via the `migrations` table which can be used to audit applied migrations.

```sql
SELECT * FROM migrations;
```
