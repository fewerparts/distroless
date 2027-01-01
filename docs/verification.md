# Verifying the image family

Run from the repository root with the [local build prerequisites](../build/README.md).
Allow a few extra GB for the scanners and vulnerability database. A cold
`make check-family` downloads the tools, authenticated Debian inputs, database and
pinned reference. No registry credentials are needed. The individual commands
let you keep the reference comparison separate. The examples default to
`static`. Set `IMAGE=base-nossl`, `IMAGE=base` or `IMAGE=cc` for the dynamic
[runtime contracts](family.md). Their evidence goes to `out/<image>/`.
Run `make check-family` to verify every image, recheck shared layers,
exercise the private gates in memory and compare the static reference.

```sh
make tools fetch scan-tools
make build OFFLINE=1
make verify OFFLINE=1
make benchmark
make compare
```

`make verify` checks the existing build before it starts two fresh offline
builds. It never repairs a modified archive. Use `make check OFFLINE=1` to
repeat the local CI sequence from staged inputs with comparison pending.
Offline checks use the staged database even after its next scheduled update.
Refresh it with `make scan-tools` before drawing conclusions about new advisories.

Both platforms are inspected, scanned and reproduced by default. Only the
native runtime runs. An Apple silicon Mac with Docker Desktop exercises Linux
arm64. Both native Linux runners execute the same commands on GitHub. A pass
covers the requested local checks. A pending runtime on the other platform
still needs a successful native run against that manifest before release.

Use `PLATFORM=linux/arm64` or `PLATFORM=linux/amd64` on build and verification
to work with a single target. The directory changes to `out/static-arm64/` or
`out/static-amd64/`. Explicitly requesting a non-native runtime fails. You can
still inspect or scan that platform. A single target cannot qualify for release.

The [first native results](static-results.md) include both tested manifest pairs,
package coverage, compatibility differences and inventory benchmarks.

## Reports

The CLI prints a summary and writes versioned JSON, including failures.
A failed required check exits nonzero. Start with `out/static/verification.json`.
Each platform entry includes the subject digests, inventory and provenance,
size budget, changes, status of each check, scanner results and any native
runtime evidence. `rebuilds` records both clean builds separately. Local
evidence is unsigned. The [private rehearsal](rehearsal.md) signs the tested digests.

| Output relative to `out/static/` | Purpose |
| --- | --- |
| `verification.json` | Candidate, checks, changes and clean build evidence |
| `<arch>.inventory.jsonl.gz` | [File-by-file origins](../build/README.md) bound to the manifest |
| `<arch>.trivy.json` | Full vulnerability scan with Debian package coverage |
| `<arch>.cdx.json` | CycloneDX SBOM from the exported filesystem |
| `scan/scan.json` and `scan/<arch>.*.json` | Independent `make scan` output, kept separate from verification |

To compare with an earlier successful verification, save its report and
inventories outside the output directory before rebuilding.

```sh
previous=$(mktemp -d)
cp out/static/verification.json out/static/*.inventory.jsonl.gz "$previous/"
make build OFFLINE=1
make verify OFFLINE=1 BASELINE="$previous"
```

The comparison checks the earlier inventory digest and header against its
report. Use a trusted local copy. It summarizes package versions, sources,
archive changes, path additions, removals, changes to content, links or
permissions, and the five largest changed files. Without a previous report,
the first inventory counts as added and sizes are compared with the reviewed baseline for that image.

[Size budgets](../policy/static.toml) cover runtime layer bytes per platform,
excluding the index, configs, attestations and sidecars. Both Phase 3 images
measured 535,749 compressed and 2,641,408 uncompressed bytes. The limits are
550 KiB and 2,720 KiB respectively, about 5% headroom. Explain and review
budget changes alongside the corresponding package and path deltas.

## What the checks cover

* The inspector reconstructs expected entries from verified inputs and
  compares each exported layer and its final filesystem. An unexpected file
  in an earlier layer fails even if a later layer removes it. Every inventory
  must match byte for byte, including generator inputs.
