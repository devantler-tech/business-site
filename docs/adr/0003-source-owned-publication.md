# Source-owned website publication

## Decision

Business Site owns the source and release for devantler.tech. Platform serves
the website from that release's signed Go runtime image and deployment
package. Keeping the build, release and publication in Business Site ties the
deployed artifacts to the source repository and its required checks.

A [scheduled check](../../.github/workflows/auto-release-runtime.yaml) looks every ten
minutes for a `feat` or `fix` since the last stable tag. A timer lets the repository
retry after a pause or a move of `main` without giving CI permission to
start releases. The [manual workflow](../../.github/workflows/release-runtime.yaml)
keeps its dry run and exact commit confirmation. The two starts and the
[publisher](../../.github/workflows/publish-runtime.yaml) share one queue.

The schedule uses the commit GitHub chose on `main`. Only a run number passes
from selection to admission. The release reads GitHub again to check that the
commit is still on `main`, its signature and the successful push of `ci.yaml` for that commit and run. It checks
the current attempt, the original archive and the image signature and provenance.
Only then can the shared release workflow obtain its token. The publisher checks
the tagged commit independently, even if `main` has moved.

Both paths require the signed source policy and `RUNTIME_PUBLICATION_ENABLED=true`
to publish. Automatic starts also require `RUNTIME_AUTO_RELEASE_ENABLED=true`.
`RUNTIME_RELEASE_PAUSED=true` pauses automatic starts. For automatic starts, the
shared release job also checks immediately before creating the tag that it points
to the admitted commit. After verification,
server or portal changes get a signed-in check for the exact published version.
A separate reporter updates one issue so that the publisher needs no issue access.
See [release and recovery steps](../README.md#when-a-release-gets-stuck).

Platform verifies the signed package and reconciles the Business Site tenant
through Flux. The publication receipt records the source revision and artifact
digests. Verify both the receipt and live visitor routes after rollout.
[Runtime release and recovery guide](../../deploy/README.md)

## Amendment, 31 December 2026: releases at any hour

Releases used to stop while the nightly backup ran. A finished change could wait
two and a half hours, so the maintainer decided that normal work goes on during
the backup. A release restarts the website's programs, not the database, and the
database keeps its own daily backup. All other checks stay as they were.

## Amendment, 1 January 2027: a release stays with its commit

A release used to give up when CI for the newest commit on `main` was still
running, and the next attempt started over with an even newer commit. When changes
merged one after another, tested versions were passed over. In 14 hours, 16 of 32
postponed attempts had this cause
([#2452](https://github.com/devantler-tech/business-site/issues/2452)). An attempt
now waits for the CI of the commit it started on, and `main` may move on meanwhile.
The commit must still be on `main`, and an attempt that is out of date when it starts
still stops. Waiting ends at once when the publisher or a release by hand is next.

## Cutover evidence

GitHub Pages and the monorepo publisher are retired. The migration and its
verification remain recorded in the [source ownership issue](https://github.com/devantler-tech/business-site/issues/25),
the [monorepo publisher retirement](https://github.com/devantler-tech/monorepo/pull/4082),
and the [Platform cutover issue](https://github.com/devantler-tech/platform/issues/6177).
