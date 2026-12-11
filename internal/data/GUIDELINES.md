# Infrastructure Layer Guidelines (Data/Persistence)

This file covers the data layer under `internal/data/`. For database driver configuration, see `internal/storage/GUIDELINES.md`. For cross-cutting concerns, see `internal/GUIDELINES.md`.

## Model Structure and Conventions

### Field Size Constants
Use predefined field size constants from `internal/data/model/common.go`:
- `MaxFieldSize128/256/512/1024` for string fields
- Specific constants like `MaxLocalResourceIDLength`, `MaxReporterTypeLength`
- Consistent min value constants: `MinVersionValue`, `MinGenerationValue`, `MinCommonVersion`

### GORM Model Patterns

**Primary Keys:**
- Always use `uuid.UUID` with `gorm:"type:uuid;primaryKey"`
- No auto-incrementing IDs - UUIDs only

**String Field Sizing:**
```go
ReporterType string `gorm:"size:128;not null"`
APIHref      string `gorm:"size:512;not null"`
```

**Composite Keys and Indexes:**
```go
// Multi-column unique index with priorities
LocalResourceID string `gorm:"size:256;index:reporter_resource_key_idx,unique;index:reporter_resource_search_idx,priority:1;not null"`
```

**JSONB for Flexible Data:**
```go
Data internal.JsonObject `gorm:"type:jsonb"`
```

**Check Constraints:**
```go
Version uint `gorm:"type:bigint;check:version >= 0"`
```

## Database Schema Design

### Core Tables
- **resource**: Root entity with UUID, type, common_version, consistency_token
- **reporter_resources**: Links resources to reporters with composite natural key
- **reporter_representations**: Versioned reporter-specific data
- **common_representations**: Versioned common representation data

### Composite Key Design
ReporterResourceKey combines 4 fields to uniquely identify resources:
- LocalResourceID, ReporterType, ResourceType, ReporterInstanceID
- Creates both unique and search indexes with explicit priorities

### Foreign Key Relationships
```go
ReporterResource ReporterResource `gorm:"constraint:OnUpdate:CASCADE,OnDelete:CASCADE;foreignKey:ReporterResourceID;references:ID"`
```

## Transaction Management

### Serializable Transaction Pattern
Always use the transaction manager for consistency:
```go
err = tm.HandleSerializableTransaction("operation_name", db, func(tx *gorm.DB) error {
    // Database operations here
    return nil
})
```

**Key Features:**
- Automatic retry on serialization failures (PostgreSQL error 40001, SQLite ErrError)
- Configurable max retry attempts (`MaxSerializationRetries`)
- Metrics collection for failures and exhaustions
- Isolation level: `sql.LevelSerializable`

**See also:** [Serializable Isolation Level Guide](../../docs/dev-guides/serializable-isolation-level.md) for best practices and configuration details.

**Rules:**
- Always use `HandleSerializableTransaction` for resource CRUD operations
- Keep transactions lean - avoid complex multi-table operations in single transaction
- All reads MUST be within the same transaction as writes for conflict detection
- Never use explicit locks (`SELECT FOR UPDATE`) - serializable isolation provides protection
- Configure `max-serialization-retries` (default: 10) based on contention analysis

### Transaction Manager Interface
```go
type TransactionManager interface {
    HandleSerializableTransaction(operationName string, db *gorm.DB, txFunc func(tx *gorm.DB) error) error
}
```

### Transaction Error Handling

#### Serialization Failures
- Auto-retry on PostgreSQL error code `40001` and SQLite `ErrError`
- Track metrics: `SerializationFailures` and `SerializationExhaustions`
- Maximum retry attempts configurable via `maxSerializationRetries`

#### Outbox Pattern
- Wrap marshaling/unmarshaling errors: `fmt.Errorf("failed to marshal WAL message: %w", err)`

## Outbox Pattern Implementation

### Publisher Modes
- **WAL Mode** (`outbox-mode=wal`): PostgreSQL logical decoding via `pg_logical_emit_message`. Required for the Debezium/Kafka consumer pipeline. The PostgreSQL test container runs `wal_level=logical` so tests exercise the real publisher; `outboxeventsrepository_test.go` verifies the emitted message through a logical replication slot.
- **None Mode** (`outbox-mode=none`): No-op publisher. Use with SQLite or any deployment without a consumer pipeline. Resource writes succeed but no events are emitted.

