# AI Agent Guidelines for Inventory API

## Docs Index

**All guidelines in this file and the linked docs are mandatory, not recommendations.** Agents MUST read the relevant guideline doc before making changes in that area and MUST follow every rule. Failure to read is not an excuse for non-compliance.

Guidelines are organized by architectural layer and scoped to the directories they govern:

| Layer | File | Scope |
|-------|------|-------|
| Cross-cutting | [ARCHITECTURE.md](ARCHITECTURE.md) | Hexagonal/DDD architecture: layer map, Dependency Direction Rule, ACL pattern, DDD checks -- whole repo |
| Cross-cutting | [internal/GUIDELINES.md](internal/GUIDELINES.md) | All code under `internal/` |
| API Definitions | [api/GUIDELINES.md](api/GUIDELINES.md) | Protobuf definitions under `api/` |
| Presentation | [internal/service/GUIDELINES.md](internal/service/GUIDELINES.md) | gRPC/HTTP service implementations |
| Presentation | [internal/server/GUIDELINES.md](internal/server/GUIDELINES.md) | Server setup, TLS, pprof |
| Presentation | [internal/middleware/GUIDELINES.md](internal/middleware/GUIDELINES.md) | Auth middleware, validation, error mapping |
| Application Services | [internal/biz/usecase/GUIDELINES.md](internal/biz/usecase/GUIDELINES.md) | Usecases, authorization, transactions |
| Domain | [internal/biz/model/GUIDELINES.md](internal/biz/model/GUIDELINES.md) | Value objects, errors, domain rules |
| Infrastructure (Data) | [internal/data/GUIDELINES.md](internal/data/GUIDELINES.md) | GORM, migrations, repositories, outbox |
| Infrastructure (Data) | [docs/dev-guides/migrations.md](docs/dev-guides/migrations.md) | Database migrations: authoring, idempotency, testing |
| Infrastructure (Auth) | [internal/authn/GUIDELINES.md](internal/authn/GUIDELINES.md) | Authentication providers, OIDC, tokens |
| Infrastructure (Consumer) | [internal/consumer/GUIDELINES.md](internal/consumer/GUIDELINES.md) | Kafka consumer, CDC, retry |
| Infrastructure (Storage) | [internal/storage/GUIDELINES.md](internal/storage/GUIDELINES.md) | Database drivers, connection config |
| E2E / Integration Tests | [test/GUIDELINES.md](test/GUIDELINES.md) | E2E tests, fixtures, environment setup |

Additional resources:
- [Sanity Tests](.agents/skills/sanity-tests/SKILL.md) - Run E2E sanity tests against ephemeral OpenShift environments

## AI Guidance and Repo Conventions

### Repository Context
This is the Kessel Inventory API, a Go-based microservice that provides resource inventory management with:
- **gRPC and HTTP APIs** using Kratos framework with protobuf definitions
- **PostgreSQL/SQLite database** with GORM ORM and serializable transactions
- **Kafka consumer** for event processing with Debezium CDC integration
- **SpiceDB integration** for authorization
- **Multi-protocol authentication** supporting OIDC, X-RH-Identity, and development modes
- **Comprehensive observability** with OpenTelemetry metrics and structured logging

### Key Architectural Patterns
- **Clean Architecture**: Business logic in `internal/biz`, data layer in `internal/data`, service layer in `internal/service`
- **Domain-Driven Design**: Aggregate roots in `model` package with repository patterns
- **Event Sourcing**: Outbox pattern with WAL logical decoding for reliable event publishing (no-op mode available for SQLite/standalone deployments)
- **CQRS-like separation**: Read-after-write consistency with SpiceDB integration
- **Hexagonal ports**: Abstractions for external dependencies (database, auth, messaging)

### Domain Model Conventions (`internal/biz/model`)
Prefer **value objects** (private fields, constructors, getters) over plain data containers (exported fields).

**Tiny types** (e.g., `LockId`, `Version`, `ResourceId`, `ResourceType`, `ReporterType`) make interfaces self-documenting, prevent argument transposition, and provide a home for domain-specific methods like validation and normalization. Always create tiny type values through their `New*` constructor -- never via direct type conversion (e.g., `ReporterType("HBI")`). Direct conversion bypasses validation and normalization (such as lowercasing). Use `NewReporterType("HBI")` instead, which returns the validated, normalized value.

Each tiny type gets:
- A `New*` constructor that validates invariants and normalizes the value
- A `Serialize()` method (using the generic helpers `SerializeString`, `SerializeUint`, `SerializeUUID`, `SerializeBool` from `common.go`)
- A `String()` method where appropriate
- A corresponding `Deserialize*` function that reconstructs the domain type from stored/wire representations (e.g., database rows, protobuf fields) — analogous to how Jackson deserializes JSON into Java objects. The stored value is assumed to be already validated and normalized.

See `common.go` for the full pattern and generic helpers.

**Struct value objects**: Use unexported fields, a `New*` constructor, and minimal getters. Each struct type gets its own file for a flat view of the domain (e.g., `relationship.go`, `fencing_check.go`). Tightly coupled types may share a file.

