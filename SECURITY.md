# Security and support

The images are in private testing. Public tags and a response-time commitment
are pending launch review. We maintain the Debian 13 family for Linux amd64
and arm64 through **2027-12-31 UTC** under the [catalog policy](policy/catalog.toml).
Review the date before extending it. See [Debian's own support timeline](https://www.debian.org/releases/trixie/).

## Reporting

[Report a vulnerability privately](https://github.com/fewerparts/distroless/security/advisories/new)
using GitHub's security advisory form. Keep sensitive details and proof of
concept code out of public issues, pull requests and Actions logs.

Include the image, index or manifest digest, architecture, affected
path or package version, observed impact and minimal reproduction. Include
the source commit and verification output if relevant. Redact secrets.
For a vulnerability in a Debian component, also use the
[Debian security team's reporting process](https://www.debian.org/security/).

## How we handle findings

* The [weekly workflow](docs/operations.md) verifies existing release evidence,
  rescans supported digests and reports affected versions together. Compare
  findings with the [Debian security tracker](https://security-tracker.debian.org/tracker/)
  and the exact Debian package version, including backports.
* New releases require the full native test matrix and a Trivy database no
  older than 48 hours. Critical findings and high findings with an available
  fix block release under the [vulnerability policy](policy/vulnerabilities.toml).
  An exception requires maintainer review, a specific image, package, version
  and advisory, a reason, a review PR and an expiry. Preserve the original reports.
* For urgent fixes use the manual urgent path, review and merge the update,
  then rerun it from the new protected head. Review release digests and alert
  affected consumers after coordinated disclosure. Include affected and
  replacement digests, platform scope and mitigation.
* [Rollback](docs/operations.md#rollback-and-recovery) moves only the rolling tag.
  Pinned deployments must deliberately switch digests. Verify the replacement
  and redeploy. If no safe version exists, suspend promotion, withdraw the
  unsafe rolling reference and warn consumers.
