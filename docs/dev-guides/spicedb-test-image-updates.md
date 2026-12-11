# SpiceDB test image updates

The SpiceDB test image version lives in `internal/data/spicedb_container.go`.
The data-layer integration harness uses this pin. Tests never resolve a version
from the network at runtime.

## How updates work

`.github/renovate.json` defines a custom regex manager that extracts only
`SpicedbVersion` from that file. Its `custom.kessel-spicedb-sync` datasource reads
[`project-kessel/spicedb/main/SYNC.md`](https://github.com/project-kessel/spicedb/blob/main/SYNC.md)
and publishes its `TAG:` value as the available version. Renovate can then
propose a change to the Go constant through its normal update PR workflow.
If the constant moves, update the manager's file pattern and the regression
script's `SOURCE_PATH` together.

- Updates use the existing Sunday schedule and a separate **SpiceDB test image**
  group. Automerge and rollback PRs are explicitly disabled.
- The datasource requires exactly one stable `vMAJOR.MINOR.PATCH` tag. Missing,
  duplicate, malformed, or prerelease tags produce a lookup warning and no
  update, rather than falling back to the newest upstream image.
- If our pin is already newer than `SYNC.md`, it is left alone. A deliberate
  rollback requires a manual change.
- A changed `COMMIT_SHA` with an unchanged `TAG` does not change the pin.

This tracks the Kessel fork's **synced upstream version**, not verified stage or
production deployment state. Tests still use `authzed/spicedb`, not the Kessel
fork's built image, so matching versions does not guarantee identical binaries.

## Validation

Use a Node.js version compatible with Renovate. The commands below pin upstream
Renovate `44.71.0` (Node.js 24.11+ within the 24.x line), matching the version
reported by a recent MintMaker dependency PR. The deployed MintMaker build is a
Red Hat rebuild and may change independently.

These commands download the validation tool through npm; they do not add a Node
package manifest or lockfile to this Go repository.

```sh
npm exec --yes --package=renovate@44.71.0 -- \
  renovate-config-validator --strict .github/renovate.json

npm exec --yes --package=renovate@44.71.0 \
  --call 'python3 scripts/test-renovate-spicedb-sync.py'
```

The regression script runs Renovate's actual local lookup against temporary
fixtures. It covers file selection, extraction, upgrades, already-current and
newer pins, whitespace/CRLF, major updates, and rejected tags. Fixture datasources
use local files: after installing Renovate, these checks need neither network
access nor a GitHub token, and cannot create branches or PRs. Python uses only
the standard library. An existing installation can be supplied with
`python3 scripts/test-renovate-spicedb-sync.py --renovate-bin /path/to/renovate`.

To check the live source without writing an update:

```sh
LOG_LEVEL=debug npm exec --yes --package=renovate@44.71.0 -- \
  renovate --platform=local --dry-run=lookup \
  --enabled-managers=custom.regex --onboarding=false \
  --require-config=required --repository-cache=disabled
```

Look for one dependency named `project-kessel/spicedb`, datasource
`custom.kessel-spicedb-sync`, and the expected current/available values in the
`packageFiles with updates` debug output. The local platform performs lookups
only: it does not modify the version or create a PR. Do not copy the command's
`enabledManagers` restriction into repository configuration, because that would
disable the other dependency managers.

For a proposed version bump, run the tests against the new image:

```sh
./scripts/testcontainers-run.sh go test ./internal/data -count=1 -race -timeout=8m
```

## Hosted rollout and troubleshooting

MintMaker's public configuration enables `custom.regex`; repository configuration
is read from the default branch, so this feature needs to merge before ordinary
hosted runs can use it. Its execution cadence, datasource cache, and the update
schedule can delay a PR after `TAG` changes.

Local validation cannot prove that the deployed MintMaker instance permits the
custom datasource or has egress to `raw.githubusercontent.com`. After merging,
check its logs for extraction of `internal/data/spicedb_container.go` and a successful
`custom.kessel-spicedb-sync` lookup. If lookup fails, check the response format,
Renovate version, and hosted network/configuration restrictions. No additional
credentials should be needed to read this public file.

References:
- [Renovate regex manager](https://docs.renovatebot.com/modules/manager/regex/)
- [Renovate custom datasources](https://docs.renovatebot.com/modules/datasource/custom/)
- [MintMaker configuration](https://konflux-ci.dev/docs/mintmaker/user/)