**Domain services** (e.g., `SchemaService`): Stateless domain services that orchestrate logic over injected repositories can be constructed inside a usecase's `New` function from already-injected dependencies. There is no need to inject them pre-built -- they have no lifecycle, configuration, or external connections of their own. If a domain service ever gains its own dependencies (caching, external API calls, etc.), promote it to a directly injected parameter.

- **Use meaningful variable names** -- `resourceType`, `reporterType`, `reporterInstanceId`, not cryptic abbreviations like `rt`, `rpt`, `ri`.
- **All domain types must use unexported fields** initialized through constructor functions (`New*`).
- **Constructors must validate invariants** (non-empty IDs, required fields, etc.) and return `(T, error)` when validation can fail. Do not silently discard constructor errors.
- **Add getters only when they are actually used** by callers outside the package. Do not add speculative getters.
- **Value objects are immutable** -- no setter methods. To change a value, construct a new instance.
- **`Deserialize*` functions** bypass validation and are reserved for reconstructing values from trusted storage or wire formats (e.g., database rows, protobuf fields).
- **Protobuf and gRPC types must not appear** in model types, repository interfaces, or usecase-layer code. All proto-to-model conversion belongs exclusively in the data layer (`internal/data`).
- **Streaming results** use the generic `ResultStream[T]` interface (wrapping `Recv() (T, error)`) rather than exposing `grpc.ServerStreamingClient`.

### Development Workflow
- **Protocol-first development**: All APIs defined in protobuf with buf.build toolchain
- **Schema-driven validation**: JSON schemas for resource types with tarball deployment
- **Test-driven development**: Comprehensive unit, integration, and E2E test coverage
- **Security-first approach**: All endpoints require authentication with configurable authorization
- **Performance-conscious**: Serializable isolation, connection pooling, streaming for large datasets

### Agent Responsibilities
When working in this codebase, AI agents should:
1. **Follow domain guidelines** - Always consult the relevant domain guideline before implementing changes
2. **Maintain consistency** - Use established patterns for error handling, validation, and testing
3. **Security awareness** - Never bypass authentication/authorization; follow security guidelines
4. **Performance consideration** - Use appropriate transaction patterns and avoid blocking operations
5. **Test-driven development** - Prefer writing tests first (TDD). When adding features or fixing bugs, start with a failing test, then implement the code to pass it. Follow the no-mocks philosophy in [Testing Guidelines](test/GUIDELINES.md).
6. **End-to-end type changes** - When replacing a type (e.g., `ReporterResourceKey` -> `ResourceReference`), propagate the change through the entire call chain. Do not insert local adapter/shim calls at the boundary (e.g., `ResourceReferenceFromKey(key)` at the call site). Instead, update the method signature, the callers, and the callers' callers until the new type flows naturally from entry point to implementation. Lossy back-and-forth conversions are a bug.
7. **Do not remove comments** unless they are clearly wrong or obsolete. Preserve existing documentation.
8. **Go documentation comments** - Add Go doc comments to all newly added exported types and functions. Add comments to non-exported functions when their logic is not obvious. When unsure whether a comment is needed or how it should be written, follow the [Go doc comments guide](https://go.dev/doc/comment).

### Docker Compose / Local Development
When changing CLI flags, config keys, default values, authentication/authorization modes, ports, or service dependencies, check whether the local development setup still reflects those changes. The following files must stay in sync:

- **Compose config files** (`development/configs/base.yaml`, `authn-sso.yaml`, `authn-rh-identity.yaml`, `local-w-relations.yaml`) - These are the YAML configs mounted into the inventory-api container. If a config key is added, renamed, or its default changes, update all affected config files.
- **Compose files** (`development/docker-compose.yaml`, `development/full-kessel/docker-compose.yaml`) - Service definitions, environment variables, ports, and healthchecks. The inventory-api service uses Viper env var overrides (`INVENTORY_API_*`) for simple config differences between targets; complex nested config (authn chains, OIDC) requires a separate config file.
- **Makefile targets** - The `inventory-up-*` and `kessel-up` targets in the Makefile pass config names, ports, and service lists to the startup scripts. If a new service or config variant is added, add or update the corresponding target.
- **Documentation** (`docs/dev-guides/docker-compose-options.md`, `README.md`) - The docker-compose options guide documents all make targets, ports, and usage instructions. Keep it current when targets or behavior change.

**Viper env var mapping**: The env key replacer in `cmd/root.go` maps both `.` and `-` to `_`, so `consumer.bootstrap-servers` resolves to `INVENTORY_API_CONSUMER_BOOTSTRAP_SERVERS`. New config keys must use kebab-case: `load-reporter-representation` and `load_reporter_representation` are distinct keys, and only the kebab-case spelling is mapped to the environment.

### Common Operations
- **Adding new resource types**: Update protobuf definitions, regenerate code, add schema validation
- **Modifying APIs**: Use buf.build for breaking change detection, update both gRPC and HTTP
- **Database changes**: Follow the [Database Migrations Guide](docs/dev-guides/migrations.md) before writing a migration. Migrations must be idempotent (`Migrate` cleans up partial state from a failed attempt, `Rollback` is safe to run more than once). Create migrations with advisory locks, update GORM models with validation
- **Adding integrations**: Follow ClowdApp patterns for configuration, implement health checks
- **Performance optimization**: Profile with pprof, use streaming for large datasets, monitor metrics
