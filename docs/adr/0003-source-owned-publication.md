# Source-owned website publication

## Decision

Business Site owns the source and release for devantler.tech. Platform serves
the website from that release's signed Go runtime image and deployment
package. Keeping the build, release and publication in Business Site ties the
deployed artifacts to the source repository and its required checks.

CI tests the exact source revision and builds the production runtime. The
release workflow admits the source and its CI evidence. The runtime publisher
independently verifies the release and publishes the signed image and manifests.
Release mode and the runtime publisher both require
`RUNTIME_PUBLICATION_ENABLED` to be `true`. The release workflow can run its
admission checks in dry-run mode even when the switch is off.
[Release workflow](../../.github/workflows/release-runtime.yaml) ·
[Runtime publisher](../../.github/workflows/publish-runtime.yaml)

Platform verifies the signed package and reconciles the Business Site tenant
through Flux. The publication receipt records the source revision and artifact
digests. Verify both the receipt and live visitor routes after rollout.
[Runtime release and recovery guide](../../deploy/README.md)

## Cutover evidence

GitHub Pages and the monorepo publisher are retired. The migration and its
verification remain recorded in the [source ownership issue](https://github.com/devantler-tech/business-site/issues/25),
the [monorepo publisher retirement](https://github.com/devantler-tech/monorepo/pull/4082),
and the [Platform cutover issue](https://github.com/devantler-tech/platform/issues/6177).
