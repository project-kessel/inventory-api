# E2E and Integration Test Guidelines

This file covers the E2E and integration tests under `test/`. For layer-specific testing patterns, see the `GUIDELINES.md` file in each layer's directory. For cross-cutting test utilities, see `internal/GUIDELINES.md`.

## Testing Philosophy

**Prefer test-driven development (TDD).** Write tests first to define the expected behavior, then write the implementation to make them pass. TDD produces cleaner interfaces, better coverage, and catches design problems early. When adding a new feature or fixing a bug, start by writing a failing test that captures the requirement, then implement the minimum code to pass it.

We follow a **no-mocks** approach to testing. This means no "method-verifying" mocks (e.g., testify/mock `On(...).Return(...)` patterns that assert how methods are called). This is not to be confused with dummies or stubs, which can be perfectly fine in moderation.

The preference order for test doubles is:

1. **Use the real instance.** If an object is not coupled to external I/O, there is no reason not to reuse it. It is the least work and the best coverage.
2. **Use a fake.** In-memory fakes are a useful feature of the application ("Kessel in a box"), so the investment pays for itself quickly. When implementing fakes (or any second implementation of an interface), define a set of **contract tests** at the interface layer first.
3. **Use stubs or dummies** judiciously when the interaction is trivial.

### Hermetic Testing

When external dependencies are needed, leverage testcontainers to download and run them locally. Tests that exercise resource persistence use the production repository and transaction manager against an isolated migrated database, including usecase and service tests. This avoids duplicating database semantics in an in-memory fake. PostgreSQL is the default; SQLite is an explicit portability fallback. Pure domain tests remain free of I/O, and paths rejected before persistence should not acquire a database.

