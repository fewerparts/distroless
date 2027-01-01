# Contributing to Fewer Parts Distroless

Use a short-lived branch and open a pull request against `main`. Keep recipe,
test, and documentation changes together. Run `make check` before requesting
review. GitHub Actions runs the same command on native Linux amd64 and arm64
runners with read-only repository access.

## Local checks

Use Go 1.26 or newer and GNU Make from the repository root.

| Command | Purpose |
| --- | --- |
| `make help` | Show available commands and the image and platform selection |
| `make validate` | Validate `images/static.toml` for both platforms |
| `make test` | Run CLI and recipe tests |
| `make lint` | Check gofmt, module consistency, and go vet |
| `make check` | Run validation, tests, and lint |

Run `go fmt ./...` to apply formatting. Run `go mod tidy` after changing
dependencies and review the module diff. The CLI uses paths relative to the
current directory. To validate a local draft, pass its path directly.

```sh
go run ./cmd/distroless validate -platform linux/amd64 images/static.toml
```

The compiled CLI exits with 0 for success, 1 for invalid inputs, and 2 for
usage errors. Errors go to standard error and include the recipe path.

## Static recipe

Use [images/static.toml](images/static.toml) as the complete example. Field
names are lowercase. Unknown keys and tables fail validation. All images start
from scratch, so there is no configurable parent image or registry reference.

| Field | Contract |
| --- | --- |
| `name`, `suite` | `static` and Debian 13 `trixie` |
| `platforms` | Exactly `linux/amd64` and `linux/arm64`, in either order |
| `[user]` | Numeric `uid` and `gid`, both 65532 |
| `[[package]]` | One entry per selected Debian package with a unique `name` and a nonblank `reason` |
| `[[file]]`, `[[directory]]` | One entry per generated path with an absolute `path`, numeric `mode`, and nonblank `reason` |

The [validator](internal/recipe/recipe.go) checks the exact package set,
generated paths, and permissions approved for the initial image. An intentional
contract change needs a matching validator and test update. Reviewers should
check that each reason explains a concrete runtime need.

Use TOML octal integers for modes. For example, `/tmp` needs `0o1777` so it
has the sticky bit. The recipe declares the package metadata directory.
Later phases will derive its individual status and checksum files from the
verified packages and record their licenses and origins in the inventory.

To exercise a rejected recipe, add `base = "debian:13"` at the top of a
draft. Validation should fail with `unknown field "base"` before any Debian
inputs are fetched. Phase 1 checks declarations only. See the
[delivery plan](docs/design.md#delivery-order) for build and release checks.