### WAL Implementation
```go
// Message published within transaction boundary; error must be captured and returned
if err := tx.Exec("SELECT pg_logical_emit_message(true, ?, ?)", prefix, content).Error; err != nil {
    return fmt.Errorf("failed to emit WAL message: %w", err)
}
```

WAL mode only works with PostgreSQL. SQLite (available as an explicit test fallback via `TEST_DB=sqlite`, and for standalone deployments) does not support `pg_logical_emit_message` — use `outbox-mode=none` instead.

### Publisher Function Pattern
```go
type OutboxPublisher func(tx *gorm.DB, event *model_legacy.OutboxEvent) error
```

### Publishing Strategy
- **WAL logical decoding** for PostgreSQL deployments with a consumer pipeline (`storage.OutboxModeWAL`)
- **No-op** for SQLite or standalone deployments without a consumer (`storage.OutboxModeNone`)
- **Message format** defined by `walOutboxMessage` for WAL mode, ensuring compatibility with the Debezium Outbox Event Router SMT

### Transaction Coordination
- **Outbox events** created within same transaction as domain changes
- **UUID generation** using V7 for time-ordered IDs
- **Payload preservation** using `internal.JsonObject` for flexible content

## Migration System

### Gormigrate Integration
- Uses `go-gormigrate/gormigrate/v2` for migration management
- Migration table: configurable name with ID and size constraints
- `UseTransaction: false` to enable `CONCURRENTLY` DDL operations

### Advisory Lock Pattern (PostgreSQL)
```go
func WithAdvisoryLock(ctx context.Context, db *gorm.DB, fn func(*gorm.DB) error) error
```

**Critical Design:**
- Dedicated connection holds the advisory lock
- Acquire with a retrying, jittered `pg_try_advisory_lock` loop; do not block
  inside PostgreSQL because an advisory-lock waiter can deadlock with
  `CREATE INDEX CONCURRENTLY`
- GORM operations bound to locked connection via `connWrapper`
- The session passed the caller's context so gorm clones the `Statement` — gorm's `Session` shares the parent's `Statement` (and therefore `ConnPool`) unless `Context`, `PrepareStmt`, or `SkipHooks` is set; without the clone, binding the wrapper would poison the caller's handle after the lock is released
- Prevents concurrent migrations across multiple instances
- Enables non-transactional DDL like `CREATE INDEX CONCURRENTLY`

**Rules:**
- Use dedicated connections for advisory locks to ensure lock ownership
- Bind GORM sessions to specific connections when lock ownership matters
- Always defer connection cleanup even if unlock fails
- Use background context for best-effort unlock operations

### Migration ID Pattern
Use timestamp-based IDs: `20251210120000_initial_schema.go`

### Migration Idempotency
- `Migrate` must clean up partial state from a previous failed attempt before creating, e.g. `DROP INDEX CONCURRENTLY IF EXISTS` followed by `CREATE INDEX CONCURRENTLY`. `CREATE INDEX CONCURRENTLY IF NOT EXISTS` is not sufficient: an index left invalid by a failed build still exists and will be skipped.
- `Rollback` must cleanly reverse the change and be safe to run more than once.

**See:** [Database Migrations Guide](../../docs/dev-guides/migrations.md) for the full idempotency guidance.

### Migration Management
**See:** [Database Migrations Guide](../../docs/dev-guides/migrations.md) for migration creation, execution, and best practices including:
- Creating new migrations with proper naming and timestamps
- Using advisory locks for safe concurrent migration execution
- Rollback procedures and migration validation

**Compatibility rules:**
- Every migration must be backward compatible with previously released application versions so the application can be rolled back without rolling back the database
- Keep schema migrations and dependent application behavior in separate commits so application fixes can be cherry-picked or reverted independently
- Use expand-and-contract across releases for destructive changes
- Any incompatible migration is an exception that requires explicit human approval and a documented rollout and recovery plan
- Applied migrations are immutable; use a new forward migration to correct or reverse an applied change
- Application rollback must remain possible after a backward-compatible migration; migration execution and bookkeeping must not make an otherwise compatible older application undeployable

## Database Configuration

### Multi-Database Support
- **PostgreSQL**: Production database with full feature support
- **SQLite3**: Development/testing with limitations (no WAL outbox)

### Connection Configuration
PostgreSQL DSN building:
```go
// Supports: host, port, dbname, user, password, sslmode, sslrootcert
fmt.Fprintf(dsnBuilder, "host=%s port=%s dbname=%s...", ...)
```

