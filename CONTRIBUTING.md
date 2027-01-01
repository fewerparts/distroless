# Contributing to Fewer Parts Distroless

Use a short-lived branch and open a pull request against `main`. Keep recipe,
test, and documentation changes together. Run `make check-family` before requesting
review. GitHub Actions runs the same command on native Linux amd64 and arm64
runners with read-only repository access.

## Local checks

Use Go 1.26 or newer, GNU Make, and GnuPG's `gpgv` from the repository root.
On Debian and Ubuntu, install the `gpgv` package. On macOS, Homebrew's
`gnupg` includes `gpgv`. Builds require a local Linux Docker engine with
the host CPU architecture. Dynamic runtime probes also require C and C++ compilers on
Linux or Zig on macOS. See [building locally](build/README.md).

| Command | Purpose |
| --- | --- |
| `make help` | Show available commands and the image and platform selection |
| `make validate` | Validate `images/static.toml` for both platforms |
| `make test` | Run Go tests, including offline Debian fixtures |
| `make lint` | Check gofmt, module consistency, and go vet |
| `make check IMAGE=base` | Verify a single image with two clean rebuilds |
| `make check-family` | Run the native CI sequence, including shared layers, benchmarks and the static reference |
| `make shared` | Reinspect all four local indexes and check shared layers by platform |
| `make affected BASE=main` | Print images affected by changes since a Git commit |
| `make test-release` | Exercise gates locally using verified dual-platform output |
| `make weekly-check` | Preview package changes, file counts and size changes without editing either lock |
| `make sources` | Authenticate Debian source descriptors and archives for both architectures |
| `make verify-release IMAGE=static REF=debian13` | After public launch, verify the published index and save evidence locally |
| `make tools` | Stage pinned BuildKit and Buildx binaries |
| `make build` | Export a local scratch OCI archive and file inventories |
| `make inspect` | Reconstruct expectations and check the archive against the inventories |
| `make scan-tools` | Stage pinned Trivy and Syft binaries and refresh the vulnerability database |
| `make scan` | Inspect and scan an existing candidate and reconcile Debian packages |
| `make verify` | Inspect, scan, enforce size limits, test the native runtime and check reproducibility |
| `make benchmark` | Measure inventory recording and verification separately |
| `make compare` | Repeat the native fixture and scan on the pinned reference after verification |
| `make check-locks` | Reproduce the selected locks from authenticated metadata without fetching archives |
| `make fetch` | Check locks, then verify and cache the exact archives and inspect their payloads |
| `make lock` | Refresh both locks together and show changes for review |

Keep the two locks in a single pull request. Approve the workflow run when
GitHub requests it, inspect the package, source and file deltas, then wait
for both native checks. A merge becomes eligible for the next weekly run.
See the [operating guide](docs/operations.md) for urgent fixes and recovery.

`make check` needs access to Debian Snapshot, GitHub, the Trivy database and
the pinned reference registry on the first run. After staging the inputs,
`make check OFFLINE=1` leaves the separate comparison pending. See the
[verification guide](docs/verification.md) for outputs, resource requirements
and the baseline option. For a quick check without Docker or Debian downloads,
use `make validate test lint`.

Run `go fmt ./...` to apply formatting. Run `go mod tidy` after changing
dependencies and review the module diff. The CLI uses paths relative to the
current directory. To validate a local draft, pass its path directly.

```sh
go run ./cmd/distroless validate -platform linux/amd64 images/static.toml
```

The compiled CLI exits with 0 for success, 1 for invalid inputs, and 2 for
usage errors. Errors go to standard error and include the recipe path.
See [Debian inputs](packages/README.md) for cache layout, trust, and
the review procedure for a lock update.

## Recipes

Use [images/static.toml](images/static.toml) as the complete example. Field
names are lowercase. Unknown keys and tables fail validation. All images start
from scratch, so there is no configurable parent image or registry reference.

| Field | Contract |
| --- | --- |
| `name`, `suite` | `static` and Debian 13 `trixie` |
| `platforms` | Exactly `linux/amd64` and `linux/arm64`, in either order |
| `[user]` | Numeric `uid` and `gid`, both 65532 |
| `[[package]]` | Unique `name`, nonblank `reason`, and selected `paths` including copyright. Declare any Debian `depends` and `pre_depends` fields. |
| `[[file]]` | Absolute `path`, numeric `mode`, `reason`, `generator`, and any `inputs` |
| `[[directory]]` | Absolute `path`, numeric `mode`, and nonblank `reason` |

The [validator](internal/recipe/recipe.go) checks the exact package set,
generated paths, and permissions approved for each image. The other three
TOML files each declare a name and the packages introduced at that layer.
The CLI combines them in [the fixed order](internal/recipe/family.go).
Use `{triplet}`, `{loader}` and `{loader_link}` only at the approved paths.
The package-specific `depends_arm64` field records a different ARM dependency
when Debian requires it. An intentional
contract change needs a matching validator and test update. Reviewers should
check that each reason explains a concrete runtime need.

In `paths`, a trailing slash selects files under that directory. Other
entries name individual files or links. A generator input can refer to a
recipe field such as `user.uid` or package data such as
`ca-certificates:/usr/share/ca-certificates/mozilla/*.crt`. The individual
certificates feed the bundle generator. Only the bundle and the package's
copyright file belong in the image. The NSS generator takes no external inputs.

Use TOML octal integers for modes. For example, `/tmp` needs `0o1777` so it
has the sticky bit. The recipe declares the package metadata directory.
The assembler derives its individual status and checksum files from the
verified packages and records their licenses and origins in the inventory.
`/etc/localtime` is a generated symlink to the packaged UTC zone.

To exercise a rejected recipe, add `base = "debian:13"` at the top of a
draft. Validation should fail with `unknown field "base"` before any Debian
inputs are fetched. See the
[delivery plan](docs/design.md#delivery-order) for build and release checks.
