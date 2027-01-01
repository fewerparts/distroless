# Operating the weekly catalog

The [catalog policy](../policy/catalog.toml) selects the **private** channel.
Only the source repository, its Actions logs and summaries, and Sigstore
transparency records are public. Logs can include digests, file counts,
package versions and known advisories. Never put private material in an input.

| Package under `ghcr.io/fewerparts/` | Use |
| --- | --- |
| `distroless-<image>-candidates` | Private candidate, native verification and signatures |
| `distroless-weekly-<image>` | Private dated and rolling releases |
| `distroless-rehearsal-<image>` and its `-candidates` package | Separate [manual rehearsals](rehearsal.md) |
| `<image>` | Reserved for approved staging and eventual public launch |

An image is `static`, `base-nossl`, `base` or `cc`. Package names are fixed.
The workflow checks visibility and the linked repository. Private pulls
require job credentials, and anonymous reads of the tags, manifests and
evidence must fail. No workflow changes visibility.

## One weekly release window

[Weekly catalog](../.github/workflows/weekly.yml) runs **Monday at 09:17 UTC**
on protected `main`. A push or PR starts read-only CI. It cannot start a release.
The following work uses the same reviewed main commit throughout.

1. Authenticate a fresh Debian snapshot, compare both platform locks and
   prepare one grouped update. Verify source archives for the checked-in locks.
   A metadata-only refresh produces no proposal. Downgrades, source changes,
   replacement archives for unchanged versions and changed dependency contracts
   require manual investigation.
2. Independently verify the signed history for each release package. Scan
   each supported platform manifest by digest with fresh Trivy data and Syft.
   Reconcile package coverage with the signed reports. The plan summary groups
   high and critical findings. Each `RESCAN` line records UTC time, image, tag,
   index, platform, manifest, scanner versions, database age and results.
   A historical finding remains visible while a corrected build goes through
   its own [policy gates](../SECURITY.md).
3. Compare the last signed input digest for each image with its selected
   packages on both architectures, inherited recipes and Dockerfiles, assembly
   and generator code, tool pins, Go version, modules and Debian keyring.
   A change to `libstdc++6` can select `cc` alone. A change to `static` selects
   all four. Run [the full native matrix](verification.md) even on a quiet week.
