# Public runtime package

This directory prepares the public website for the platform's namespace-bound
WebApp interface. The source-owned runtime publisher can publish this package after
explicit release admission. The platform applies it to serve the public site at
devantler.tech and the invitation-only portal at portal.devantler.tech.

The whole directory is published as one artifact and split into Kustomize overlays
([ADR 0016 in the monorepo](https://github.com/devantler-tech/monorepo/blob/main/docs/adr/0016-dev-and-prod-deployments.md)):

- `kustomization.yaml` is the prod entry the platform reconciles at the artifact root. It
  only includes `prod/`.
- `base/` holds the shared WebApp. The publisher pins its image in `base/webapp.yaml`.
- `prod/` holds the production routes, network policy, disruption budget, secret
  synchronization, the portal migration Job, the portal purge and the
  customer sign-in deadline check.
- [`bookkeeper/`](bookkeeper/README.md) holds the separate voucher collector, with an
  independently published image and a suspended schedule.

`deploy` and `deploy/prod` must render identical output.

Run the following from the repository root with the Node 26 version in
[`.node-version`](../.node-version), installed root dependencies, Kubectl and Docker.

```sh
kubectl kustomize deploy | node scripts/check-tenant-package.mjs
node --test scripts/tenant-package.test.mjs
node scripts/tenant-runtime-smoke.test.mjs
```

The last command exercises the committed immutable image. Source CI passes its
newly tested production image as an explicit argument, retaining the rendered
arguments and runtime restrictions. Neither mode verifies a registry signature;
that remains mandatory in the signed publisher's independent receipt check.

CI renders the production overlay and checks its WebApp, migration Job,
CronJobs, routes, SecretStore and network policies with
the pinned Platform policies and Kyverno engine. The Tenant graph supplies the
namespace labels. Each protected resource has an explicit refusal control for
creation and updates.

The pinned Platform WebApp compiler also produces the Deployment, Service and
HTTPRoute from the same rendered application. The admission check requires
those three generated objects and exercises policy for their ownership, the
Deployment's pod security and the HTTPRoute's hostname.

The package uses two replicas (the validator permits two or three), a
half-core/256 MiB limit and the real `/healthz` probe, plus an application-owned
disruption budget allowing one unavailable Pod.
On the portal host, `/statusz` answers `ok` or `not ok` for a check from outside. No probe
may use it: the restart it would cause does not help when the database is away. After `not ok:` comes
the part that fails: `database` (no answer within two seconds), `order-mail` (a confirmation that the
law requires has waited five minutes) or `customer-mail` (another email to a customer was refused),
followed by `code`, `invitation`, `invoice`, `offer` or `project` for the kind of email.
For the emails, look at the connection to the mail service first, and then at the recipient.
These are provisional bounds, not load, availability, actual drain or recovery evidence.
Only gateway ingress to the application port is opened. The only outbound rule
allows HTTPS (TCP 443) to exactly `api.numina.app`, `api.stripe.com`, Stripe's invoice file hosts
`pay.stripe.com`, `files.stripe.com`, `invoice.stripe.com` and `invoicedata.stripe.com`, the storage
they send a finished invoice file from (`stripe-upload-api.s3.us-west-1.amazonaws.com`), and
`ec.europa.eu`, the EU's VAT number check (VIES), for
the portal's default-off billing (below); its presence keeps every other egress
default-denied. Cilium matches these names only after its DNS proxy has seen the
lookup, which the platform's `business-site-dns-visibility` policy provides
(devantler-tech/platform#6337); a tenant policy may not name kube-system itself.
Other platform policies remain additive, so this is not an overriding deny
of every platform-granted connection. The package itself sets no database, broker or
activation value. The migration Job references its Platform-owned Secret. The checker accepts only the committed,
independently verified baseline image; a same-repository digest alone is insufficient.
That baseline predates the host and portal-settings arguments, so the smoke test
needs an image built from current source, as CI supplies.

The WebApp projects the one Secret the platform composes in this namespace,
`business-site-runtime`, read-only at `/run/webapp-inputs` with mode 0440 and the
application's primary group. It admits exactly fourteen items: `company-disclosure` as
`disclosure`, and `portal-settings`, `portal-client-secret`, `portal-database-ca`,
`smtp-username`, `smtp-password`, `portal-zitadel-token`, `portal-stalwart-booking`,
`portal-company-stripe-key`, `portal-company-stripe-webhook-secret`, `numina-api-key`,
`stripe-api-key`, `stripe-webhook-secret` and `portal-github-app` at their own names. While sign-in is off,
`portal-settings` holds only a `#` comment line, so the portal reads none of the other
portal items. Serving needs both the disclosure and the settings file: without that
Secret or any projected item the Pods do not start, so the Secret must exist before
this package is applied.
The Platform supplies an empty booking file until a connection is configured.
The portal reads it only when its booking projection setting names the file.
The Platform supplies empty company Stripe files before this package applies.
The production overlay mounts both files. The development overlay retains its
own four inputs. Company checkout stays paused until the separate Test mode
activation configures the projected key, signing secret and tax rate. Platform also
supplies `numina-api-key`, `stripe-api-key` and `stripe-webhook-secret`, each empty until
its record is stored, and the production overlay mounts them
(see [Portal billing inputs](#portal-billing-inputs)). `portal-github-app` is the
[file about our GitHub App](../server/REPOSITORIES.md#the-apps-settings). It is empty until the
App's record is complete, and only then do the portal settings name it.

The application declares the namespaced `openbao` SecretStore. Platform's runtime
ExternalSecret uses it to read the company disclosure and company Stripe inputs
for `business-site-runtime`. The store authenticates as the `business-site`
service account using the dedicated `business-site` OpenBao role. Platform owns
that role and limits its reads to specific entries.

The owner supplies the confirmed disclosure privately through the supported
store mechanism. Serving requires a valid disclosure file. The runtime snapshots
the file at startup, so disclosure rotation requires a reviewed restart. Keep
the value out of Git, images and publication receipts. Tests use fictional values
in disposable volumes.

The WebApp uses exactly `business-site.platform.devantler.tech`, where the public pages are
checked before a DNS switch. Two routes add the public names on their own gateway listeners:
`prod/http-route-public.yaml` for `devantler.tech` and `www.devantler.tech`, and
`prod/http-route-portal.yaml` for `portal.devantler.tech`. The runtime's `--public-host` and
`--portal-host` arguments route by host, so nothing is served twice: `portal.devantler.tech`
serves the portal at its root (`/`, `/sign-in`, …; an old `/portal…` address redirects 301
without the prefix) and redirects public pages to devantler.tech, `www` redirects to the
apex, and every other host serves the public pages and redirects `/portal…` to
the same path at the root of portal.devantler.tech ([ADR 0020](../docs/adr/0020-public-staging-hostname.md), amended
2026-11-13). The validator admits exactly these names and routes and refuses wildcards,
lookalikes and other tenants' names. Platform admits the hostnames, listeners and certificates
separately (devantler-tech/platform#6177). Do not apply this directory to an ambient cluster.

Issue #102 retains actual platform consumption proof and each adopted signed pair.
The input declarations tracked by #300 require their own newly verified signed
image/manifest publication before consumption; the earlier v1.0.2 pair does not
contain these declarations and cannot be relabeled as doing so.
See [the original source-contract decision](../docs/adr/0019-public-tenant-package.md)
and [the staging-hostname decision](../docs/adr/0020-public-staging-hostname.md).

## Portal settings and invitations

[Workspace chat and announcements](../server/CHAT.md) use the existing protected settings file.
The optional connection stays in memory. Its four production flags are independent of sign-in.

The WebApp has no environment variables, so the portal reads its settings from
one projected file selected with `--portal-settings-projection
/run/webapp-inputs/portal-settings`. The file uses the same confinement as the
disclosure projection (root- or process-owned, mode 0440 with the application's
primary group, at most 16 KiB). The WebApp passes that argument and projects the
file from `business-site-runtime`. Switching sign-in on changes that Secret's
settings item, adds the platform's database and broker egress and restarts the
Pods; these manifests stay unchanged.

Lines are `KEY=value`, separated by LF. Blank lines and lines starting with `#`
are ignored; a file with no keys keeps the portal as it is today: no portal database or
broker connection and sign-in off. The accepted keys keep their existing meaning
(the billing keys are under [Portal billing inputs](#portal-billing-inputs)):

| Key                                       | Value                                                   |
|-------------------------------------------|---------------------------------------------------------|
| `PORTAL_DATABASE_URL`                     | verified-TLS `postgres://` URI for `portal_web` (below) |
| `PORTAL_OIDC_ISSUER`                      | `https://login.devantler.tech`                          |
| `PORTAL_OIDC_CLIENT_ID`                   | `business-portal`                                       |
| `PORTAL_CALLBACK_URL`                     | `https://portal.devantler.tech/callback`                |
| `PORTAL_CLIENT_SECRET_PROJECTION_FILE`    | `/run/webapp-inputs/portal-client-secret`               |
| `PORTAL_IDENTITY_PROFILE`                 | `production`, only when sign-in is switched on          |
| `PORTAL_IDENTITY_FLAG`                    | provider JSON for `portal-identity`, with the profile   |
| `PORTAL_UPSTREAM_END_SESSION_URL`         | optional: ZITADEL's `end_session` endpoint              |
| `PORTAL_UPSTREAM_CLIENT_ID`               | optional: customer Dex's client ID in ZITADEL           |
| `PORTAL_OPERATOR_SUBJECTS`                | optional: comma-separated operator subjects (below)     |
| `PORTAL_HOSTED_ADDRESSES`                 | optional: our public IPv4[,IPv6] for customer domains   |
| `PORTAL_GITHUB_APP_PROJECTION_FILE`       | optional: [App for customer repositories][github-app]   |
| `PORTAL_AGENT_AUDIENCE`                   | optional: dedicated machine JWT audience, paired below  |
| `PORTAL_AGENT_SUBJECTS`                   | optional: JSON issuer/subject/grants list, paired below |
| `PORTAL_STALWART_BOOKING_PROJECTION_FILE` | optional production path to the confined booking JSON   |

Appointment history, introductory booking, cancellation and operator calendar conflicts each have
an independent production flag. Project the booking JSON separately from the settings file and
verify the selected calendar before enabling booking. [Private appointment availability](../server/BOOKINGS.md#stalwart-connection)

The database URI names host `business-site-portal-db-rw.business-site.svc`,
port 5432, database `portal` and login `portal_web` with its password, and the query
`sslmode=verify-full&sslrootcert=/run/webapp-inputs/portal-database-ca`.

The production overlay ships the upstream logout endpoint and its public client ID as
a pair. An existing complete projection takes precedence. The package defaults take
effect when a complete portal starts with both projected logout keys absent. Sign-out
and a refused sign-in then also end the ZITADEL session. The ZITADEL client must list
`https://portal.devantler.tech/signed-out` and `https://devantler.tech/` as post-logout addresses.

`PORTAL_OPERATOR_SUBJECTS` requires all five dependency keys. It lists the exact
customer Dex subjects of the operators, separated by commas. Configure the
ZITADEL subject for an operator whose GitHub account is linked in ZITADEL.
Customers and operators both use [the portal sign-in page](https://portal.devantler.tech/sign-in).
The server selects the role and workspace from the verified identity and current
membership. Once a ZITADEL operator subject is configured, the
`/operator/sign-in` bookmark opens the same page. Deployments configured with
only legacy platform operator subjects retain the earlier platform sign-in.
See [the customer identity guide](../server/CUSTOMER-IDENTITY.md).

[github-app]: ../server/REPOSITORIES.md#the-apps-settings

The five dependency keys come all together or not at all. With them but no
activation keys, startup checks the database login and grants and discovers
Dex, but sign-in stays off. The runtime skips well-formed portal settings outside
its supported set and logs how many it skipped. Repeated keys, empty values,
surrounding whitespace and CR line endings are refused. The staging lease and
the owner-only secret file stay environment-only, and no supported portal
variable may also be inherited from the environment. Logs and errors omit
setting names, values and paths. Restart to rotate.

The two machine keys are both-or-neither and require the complete portal. They contain
public policy only; no machine secret is projected into this application. The audience
must differ from the browser client, and every listed issuer must match the portal broker.
Agents are read-only by default, with exact write grants from a closed catalogue; money
and deletion grants are always refused. See [machine callers](../server/CUSTOMER-IDENTITY.md#machine-callers)
for the complete format, token limits and action names. Deploy a runtime with
forward-compatible projection support before adding keys older versions do not
recognize. A skipped setting takes effect once a runtime that supports it starts.

With sign-in on, invite customers from a web pod as
[CUSTOMER-IDENTITY.md](../server/CUSTOMER-IDENTITY.md#invite-a-customer) describes.

## Portal schema migration

`job-portal-migration.yaml` runs the schema migration once per release
([MIGRATIONS.md](../server/MIGRATIONS.md#run-the-explicit-job)), as login `portal_migrator`
(which owns database `portal`) with `--runtime-role portal_web`:

- **Image.** The publisher pins the WebApp's image. `prod/kustomization.yaml` copies
  that image into the Job, so the Job always runs its own release. The Job carries the
  `kustomize.toolkit.fluxcd.io/force` annotation, so Flux recreates it when the image changes.
- **Input.** The platform supplies Secret `business-site-portal-db-migration` with `database-url`
  and `ca.crt` (devantler-tech/platform#6372). It is mounted read-only at `/run/portal-migration`
  with mode 0400 and `fsGroup` 65532, which the kubelet writes as 0440 root:65532. So the Job
  uses `--migration-database-projection`; the strict `--migration-database-file` refuses group
  bits. The CA is copied to a private file under `/tmp`, a memory `emptyDir`, which is sticky
  (1777) as the job requires. A disk `emptyDir` is not.
- **Network.** Its pods carry `app.kubernetes.io/name: business-site-portal-migration`, so
  neither the web policy nor the disruption budget selects them. The platform's
  `business-site-portal-migration` policy allows only TCP 5432 to the portal database and DNS.
- **Order.** Flux applies the Job and the new WebApp together and cannot order them within one
  package. With the portal on, web startup refuses to serve until the ledger holds the release's
  migrations, so new pods become ready only after the Job. Old pods keep serving meanwhile.
- **Failure.** It retries at most twice within 240 seconds, inside Flux's five-minute health
  wait. A terminally failed Job stays failed when Flux reconciles the same release. After
  resolving a transient cause, verify that the failed Job's pods have exited, the same
  signed release is still selected, and its migrator supports the committed ledger.
  An authorized platform operator can then delete that failed Job. Flux recreates it
  from the signed release on the next reconcile. Verify that the replacement Job completes
  and the tenant Kustomization becomes Ready.

### Recovery after an additive migration

An older web pod can keep serving after an additive migration, while its release's migration
Job refuses ledger versions beyond its embedded list. A responding homepage alone cannot
show that the older package will reconcile.

1. Check the migration Job result and the committed ledger versions and checksums through the
   authorized database read path. Treat the Job's generic failure as inconclusive. Record the
   last successful migration image and the attempted and applied Flux revisions.
2. If migrations from the newer release committed, prepare a forward fix that retains every
   committed migration byte for byte. Rehearse upgrade and recovery on disposable PostgreSQL
   with the release's migration command and separate migration and runtime roles. Verify that
   a repeat run leaves the ledger unchanged and preserves an existing synthetic record.
3. Use the normal signed release workflow and the platform's
   [tenant recovery procedure](https://github.com/devantler-tech/platform/blob/main/docs/TENANTS.md#releases-reach-production-by-themselves).
   Check that Flux applied the intended signed manifest digest, the Job completed from the
   paired runtime image, and the rollout and Kustomization remain ready on a later reconcile.
   Complete an authenticated portal journey before closing the recovery.

Preserve the committed ledger and the separate database roles throughout recovery. If a
forward fix is unavailable, use the separately authorized backup and restore procedure.

## Weekly business numbers

`cronjob-weekly-numbers.yaml` totals the last two weeks every six hours from 04:17 Copenhagen time
([server/README.md](../server/README.md#weekly-business-numbers)). It uses the release's image and the
migration Job's Secret like the retention purge below, but only reads. If it fails, those totals
are missing until the next run and nothing else is affected.

## Portal retention purge

`cronjob-portal-retention.yaml` runs the retention purge
([server/README.md](../server/README.md#retention-purge-job)) every day at 03:17 Copenhagen
time. It deletes the portal records of former clients 3 years after their last membership ended,
as the privacy notice states, and reports of illegal content 1 year after their case closed:

- **Image and input.** Same as the migration Job. `prod/kustomization.yaml` copies the WebApp's
  pinned image into it, and it reads the platform's `business-site-portal-db-migration` Secret
  through `--migration-database-projection`, as the migration role. The runtime cannot delete
  this history.
- **Network.** Its pods carry the migration Job's `app.kubernetes.io/name:
  business-site-portal-migration` label, with `app.kubernetes.io/component: retention-purge`.
  The platform's migration policy is therefore its only path to the database.
- **Runs.** `concurrencyPolicy: Forbid`, no retries and a 300-second deadline. What a failed run
  did not delete, a later run tries again. Flux does not wait on a CronJob, so a failed run never
  makes the tenant unhealthy: the platform's scheduled-job alert has to watch this job. Each run
  logs only how many former clients lost records and how many closed content reports went.
- **Before the migration.** While a new release's migration Job has not finished, the purge's
  schema ownership check refuses to run, so it never deletes against an older schema.

## Project code check

`cronjob-project-code-check.yaml` downloads the code of every listed customer project every day at 04:47
Copenhagen time and keeps none of it
([server/REQUESTS.md](../server/REQUESTS.md#download-the-code-of-a-delivered-project), "The daily check"):

- **Image and login.** `prod/kustomization.yaml` copies the WebApp's pinned image into it. It runs as the
  portal's account `business-site-ses`, with a ten-minute proof for our token broker and no mail token.
- **Platform.** The policy `business-site-ses-workload` admits that account for Jobs of this name only, and
  `cilium-network-policy-project-code-check.yaml` limits them to the broker, GitHub and DNS.
- **Runs.** Two retries and a 900-second deadline. Flux does not wait on a CronJob, so a failed run never makes
  the tenant unhealthy: the platform's scheduled-job alert reports it.

## Customer sign-in deadlines

`business-site-customer-retention` counts the closed customer sign-ins that are due
for deletion. It changes nothing. The separate three-year purge keeps its own
schedule and role.
The deployment overlay copies the WebApp image into the check, replacing the
source baseline when the publisher pins a release.

It runs every day at 05:17 Copenhagen time. It allows five minutes to
start and five minutes to finish, without overlaps or retries. Keep the last
three successes and three failures available for observation. The single
`check` container uses the default service account without a mounted token and a
read-only root. A private 1 MiB memory volume at `/tmp` holds the temporary CA copy.

Platform supplies the dedicated `business-site-customer-retention` projection and
limits the check's network access to DNS, the database and the sign-in directory
(devantler-tech/platform#8761). Ten minutes before the check, a job there renews
the login's read-only rights. The read-only volume at `/run/customer-retention`
admits exactly three files.

- `settings` contains only the seven fields below, from the approved deployment.
- `ca.crt` supplies the database trust root for full TLS verification.
- `reader-token` supplies the independent directory reader credential.

Use `PORTAL_DATABASE_URL` for a dedicated read-only login with
`sslmode=verify-full` and `sslrootcert=/run/customer-retention/ca.crt`.
Set `PORTAL_ZITADEL_TOKEN_PROJECTION_FILE` to `/run/customer-retention/reader-token`.
The other fields are `PORTAL_OIDC_ISSUER`, `PORTAL_OPERATOR_SUBJECTS`,
`PORTAL_ZITADEL_URL`, `PORTAL_ZITADEL_ORG_ID` and `PORTAL_RETENTION_CONTROL_ID`.
Never reuse the web, migration or account removal credentials.

A release within five minutes after 05:17 can start that day's run late. Rely on a
result only when the run belongs to the current release.

Only a matching exit code and termination file can prove the result. Exit 0
with `customer-retention/v1 clear` means nothing needs attention. Exit 0 with
`customer-retention/v1 action` requires review, and the portal emails the operator
when a closed sign-in is due. Treat every other result,
including absent, stale or incomplete evidence, as unknown. Keep reports
private. No result authorizes account removal. To stop future runs, set
`suspend: true` in the manifest and in `scripts/check-tenant-package.mjs`, and
release it. An existing run may finish.

## Portal billing inputs

The portal invoices through Numina and takes cards through Stripe
([BILLING.md](../server/BILLING.md)). Both paths stay off behind the
false-default `portal-invoice-billing` and `portal-card-billing` flags, which
have no environment mapping. Enabling these paths requires Platform to supply
their OpenBao-backed inputs through `business-site-runtime` before the WebApp
projects them. This is separate from the company Stripe files it already
projects for Test mode. The production overlay already mounts `numina-api-key`,
`stripe-api-key` and `stripe-webhook-secret`: Platform reserves them, empty while
nothing is stored, and names them in the portal settings only when the stored
record is well formed.

The WebApp mounts one required Secret projection. Before adding a file to it,
verify that Platform supplies the corresponding key. A missing key keeps every
new Pod from starting, including the public pages.

| Credential            | File under `/run/webapp-inputs/` |
|-----------------------|----------------------------------|
| Stripe API key        | `stripe-api-key`                 |
| Stripe webhook secret | `stripe-webhook-secret`          |

The runtime reads a key file only when the portal settings name it, so until
then nothing reads these keys, and each may be empty until its setting names it.
A named file uses the disclosure
projection's confinement: a nonempty regular file, root- or process-owned,
mode 0440 with the application's primary group, at most 16 KiB. One trailing
LF or CRLF is removed.

To configure a path, add its lines to the portal settings file. The runtime
refuses billing lines unless the five dependency keys above are present:

```text
PORTAL_NUMINA_TOKEN_FILE=/run/webapp-inputs/numina-api-key
PORTAL_NUMINA_COMPANY_ID=<Numina company UUID>
PORTAL_STRIPE_KEY_FILE=/run/webapp-inputs/stripe-api-key
PORTAL_STRIPE_WEBHOOK_SECRET_FILE=/run/webapp-inputs/stripe-webhook-secret
PORTAL_STRIPE_TAX_RATE=txr_…
```

Set both Numina lines: without the company line the invoice path stays
withheld. The portal starts with the whole invoice
path withheld (invoice orders, Pace and order changes on invoice orders, and
the sync that invoices charges and reads payments) and opens it, with the sync,
once Numina confirms in the background that the key belongs to that company
and holds the five invoice and contact scopes. The site serves throughout. A
definite refusal keeps the path withheld until the next pod start; an
inconclusive check is retried with backoff (`server/BILLING.md`). The sync
invoices nothing while its flag is off.
The three Stripe lines come together or not at all;
`PORTAL_STRIPE_TAX_RATE` is the ID of the inclusive 25% VAT tax rate in the
Stripe Dashboard (`server/BILLING.md`), not a secret. Omit the optional
settings to keep their defaults:

| Key                           | Default                  |
|-------------------------------|--------------------------|
| `PORTAL_NUMINA_API_URL`       | `https://api.numina.app` |
| `PORTAL_NUMINA_SALES_ACCOUNT` | `1010`                   |
| `PORTAL_NUMINA_VAT_CODE`      | `U25`                    |
| `PORTAL_STRIPE_API_URL`       | `https://api.stripe.com` |

The Numina settings other than the key file are refused without it. Another API
origin also needs its own egress rule. The flags still decide whether anything
is invoiced or charged.

## Portal email inputs

The portal emails returning-customer invitations, order confirmations and withdrawal receipts
([BILLING.md](../server/BILLING.md#emails)) through the site's send-only SES sender
(devantler-tech/platform#5400). The portal sends only while sign-in is on. The
order and withdrawal flags still govern those workflows.

The SES API transport requires all three portal settings together:

```text
PORTAL_SES_REGION=eu-central-1
PORTAL_SES_ROLE_ARN=<send-only IAM role ARN>
PORTAL_SES_TOKEN_FILE=<absolute path to the projected service account token>
```

The deployment projects a rotating token with the `sts.amazonaws.com` audience,
file access for the portal process's user or primary group, and egress to regional
STS and SES over HTTPS. The IAM role trusts the workload's service account and
allows sending from the site's verified sender. The runtime reads the projection
again when its temporary AWS credentials need renewal. Replace the SMTP settings
when activating SES API delivery.

For SMTP deployments, the platform adds the sender's OpenBao entry
`apps/business-site/smtp` (`username`, `password`) to `business-site-runtime` as
`smtp-username` and `smtp-password` (devantler-tech/platform#6368), and its portal egress
policy allows `email-smtp.eu-central-1.amazonaws.com` on port 587. The WebApp projects both
files. Nothing reads them until the portal settings name them:

```text
PORTAL_SMTP_USERNAME_FILE=/run/webapp-inputs/smtp-username
PORTAL_SMTP_PASSWORD_FILE=/run/webapp-inputs/smtp-password
```

SMTP requires both projected credential files. `PORTAL_SMTP_ADDR` defaults to
`email-smtp.eu-central-1.amazonaws.com:587`. Both transports use the disclosure
projection's file confinement and accept `PORTAL_MAIL_FROM`, which defaults to
`no-reply@devantler.tech`.

`PORTAL_OPERATOR_MAIL` is the address that is told about new requests, answers to offers, orders,
withdrawals and reports (`server/BILLING.md`). It is optional and needs a configured transport.

## Offline publication receipt admission

With the exact Go compiler from `server/go.mod`, run this from `server/` against
an unextracted publication ZIP downloaded from a separately verified successful
main-push CI run. Supply that run's source, current original attempt and artifact
metadata; do not derive the expected values from the archive itself.

```sh
go run ./cmd/runtime-receipt --archive /private/tmp/publication.zip \
  --sha256 "$EXPECTED_ARCHIVE_SHA256" --source "$EXPECTED_SOURCE_SHA" \
  --run "$EXPECTED_CI_RUN_ID" --attempt "$EXPECTED_CI_ATTEMPT" \
  --artifact "$EXPECTED_ARTIFACT_ID"
go test -race ./cmd/runtime-receipt -count=1 -timeout=45s
```

The explicit command makes no network request or filesystem write. It emits the
eleven-field receipt only after verifying the archive digest, exact five regular
JSON members, complete streams and source/run/attempt/profile/signer bindings.
The Cosign `attestation.json` member may contain multiple JSON records, as a
successful retry can verify earlier attestations for the same image digest. Every
record must be valid, the stream must be nonempty, and all other members still
require exactly one JSON value. This does not replace cryptographic verification.
It reads one descriptor into a bounded snapshot, never extracts paths, and rejects
symlinks, pipes, ambiguous receipt keys and unsafe numeric IDs. Compressed input
is limited to 4 MiB, each expanded member to 2 MiB, total expanded content to
8 MiB and the receipt to 16 KiB. Refusals emit no receipt or inspected values.

Artifact ID syntax is validated, not its ownership: the caller must bind the ID,
digest and original current successful CI attempt through GitHub's API before
downloading. Use non-extracting artifact download with digest errors enabled.
Archive admission does not verify signatures, provenance, current GitHub state,
release identity or image/manifest publication. The accepted immutable publisher
verifier and independent paired-artifact readback remain mandatory under #276.

## Source-owned runtime release

Each main push has its own CI concurrency group and can enter validation as soon as GitHub
admits its jobs. Overlapping builds stage images under separate run and attempt tags.
Superseded pull request and merge-group builds still cancel within their ref. The protected
stable-release publisher serializes version publication separately.

The [scheduled check](../docs/README.md#when-a-release-gets-stuck) can start a release
of the signed tip of `main`. A manual start on `main` confirms the full commit instead.
The publisher accepts stable releases created and published
by either botantler GitHub App, `botantler-1[bot]` or `botantler-2[bot]`, each pinned to its
numeric id. The GitHub token broker (devantler-tech/monorepo ADR 0020) mints each release
token from whichever App has more rate limit left, so either App may author a release. The
App that authors a release must also publish it; any other account, including a look-alike
login, is refused.

`auto-release-runtime.yaml` and `release-runtime.yaml` each require a successful main push CI run
for the exact caller commit. Each reads current API metadata, downloads only the
bounded publication ZIP without extraction and executes the source-owned receipt reader. The
accepted immutable shared verifier then authenticates the original image signature and complete
provenance against a temporary deployment copy; source manifests are never edited by admission.
Both callers check the [Platform production lane](https://github.com/devantler-tech/platform/blob/main/docs/production-lane.md)
before admission and again after verifying the original image. An open reservation, an occupied
merge queue, an active deploy or recovery, or an incomplete status read postpones the release.
Only then can the shared release tool obtain its GitHub App token, which it gets from the GitHub
token broker with the release job's OIDC identity (devantler-tech/monorepo ADR 0020). The caller
forwards no secret, disables issue side effects and uses the main-only GitHub release
configuration; it does not publish an npm package.

After the source has merged and its main CI has succeeded, the explicit nonpublishing preflight is:

```sh
gh workflow run release-runtime.yaml --ref main -f mode=dry-run
```

The dry run exercises the effective App credentials and release decision without
creating a tag, release or registry publication. It reports whether the production
lane would postpone a release. Require it to pass for the reviewed source before
dispatching a release.

Pass the full verified commit as `expected_source` to release the same source.
Both release dispatch and stable-tag publication require the repository setting
`RUNTIME_PUBLICATION_ENABLED` to be `true` and `.github/runtime-publication` to
contain the single line `enabled` in the frozen signed source. Use a reviewed
source change to enable the policy after the rollout prerequisites pass.
After production activation, leave the repository setting enabled between
ordinary releases. Setting it to `false` stops new
publication admissions, including those for a source already marked `enabled`.

```sh
gh workflow run release-runtime.yaml --ref main -f mode=release -f expected_source="$source"
```

If `main` advances before GitHub binds the dispatch, repeat the preflight for the new
signed commit. Both admission jobs disable Go-cache reuse. The `release: published`
caller follows the actual stable tag and its original CI receipt as `main` advances. Its
`publish` job runs the commit-pinned `devantler-tech/.github/actions/publish-app` action in
`prebuilt-webapp` mode, directly in this workflow, so the image and the manifests are signed as
`publish-runtime.yaml` on the release tag: this repository signs its own releases
(devantler-tech/monorepo ADR 0017). The action stages, signs and verifies both digests before it
exposes the version, and never rebuilds the image. The release-only tool uses Node 22 and npm 11.
The application builds and validates with the Node 26 version in
[`.node-version`](../.node-version) and npm 11.

The final read-only job verifies both immutable subjects and both version aliases as signed by
this repository's release workflow on the release tag, the only accepted publisher identity, with
paired source/version/run/attempt/original-CI/public-digest claims.
It compares the actual manifest package with the source YAML, allowing only the separately verified
image pin, and rechecks current CI/publication attempts. The verifier creates an exclusive extraction
directory for Flux before pulling the authenticated immutable package. A failed or partial pull
never emits a publication receipt. Before and after those registry reads,
it also requires the release to remain published and its lightweight or bounded annotated tag to
resolve to the verified source. Its public
`business-site-runtime-publication` artifact is emitted only after verification succeeds.
An accepted dispatch, a GitHub release or a successful reusable job alone is not a verified pair.
Version tags are published sequentially, not atomically; the queue is not a guarantee that deliberate
older reruns cannot affect latest. A partial publication remains a failure, never permission to
enable recovery or bypass an occupied version.

Issue #276 is complete: release v1.0.1 from source `f7212b4120446d95079b768e78f4194a8597a6f7`
published an independently verified signed image/manifest pair. That release still contains the
old inert hostname; the staging-hostname change requires a subsequent verified publication before
consumption. Its receipt is recorded on #102, not inferred from this source directory.
Issue #102 retains platform registration, rollback, live acceptance and the separate private-portal
requirements. No deployed portal or new credential scope is implied by this source configuration.

## Agent rules

Shared manifests live in `deploy/base/`, and production manifests live in `deploy/prod/`.
The root `kustomization.yaml` includes only `prod/`.
One runtime serves `devantler.tech` (public pages) and `portal.devantler.tech`
(the portal), routing by host so nothing appears twice, and it grants no portal activation. Platform
hostname approval and registration remain separate. The source-owned runtime release/publisher
callers are default-off behind the explicit `RUNTIME_PUBLICATION_ENABLED` repository variable.
Original main-CI archive admission, the accepted original-image verifier and independent paired
publication readback are mandatory. Keep private dependencies and migration inputs absent; the
platform's projected `business-site-runtime` Secret supplies private portal inputs. The production
deployment package supplies the public upstream logout defaults. The schema migration Job reads only
the platform's `business-site-portal-db-migration` Secret.