For driver-level connection configuration, see `internal/storage/GUIDELINES.md`.

### Database SSL Configuration
- Support PostgreSQL SSL modes: `disable`, `allow`, `prefer`, `require`, `verify-ca`, `verify-full`
- Configure via `sslmode` and `sslrootcert` connection parameters
- Validate SSL mode against allowed values in options validation

## Database Connection Management

### Connection Pool Strategy
- Use dual database drivers: GORM for ORM operations + pgxpool for direct PostgreSQL operations requiring connection control
- pgxpool used specifically for advanced features like advisory locks in migrations
- No explicit connection pool configuration found - relies on driver defaults

### Connection Pooling
Respect GORM's connection pooling - avoid manual connection management except for advisory locks.

## Query and Repository Patterns

### Repository Structure Queries
Use structured result types for complex joins:
```go
type FindResourceByKeysResult struct {
    ReporterResourceID uuid.UUID `gorm:"column:reporter_resource_id"`
    // ... other fields with explicit column mapping
}
```

### Column Name Constants
Define column names as constants in `common.go`:
```go
const (
    ColumnResourceID     = "id"
    ColumnVersion        = "version"
    ColumnReporterType   = "reporter_type"
)
```

### Index Naming Convention
- Primary composite: `reporter_resource_key_idx`
- Search optimized: `reporter_resource_search_idx`
- Foreign key: `reporter_resource_resource_id_idx`

### Repository Error Patterns

#### Database Error Wrapping
- Detect `gorm.ErrDuplicatedKey` and map to business errors
- Wrap repository errors: `fmt.Errorf("failed to save resource: %w", err)`
- Return sentinel errors for business logic violations

#### Consistency Token Handling
- Skip updates when tokens are empty rather than failing
- Log debug messages for skipped operations
- Separate concerns: token presence vs operation success

## SpiceDB / Relations Integration

### Client Authentication
- Use **OIDC token client** when `EnableOIDCAuth` is true
- Apply **Bearer token** auth via `WithBearerToken()` or `WithInsecureBearerToken()`
  - ⚠️ **Security Warning**: `WithInsecureBearerToken()` bypasses TLS verification and should never be used in production
- Handle **authentication failures** with proper error metrics

### Tuple Operations
- **Convert internal models** to protobuf using `convertTuplesToRelationships()`
- Use **upsert semantics** for CreateTuples to handle existing relationships
- Implement **consistency tokens** for read-after-write guarantees via `UpdateConsistencyToken()`
- Apply **fencing checks** for all tuple operations to prevent race conditions

### Kessel Relations Client (SpiceDB)
- Use gRPC client with proper bearer token authentication
- Implement token caching with 5-minute expiration via `tokenClient`
- Default to `minimize_latency` consistency for non-existent resources
- Use `at_least_as_fresh` consistency when resource exists (with token)

## Schema Validation

### JSON Schema Integration
- **gojsonschema library** for validation with structured error reporting
- **ValidationSchema interface** for consistent validation across different data types
- **Error aggregation**: Combine multiple validation errors into single error message

### Resource Schema Management
- **Schema repository pattern** with in-memory caching
- **Resource type definitions** loaded from tarball during deployment
- **Representation validation** against reporter-specific schemas

## Service Discovery

### ClowdApp Dependencies
- **Optional dependencies** declared in deployment template for SpiceDB
- **Hostname/port resolution** via ClowdApp endpoint configuration
- **Automatic URL construction** for dependent service connections

### Configuration Injection
```go
// Standard pattern for ClowdApp integration
func (o *OptionsConfig) InjectClowdAppConfig(appconfig *clowder.AppConfig) error
```

## Performance Considerations

### Database Type Specifications
```go
DBTypeText   = "text"     // For flexible text
DBTypeBigInt = "bigint"   // For versions/counts
DBTypeJSONB  = "jsonb"    // For structured data
```

### Constraint Usage
- Check constraints for value ranges: `check:version >= 0`
- Unique constraints with conditional WHERE clauses
- Size limits prevent excessive memory usage

## Testing

### Test Database Setup
```go
func NewSQLiteTestDB(t *testing.T, cfg *gorm.Config) *gorm.DB {
    // Unique in-memory DB per test with shared cache
    dsn := fmt.Sprintf(SQLiteInMemoryPattern, testName_timestamp)
}
```