4. After the checks pass, build only the selected release candidates. Test
   the **same index** on native amd64 and arm64, sign with GitHub OIDC and
   Cosign, then copy and verify its exact bytes. Check the immutable dated tag
   and index on both platforms before moving `debian13`. Repeat the native
   pulls including that tag. [Signing and pull details](rehearsal.md#verification-and-signing)
   also apply to this workflow. Each publish summary records the digests and
   approximate unique OCI bytes. The final job totals completed runner seconds.
5. With no effective changes, publish nothing. A successful no-op still
   counts for [weekly health](#alerts-and-costs). A later maintainer merge
   enters the **next** weekly window unless explicitly dispatched sooner.

The plan and each mutation check that the reviewed SHA is still the tip of
`main`. Runs are serialized. At most two images enter the promotion workflow
at once. Failures are handled per image after the shared checks.
Do not write these tags outside the trusted workflow.

## Review a package update

Run `make weekly-check` from a current checkout for a local preview. When
there are changes the command builds the old and new inputs for each affected
image and leaves both proposed locks and `review.md` under `out/weekly/`.
It leaves checked-in locks untouched. See [Debian inputs](../packages/README.md)
for a manual refresh. Use `make sources` for source availability checks.

The weekly job pushes the pair of locks in one commit to `automation/debian13`.
Open the comparison link in its summary to start a PR. The organization
currently restricts Actions PR creation. The urgent branch is
`automation/debian13-security`. Additional package changes update the same
branch while the PR is open. The workflow preserves the PR title and body,
rejects unexpected branch edits and never force-pushes, approves or merges.
After a merge, delete the resolved update branch or let it fast-forward if
it is an ancestor of `main`. Resolve a diverged branch manually.

Check the source and binary version changes, archive paths, hashes, file
counts and size deltas in the summary. Review dependency and license changes.
If prompted, [approve the CI run](https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/trigger-a-workflow)
for a bot update. Bring the PR up to date and require **Check linux/amd64**
and **Check linux/arm64** before merging. Keep changes to recipes, workflows,
policy and security exceptions under separate review.

## Manual operations

Use **Actions → Weekly catalog → Run workflow** on `main`. For example,

```sh
gh workflow run weekly.yml --ref main -f operation=check -f image=all
gh workflow run weekly.yml --ref main -f operation=publish -f image=all
```

| Operation | Effect |
| --- | --- |
| `check` (default) | Rescan, preview updates and repeat native CI without writing branches, tags, notes or issues |
| `publish` | Repeat the normal weekly path now, limited to the selected image or all |
| `urgent` | Use a separate security update branch. Review, merge and rerun on the new head for immediate publication |
| `rollback` | Restore a selected earlier dated release by digest, without rebuilding or signing |
| `recover` | Explicitly authorize a fresh build for one image after an interrupted promotion or rollback |
| `stage`, `launch` | First publication only, behind the [launch gates](#public-launch-gates) |

Selecting one image scopes release selection and rescans. The lock pair,
source checks and pre-release CI cover the family. Never include an unreviewed
change in a release. If inputs change during a run, start a new dispatch from
the reviewed head.

## Rollback and recovery

Find the expected **current index** in the latest successful rolling job
and confirm it against GHCR. Record the old and new index and both platform
digests. Identify a safe earlier dated tag and review its latest rescan.
Use the full `sha256:` digest of the multi-platform index.

```sh
gh workflow run weekly.yml --ref main -f operation=rollback -f image=cc \
  -f tag="$EARLIER_DATED_TAG" -f expected="$CURRENT_INDEX"
```

The workflow verifies the signed earlier image and checks native pulls before
and after moving the rolling tag. It refuses a stale expected digest. Both
dated tags and their evidence remain intact. Consumers pinned by digest must
explicitly update their deployments.

A shared check failure leaves the rolling tags untouched. A failure after a
move triggers a guarded restore when a previous index exists, followed by
both native pull checks. Cancellation, conflicting writes, failure on the
first release, or a failed restore require immediate manual inspection.
Pause promotion via a reviewed change to `automatic = false`. Withdraw an
unsafe rolling reference and issue an advisory if there is no safe target.
Protect the immutable dated tags and evidence.

A dated tag ahead of the rolling release holds automatic promotion.
After reviewing the cause, ship the corrected input on `main` and use
`recover` for that image with `expected` set to the current rolling index
or `none` if the private rolling tag was never created. Recovery allocates a
fresh dated sequence and repeats the gates. Check both manifests in the
rolling jobs. If a public release-note step alone fails, verify the existing
index again and finish its notes on the same tagged source commit.

## Alerts and costs

The [health workflow](../.github/workflows/weekly-health.yml) checks run
status once on **Monday at 18:47 UTC**. It performs no Debian checks, builds
of images or registry writes. It looks for a successful scheduled run or
full manual `publish all` in the previous 24 hours. A failed, cancelled,
partial or check-only run cannot substitute for a full run.

Watch Actions and enable workflow failure notifications. The plan summary
is the weekly security queue. Alerts stay in Actions. These workflows do
not open public issues. The health workflow fails on a
miss and emits a GitHub annotation. To test detection, run it with `drill=true`.
To recover, re-enable the schedule if disabled, run `publish all` from current
`main`, then dispatch health with `drill=false`. Inspect Actions directly if
both schedules stop. GitHub may [delay runs or disable public schedules after
60 days without activity](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#schedule).
A check inside the same repository cannot detect both workflows being disabled.

The workflows require a public source repository and use only standard
`ubuntu-24.04` and `ubuntu-24.04-arm` runners. They bound parallelism and
job durations, disable Go Actions caching and upload no Actions artifacts.
[Standard runners for public repositories](https://docs.github.com/en/billing/concepts/product-billing/github-actions)
are free. [GHCR image storage and bandwidth](https://docs.github.com/en/billing/concepts/product-billing/github-packages)
are currently free, including private container images. Recheck pricing
before changing visibility, runners, storage or registry. This design does
not impose an account-level spending cap.

## Support and retention

The initial Debian 13 maintenance window ends **2027-12-31 UTC**.
The policy stops new releases after that date and retains rollback. Review
the deadline, package availability and security coverage before renewing it.
During support, rescan the rolling release, the two newest dated releases
and every release dated within the last 90 days per image. Keep all shipped
indexes, manifests, dated tags, signatures, inventories, source records and
build inputs through support and any applicable redistribution period.
There is no automated deletion. Before manual cleanup, trace every retained
reference including evidence and rollback targets. Limit routine cleanup
to unreferenced candidates and caches.

## Notices and source files

Each package must have a nonempty copyright file in `/usr/share/doc` with a
verified origin. Some GCC runtime packages link to `gcc-14-base`. The version
2 signed `release.json` also records the destination, effective input digest
and source package names, versions, snapshot URLs, sizes and SHA-256 values.
The source index hash comes from the authenticated Debian `InRelease`.
`make sources` downloads and verifies the matching `.dsc` and source files.
Inspect the notices, availability and redistribution terms before launch.
Retain corresponding source material as required. A URL alone cannot guarantee
future availability.

## Public launch gates

**Launch remains disabled.** Keep the weekly and candidate packages private.
Never convert them into public packages. Use these steps only after maintainer
approval and a separate review of the private success, no-op, failure,
recovery, retention and redistribution evidence.

1. Review a policy change to `channel = "staging"` and `automatic = false`.
   Manually `stage` into fresh private packages named `static`, `base-nossl`,
   `base` and `cc`. Verify their entire history, dated digests, notices,
   evidence, source files and private pulls. Staging creates no rolling tag.
2. A maintainer must separately approve and [make each reviewed release
   package public](https://docs.github.com/en/packages/learn-github-packages/configuring-a-packages-access-control-and-visibility).
   This is irreversible. No workflow performs this step.
3. Review `channel = "public"` with `automatic = false`. Run `launch` for
   each image with its latest staged `tag` and `expected=none` while its
   signed checks remain fresh. Confirm anonymous pulls of the dated tag,
   digest and rolling tag and successful GitHub release notes. Review the
   pinned consumer verification below. Only then consider a separate PR to
   enable weekly public promotion.

## Verify a public release and trace files

After launch, use a reviewed checkout and a trusted index digest from the
release notes. The command also accepts a dated tag or `debian13`.
It downloads without registry credentials, verifies all four Cosign bundles
and the signed evidence, replays both inventories, and saves verified files.

```sh
make verify-release IMAGE=static REF="$INDEX"
dir="out/verified/static/${INDEX#sha256:}"
jq '.destination, .commit, .sources' "$dir/release.json"
```

The [signature guide](rehearsal.md#verification-and-signing) describes the
expected issuer and signing identity. The original OCI index binds the
platform manifests and BuildKit attestations. Inspect one inventory alone
using the following commands. For local builds substitute `out/static` for
`"$dir"`. Use `arm64` in the filename for the other architecture.

```sh
gzip -dc "$dir/amd64.inventory.jsonl.gz" |
  jq 'select(.path == "/etc/debian_version") | {path, sha256, layer_digest, origin}'
gzip -dc "$dir/amd64.inventory.jsonl.gz" |
  jq 'select(.path == "/etc/ssl/certs/ca-certificates.crt") |
      {path, sha256, package: .origin.package, generator: .origin.generator, revision: .origin.source_revision,
       rule: .origin.recipe_rule, inputs: .origin.inputs}'
```

The first record identifies the `base-files` package, version, archive hash
and path. The second identifies the `ca-certificates` package, `ca-bundle`
generator revision, rule and each certificate input with its SHA-256.
These input paths refer to files in the package archive. The generated
bundle carries their origins even when individual inputs are omitted.