* Two new BuildKit daemons have independent empty layer caches. Both use the
  same authenticated inputs and pinned tools. The platform manifest, config,
  ordered compressed and uncompressed layer digests and inventory must match the
  candidate. BuildKit invocation metadata varies, so the report preserves
  provenance and enclosing index digests for each build separately.
* [Trivy](https://github.com/aquasecurity/trivy/releases/tag/v0.77.0) and
  [Syft](https://github.com/anchore/syft/releases/tag/v1.58.0) each receive
  a read-only [OCI directory](https://oss.anchore.com/docs/guides/sbom/scan-targets/)
  containing only the selected manifest, config and layers. This prevents
  first-manifest selection in multi-platform layouts. The scanners run
  without networking and with a read-only database. Only the database
  update worker gets a writable scanner cache.
* Check the config digest, architecture and layer identities in Trivy, the
  manifest in the SBOM, and package names, versions, architectures and source
  mappings against the lock. An empty scan or missing package fails even
  with zero findings. The report includes scanner versions, database update
  times, findings, coverage exclusions and exceptions. The [policy](../policy/vulnerabilities.toml)
  blocks critical findings and high findings with a fix. Release checks
  require a database no more than 48 hours old. A scan alone reports
  findings without granting release approval.
* The [static Go fixture](../tests/fixture/main.go) runs with the image's
  default user, no capabilities, no new privileges, a read-only root and a
  writable `/tmp` tmpfs. Only the fixture binary is mounted read-only.
  Loopback in a networkless container serves a private DNS answer and HTTPS.
  Checks cover UID/GID 65532, user and group lookup, local host resolution,
  DNS, UTC and seasonal timezone rules, the system CA store and filesystem
  permissions. The system pool must reject the private TLS certificate with
  an unknown-authority error. Adding that certificate to a cloned pool must
  allow the same request.

## Reference comparison

`make compare` pulls the [pinned Debian 13 nonroot reference](../internal/comparison/pull.go)
by index digest. It requires a verified native candidate report. The comparison
runs as a separate Make job on the same native runner after the candidate
checks. Its disposable [crane](https://github.com/google/go-containerregistry/releases/tag/v0.22.1)
worker receives the binary and public CA bundle. It has no host mounts,
Docker socket, registry credentials, build context or build caches. The
controller validates the pinned platform manifest, config, layer digests and
uncompressed content before loading a temporary local tag.

The reference runs in a fresh networkless runtime. Its scanner workers get
only the reference layout and database mounted read-only. The controller
pairs results by platform, fixture digest, scanner versions and database
revision. See `out/comparison/<arch>/reference.json` for the two subjects,
size deltas, package comparison and runtime results. Only the online
comparison pulls this reference. Ordinary build, inspect, scan and verify
commands have no reference dependency.

The candidate works from `/` and sets `USER 65532:65532`. The pinned reference
starts in `/home/nonroot` and specifies UID 65532. Set `WORKDIR /home/nonroot`
or use absolute paths if your application expects that directory. Mount a
writable `/tmp` when running with `--read-only`. The candidate provides the CA
bundle at `/etc/ssl/certs/ca-certificates.crt`. Set `SSL_CERT_FILE` explicitly
for software that expects this environment variable. These checks exercise
the static Go fixture. Test other applications before migrating.

## Inventory benchmarks

`make benchmark` reads the native exported layer and prepares the same
verified inputs for both write paths. Only the test harness can disable
recording. It also measures 8,192 files of 64 bytes each and four files of
2 MiB each. The synthetic payloads are repeated bytes, so their compressed
sizes are specific to the fixtures.

Each stage runs in its own process with one warm-up and seven timed samples.
`BENCHMARK` lines report the median in nanoseconds, peak process RSS in bytes,
path count, payload bytes and raw and gzipped inventory sizes. Linux reads
each worker's own [peak RSS](https://docs.kernel.org/filesystems/proc.html)
from `VmHWM`. The peak includes test input loading. Write timings exclude
package authentication and planning. The harness requires identical tar
bytes with and without recording.
For the real image, the measured inventory must match the exported sidecar.
Independent verification includes reading and decompressing the layer,
checking entries and encoding and compressing the inventory. Timings vary by
runner and do not gate correctness.