### Test Database Pattern
```go
// SQLite in-memory with shared cache
const SQLiteInMemoryPattern = "file:%s?mode=memory&cache=shared"
```

### Transaction Manager Testing
Use `NewGormTransactionManager` with an isolated test database. Verify persisted state after commit and rollback, error propagation, and PostgreSQL serialization-conflict handling rather than tracking method calls.

### Test Double Strategy

**Prefer real instances over test doubles for persistence.** Data, resource/relationship usecase, and resource-service persistence tests use the production resource repository and transaction manager with an isolated migrated database. The persistence fakes below remain temporarily for consumers awaiting migration; do not add new consumers. Relations collaborators are unchanged in this migration.

| Implementation | Location | Purpose |
|----------------|----------|---------|
| `NewFakeResourceRepository()` | `internal/data/fake_resource_repository.go` | Legacy persistence fake retained until remaining consumers migrate |
| `NewFakeTransactionManager()` | `internal/data/fake_transaction_manager.go` | Legacy no-op transaction fake retained during migration |
| `NewFakeMetricsCollector()` | `internal/metricscollector/fake_metricscollector.go` | No-op OTEL counters for tests that need a `MetricsCollector` shape |
| `NewSimpleRelationsRepository()` | `internal/data/relations_simple.go` | In-process relations behavior (tuples, checks, snapshots) |

Note: `NewInMemorySchemaRepository()` (`internal/data/schema_inmemory.go`) is the **production** schema store, not a fake. It is used directly in tests as a real instance — a good example of preferring the real thing when no external I/O is involved.

Production in-memory adapters are real implementations, not substitutes for testing database-backed persistence. Keep lightweight doubles for unrelated collaborators rather than duplicating SQL, transaction, or representation-history semantics.

### Contract Testing

Exercise resource repository contracts against the production adapter. Use `setupResourceRepository(t)` in `internal/data/resource_repository_test.go` to construct a migrated database, real transaction manager, and backend-appropriate outbox publisher. Use the same database handle for repository operations and explicit transactions. Assert observable results, including reads through fresh repositories after commit or rollback, rather than implementation call counts.

When a port has multiple supported production adapters, share contract tests across those adapters where practical; do not add a fake persistence adapter just for tests. Query-behavior tests live in `resource_repository_query_test.go`; PostgreSQL execution-plan guards in `resource_repository_plan_test.go` exercise bounded representation-history lookups with `EXPLAIN ANALYZE` and skip SQLite.

### Database Testing
- **Backend selection**: Use `testutil.NewTestDB(t, cfg, migrate)` (see `resource_repository_test.go`'s `setupRepositoryDB`) to get a fully migrated database on the backend selected through `TEST_DB`: PostgreSQL via Testcontainers (the default, matching production, RHCLOUD-51816) or in-memory SQLite (the explicit fallback, selected with `TEST_DB=sqlite`, for environments without a container runtime). Pass `nil` as migrate for tests that need no schema (see `transaction_manager_test.go`).
- **PostgreSQL path**: one testcontainer per test binary, one migrated template database per migrate function, and a private database per test copied from that template; run through `make test` or `scripts/testcontainers-run.sh` so the container runtime is detected
- **Isolation**: Each test gets a private database on PostgreSQL and a unique in-memory database on SQLite; databases are dropped with `WITH (FORCE)` on cleanup
- **Migrations**: `NewTestDB` runs them for you (once per test binary on PostgreSQL, per test on SQLite); pass a package-level migrate function so the PostgreSQL template is reused
- **Pattern**: `setupRepositoryDB(t)` / `setupTestDB(t)` helpers in test files replace the old `setupInMemoryDB`
- **Business logic tests involving persistence**: Use the production database repository and transaction manager. PostgreSQL is the default; SQLite is a portability fallback, not a substitute for PostgreSQL-specific coverage. Leave unused persistence collaborators nil for tests that reject requests before reaching storage.
- **Deliberate SQLite-only tests**: `migrations/locks_test.go`'s `TestWithAdvisoryLock_Sqlite*` verify the no-locking fallback outside PostgreSQL; the PostgreSQL locking behavior is verified by `TestWithAdvisoryLock_PostgresHoldsLock` on the postgres backend.

### Schema Testing
- **In-memory repository**: `data.NewInMemorySchemaRepository()` for tests
- **Validation schemas**: JSON Schema strings embedded in test setup
- **Resource/reporter combinations**: Pre-configure valid type mappings