For further reading on the principles behind this approach, see: [The secret world of testing without mocking](https://www.alechenninger.com/2020/11/the-secret-world-of-testing-without.html) by Alec Henninger.

### Database Backend Selection

Tests that verify database behavior (repositories, migrations, constraints, transaction handling) run against **PostgreSQL by default**, because that is what production runs and SQLite cannot reproduce PostgreSQL-specific behavior such as JSONB constraints, advisory locks, and transaction conflicts (RHCLOUD-51816). Persistence tests in the data, resource/relationship usecase, and resource-service packages use real database adapters. Legacy persistence fakes remain temporarily for consumers awaiting migration; do not add new persistence-fake consumers. Existing relations collaborators remain supported until their separate migration. SQLite remains available as an explicit fallback for environments without a container runtime.

`TEST_DB=sqlite` explicitly skips tests that request the shared SpiceDB fixture, even when a runtime is available. With `TEST_DB` unset or set to `postgres`, a requested container-backed fixture requires a working runtime: runtime unavailability or fixture startup errors fail the test rather than silently skipping it. Tests that do not request a fixture do not start its container.

Select the backend with `TEST_DB`:

```bash
# PostgreSQL via Testcontainers (default; needs Docker or Podman)
make test                                   # short-mode suite, database tests on PostgreSQL
TEST_DB=postgres ./scripts/testcontainers-run.sh go test ./internal/data/ -count=1 -race -short

# In-memory SQLite (no container runtime needed) — the explicit fallback
make test-sqlite                            # short-mode suite, database tests on SQLite
TEST_DB=sqlite go test ./internal/data/ -count=1 -race -short
```

Both Make targets run with `-short` and explicitly skip the E2E/Kafka test patterns `TestInventoryAPIGRPC_*`, `TestInventoryAPIHTTP_*`, and `Test_ACMKafkaConsumer`; neither runs the full test suite. The SQLite fallback also skips PostgreSQL-specific tests and tests requesting the shared SpiceDB fixture. `make test-sqlite` runs Go tests directly with `TEST_DB=sqlite`, without the container wrapper; `make test` uses the wrapper and requires a runtime.

`scripts/testcontainers-run.sh` detects Docker contexts and rootless Podman sockets and sets `DOCKER_HOST` accordingly; it disables Ryuk for Podman, so test binaries must stop their shared containers from `TestMain` via `testutil.TerminateSharedPostgres()`. `TEST_POSTGRES_IMAGE` (default `postgres:17.8`) overrides the container image. The container runs `wal_level=logical`, matching production's Debezium outbox pipeline, so tests exercise the real WAL outbox publisher (`pg_logical_emit_message`) — `outboxeventsrepository_test.go` verifies its output through a logical replication slot. Test helpers wire the WAL publisher on PostgreSQL and the no-op publisher on SQLite.

The PostgreSQL backend (in `internal/testutil`, see `postgres_testdb.go`) starts **one container per test binary**, migrates a **template database once per distinct migrate function**, and copies that template into a **private database per test** — isolation without per-test migration cost. Databases are dropped with `WITH (FORCE)` on test cleanup.

When adding database-backed tests:

- Get a migrated database through `testutil.NewTestDB(t, cfg, migrate)`, passing a **package-level** migrate function so its template is reused. Packages without schema needs (e.g. transaction-manager behavior tests) pass `nil`.
- Register `testutil.TerminateSharedPostgres` with `testlifecycle.Run` in a package-local `TestMain`, and pass the runner's returned code to `os.Exit` (see [Shared fixture cleanup](#shared-fixture-cleanup)). Add cleanup alongside the package's first use of the shared fixture.
- Construct the production resource repository and GORM transaction manager with the **same database handle** used by explicit transactions. Use the WAL outbox publisher on PostgreSQL and the no-op publisher on SQLite. Assert committed and rolled-back state through a fresh repository over that database where appropriate; a fresh in-memory fake cannot verify persisted state.
- Call repository methods with the returned handle as before; tests do not need to know which backend is active.
- Keep fixtures explicit: `withResourceRepository()` opts the resource-usecase harness into persistence, and service tests pass `newTestRepo(t)` through `testUsecaseConfig.Repo` inside the per-protocol factory. Authentication, authorization-denial, and early-validation paths leave unused persistence dependencies nil. Do not provision databases merely to register unused endpoints.
- Branch on `testutil.UsingPostgres()` only for behavior that cannot be expressed on both backends, and document why in a comment. Examples: capping lock waits with `SET LOCAL lock_timeout` where SQLite would fail fast instead of blocking (`resource_repository_test.go`), asserting the real isolation level (`transaction_manager_test.go`), or asserting PostgreSQL-specific query results that SQLite cannot run (`cmd/jobs/metrics_collect_job_test.go`).

Tests that deliberately remain on SQLite verify SQLite-specific fallback behavior itself: `migrations/locks_test.go`'s `TestWithAdvisoryLock_Sqlite*` (no locking outside PostgreSQL). Portable database tests run on both backends, with PostgreSQL the default. PostgreSQL-specific tests (advisory locks, real serialization conflicts, WAL decoding, and container cleanup) explicitly skip the SQLite fallback.

CI runs `make test` on every pull request (see `build-test.yml`).

### Shared SpiceDB Relations Fixture

`internal/testutil/relations` (package `relationstest`) makes the production
`data.SpiceDBRelationsRepository` available against SpiceDB's in-memory
`serve-testing` server. This is an opt-in test utility, not a requirement to
replace existing relations fakes or migrate persistence tests.

- `relationstest.New(t)` lazily starts one shared SpiceDB container per test
  binary. Each call uses a unique bearer token to select a private datastore,
  including its schema; tests can reuse resource and subject IDs without sharing
  tuples. Calling `New` twice in one test also creates separate datastores.
- The fixture initializes its embedded `internal/testutil/relations/schema.zed`
  before returning, without seeding relationships. This exercises real SpiceDB
  semantics, but does not assert compatibility with a deployed RBAC schema.
  Extend the fixture schema explicitly when additional types or relations are
  needed.
- `t.Cleanup` closes each repository's connections. Package-level cleanup stops
  the shared server after tests finish, as shown below.
- `TEST_DB=sqlite` skips the calling test before probing a runtime or starting
  SpiceDB. The default/PostgreSQL selection fails on runtime or startup errors.

Use
`relationstest.Grant(t, repo, subjectID, relation, reporterType, resourceType, resourceID)`
to write a direct relationship from the resource to `rbac/principal` and receive
its `model.ConsistencyToken`. Pass an unprefixed, schema-defined relation such as
`"edit"`; the production adapter supplies the storage prefix. Computed
permissions must be granted through their underlying schema-defined relations.
For workspace relationships or other subject types, write schema-valid tuples
through the repository instead.

```go
repo := relationstest.New(t)
token := relationstest.Grant(t, repo, "alice", "edit", "hbi", "host", "host-1")
// Pass this consistency requirement to a subsequent Check or other read.
consistency := model.NewConsistencyAtLeastAsFresh(token)
```

Reads with unspecified (`nil`) consistency use the fixture's **fully consistent**
default, so grant-then-check assertions can observe completed writes. This is a
fixture setting, not a change to production defaults. Explicit consistency
requests retain their meaning:

- `model.NewConsistencyAtLeastAsFresh(token)` requests a revision **at least as
  fresh as** that write. It is a lower bound, not a historical snapshot; later
  writes may be visible too.
- `model.NewConsistencyMinimizeLatency()` permits stale reads. Do not use it to
  assert immediate visibility after a grant or deletion.

Request fixtures only for paths that exercise them. Authentication-denial,
validation, or mapping tests that do not reach persistence or relations need
not acquire either dependency. Existing fakes and appropriate stubs/dummies
remain allowed under the testing philosophy above.

### Shared Fixture Cleanup

Packages using shared fixtures must stop the matching resources in a
package-local `TestMain`. `internal/testutil/testlifecycle.Run` runs `m.Run()`
first, then attempts every supplied cleanup in order, even if one returns an
error. It reports cleanup errors to stderr and makes an otherwise successful run
fail, while preserving an existing failing test exit code. This is normal-exit
cleanup, not signal handling.

For a package that uses **both** shared fixtures:

```go
package example_test

import (
    "os"
    "testing"

    "github.com/project-kessel/inventory-api/internal/testutil"
    relationstest "github.com/project-kessel/inventory-api/internal/testutil/relations"
    "github.com/project-kessel/inventory-api/internal/testutil/testlifecycle"
)

func TestMain(m *testing.M) {
    os.Exit(testlifecycle.Run(m,
        relationstest.TerminateSharedSpiceDB,
        testutil.TerminateSharedPostgres,
    ))
}
```

Register only the dependencies the package actually uses:

- `testutil.NewTestDB`, `testutil.NewPostgresTestDB`, or
  `testutil.PostgresTestDSN`: register `testutil.TerminateSharedPostgres`.
  Keep this registration when running that package with `TEST_DB=sqlite` too.
- `relationstest.New`: register `relationstest.TerminateSharedSpiceDB`.
- Database-only packages omit the relations import and SpiceDB cleanup;
  relations-only packages omit the root `testutil` import and PostgreSQL cleanup.
  Packages using neither fixture need neither cleanup.

The runner and termination functions do not start unused fixtures. Merely
registering cleanup in `TestMain`, or running a subset of tests that never
requests a fixture, does not start its container. This is especially important
with Podman, where the wrapper disables Ryuk and explicit cleanup owns container
termination.

## Test Organization & File Structure

### Test File Naming
- **Unit tests**: `<filename>_test.go` alongside source files  
- **E2E tests**: Located in `test/e2e/` directory
- **Generated protobuf tests**: `*.pb_test.go` for message validation
- **Integration tests**: Mix unit and real components in same file structure

### Test Execution Patterns
```bash
# Short-mode suite (excludes E2E and Kafka test patterns)
make test

# E2E tests in Kind cluster
make inventory-up-kind && make check-e2e-tests

# Coverage reporting
make test-coverage
```

## E2E Test Data
- **JSON fixtures**: `data/testData/v1beta2/*.json` for realistic requests
- **Environment driven**: Uses env vars for endpoints and credentials
- **Database integration**: Real Postgres connection for E2E validation

## Test Structure & Organization

### Table-Driven Tests
```go
tests := []struct {
    name        string
    input       InputType
    expectError string
}{
    {"valid case", validInput, ""},
    {"invalid case", invalidInput, "expected error message"},
}
```

### Test Phases (Complex Lifecycle Tests)
- **Phase naming**: Clear comments like `// 1. REPORT NEW` 
- **State verification**: Assert state after each lifecycle step
- **Generation/version tracking**: Critical for resource versioning logic

## E2E & Integration Patterns

### Environment Configuration
```bash
# Required E2E environment variables
INV_HTTP_URL=localhost:8081
INV_GRPC_URL=localhost:9081
POSTGRES_USER/PASSWORD/HOST/PORT/DB
KAFKA_BOOTSTRAP_SERVERS
```

### Container Testing
- **Kind clusters**: Full environment with Postgres, Kafka, SpiceDB
- **Docker builds**: E2E tests run in containerized environment
- **Service discovery**: Tests adapt to running vs local development

### Migration Testing
- **Advisory locks**: Test concurrent migration safety
- **Timestamp validation**: Migration IDs must be valid timestamps
- **Rollback safety**: Verify migration ordering and conflicts

### E2E Testing Setup
- **Kafka consumer tests** with schema validation against CloudEvents specification
- **Environment configuration** via env vars with sensible defaults
- **Topic creation** using admin client before test execution
- **Message filtering**: Skip delete tombstones for event schema validation

### Integration Test Patterns
```go
// Standard test timeout for async operations
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
defer cancel()
```

## Load Testing and Benchmarking

### Load Generator Patterns
- Support both HTTP and gRPC load generation scripts
- Use UUID generation for unique resource identifiers per test run
- Implement create-only mode (`-c` flag) for sustained load scenarios
- Include health checks (`/livez`) before each operation cycle

**Rules:**
- Always verify service health before generating load
- Use parameterizable intervals and iteration counts
- Support both protocols (HTTP/gRPC) for comprehensive testing
- Generate unique identifiers per operation to avoid conflicts

## Common Anti-Patterns to Avoid

1. **Method-verifying mocks**: Do not use `testify/mock` with `On(...).Return(...)` to verify how methods are called. Use a real instance or a fake instead.
2. **Database sharing**: Each test should get isolated database
3. **Global state**: Avoid package-level variables that leak between tests
4. **Time dependencies**: Use mocked time where possible
5. **Reaching for a real DB when a fake suffices**: If you're testing business logic, use the in-memory fake. Reserve SQLite/Postgres for tests that specifically exercise data layer behavior.
6. **Faking what shouldn't be faked**: Don't write a fake for something that inherently requires the real thing (e.g., Postgres SQL semantics). Use testcontainers or in-memory SQLite instead.
7. **Transaction leakage**: Ensure transactions are properly committed/rolled back

## Coverage Targets & Metrics

- **Unit test coverage**: Reported automatically via `make test`
- **Integration coverage**: E2E tests validate full request flows  
- **Contract test coverage**: Ensure fakes are validated against real implementations via shared contract tests
- **Metrics verification**: Use `metricscollector.Get*Count()` for event tracking

This repository prioritizes thorough lifecycle testing, dual-protocol validation, and comprehensive authorization testing over simple unit test coverage numbers.

## Development and Testing Security

### Test Data and Mocks
- Use example PSKs in test configurations only
- Implement security-aware test utilities in `testutil/`
- Mock authenticators and authorizers for unit tests
- Separate test credentials from production paths

### Environment-Specific Settings
- Support TLS environment variables for E2E testing
- Graceful fallback to insecure mode when certificates unavailable
- Clear separation between development and production security settings

## Parallel & Race Condition Testing

### Test Execution
- **Race detection**: All tests run with `-race` flag in CI
- **Count verification**: `-count=1` prevents test caching issues
- **Short flag**: `-short` skips slow integration tests
