# Portal identity and browser sign-in

This module supplies a Go executable composing the selected public output with the
**default-off HTTP identity handlers**, not a deployed portal. It discovers one configured HTTPS
OIDC broker through maintained go-oidc, verifies signed ID tokens and the attempt
nonce, and uses PostgreSQL for browser-bound login attempts, bound invitations
and current client/operator membership. Accounts use issuer + subject, not email.
Synthetic tests use a local TLS broker with generated keys; they are not proof of
live Dex, Google or Microsoft federation.

The separate [private booking boundary](BOOKINGS.md) computes candidate intervals only.
It has no registered route or runtime configuration; missing operator policy and unknown
availability deny slots. Durable reservations, calendar effects and customer activation remain
sequential delivery gates.

For the credential-free public-site first run and contribution workflow, start with the
[repository README](../README.md) and [contribution guide](../CONTRIBUTING.md). This reference
covers the optional combined runtime and its separate disposable database tests. Implementation
history starts at [business-site#33](https://github.com/devantler-tech/business-site/issues/33)
under [monorepo#3936](https://github.com/devantler-tech/monorepo/issues/3936).

The foundation evaluates the boolean OpenFeature flag `portal-identity` with a
false default on every operation, using the application's injected SDK client.
Missing client/flag, false, a wrong type or evaluation error all deny access;
missing broker/store also denies it. Changing the provider to false closes the
boundary without creating a new service. Ordinary startup installs the maintained
SDK's no-op provider. The optional [bounded staging provider](#bounded-identity-staging)
uses operator-only process configuration; it is not production activation.
Public static builds
never import this module. The existing mock preview remains a separate simulation.
The temporary release flag's retirement task is [#34](https://github.com/devantler-tech/business-site/issues/34),
with a review date of 10 November 2026. An overdue review is not activation
permission: keep it closed until the remaining parent release gates are proved.

## Security boundary and remaining work

`Begin` stores independent state/browser digests, nonce and a PKCE verifier
for ten minutes. `Complete` atomically consumes the browser-bound attempt and
checks the signed token/nonce before redeeming a subject-bound invitation.
Concurrent attempts cannot consume one invitation twice. A duplicate identity
cannot transfer clients or revive revoked access. Membership is re-read on every
authorization, which requires a concrete server-owned record client ID.

`Browser` constructs sign-in, callback, private workspace, operator and logout handlers
for one fixed HTTPS callback. A callback at `/callback` mounts the portal at the root of its
own host (`https://portal.devantler.tech/callback` in production); `/portal/callback` mounts it
under `/portal` on a host it shares with the public site. Routes and feature gates are
registered once under `/portal`; at the root, each request is mapped onto them and every
redirect and rendered link drops the prefix. Links back to the public website then name
its origin (`https://<--public-host>`), because `/` there is the portal itself; a root-mounted
portal without it is refused. The callback consumes the
browser-bound attempt before exchanging the authorization code with its S256 PKCE
verifier. Code exchange is bounded and cannot follow redirects. Signed issuer,
audience, expiry and nonce checks remain mandatory. No return URL, email, provider
group or browser-supplied role grants authority.

The sign-in POST finishes in a no-store, context-escaped HTML handoff document
with an immediate native refresh and accessible broker link. Browser navigation
then starts a new document journey: Chromium otherwise applies the submitting
page's `form-action` policy to every redirect through upstream providers. The
portal retains its strict policy and knows only its configured broker; it does
not allow arbitrary form destinations or maintain a social-provider origin list.

Opaque SCS sessions are stored in PostgreSQL with hashed storage keys. A verified,
unexpired sign-in proof starts a new portal session with a 30-minute absolute
deadline. Logout destroys the session. Contact confirmation preserves its
original deadline. A completed login keeps its opaque cookie across browser
restarts until that deadline. Unfinished sign-ins remain session-only.
Visiting the public website does not sign out or extend the
session. The portal's website links preserve English/Danish, and returning with
a valid session opens the workspace directly. A new authorization can reuse the
provider's SSO session subject to its existing authentication/MFA policy.
Each private request rechecks current membership and the incarnation bound by
its verified sign-in. A membership change invalidates prior sessions, including
late session writes; reactivation requires a fresh sign-in.
Only a stored operator role can access `/portal/operator`. Session and CSRF
cookies are Secure, HttpOnly, SameSite=Lax and `__Host-` scoped. Patched nosurf
protects state-changing forms; fixed Host/Origin checks, no-store responses and
an origin-only referrer policy complement it. EN/DA native forms support keyboard,
responsive layout and System/Light/Dark appearance. Only public CSS/JS are exposed.

The six private page templates share their document metadata, header and footer
through ordinary Go `html/template` definitions in `portal.html`. Each page keeps
its existing native forms, content and navigation targets. This presentation
sharing adds no renderer process. `Browser` and the production executable use Go
presentation without a Node worker or private-renderer activation mapping.
Contact responses buffer the complete frame and revalidate the original durable session/client
after waits. A replacement identity, client or extended deadline cannot authorize
the original response, and a read never refreshes or resurrects a deleted session.

`Invite` and `Revoke` remain **trusted control-plane operations**. The authenticated
[operator customer area](CUSTOMER-IDENTITY.md) exposes bounded, audited invitation,
workspace and member actions, with a separate restricted machine identity policy.
No anonymous endpoint grants membership. `Complete` accepts only a server-obtained
token, never a browser authentication claim.

Authenticated clients can edit their name, contact email and optional company at
`/portal/contact`. The actual query uses current server-owned issuer/subject membership
to select the client record; URL/form client IDs and operator overrides are not accepted.
After reading, it rechecks current client membership and the original client
binding before returning even an empty profile. Membership SQL completion also
checks expiry and cancellation. These are final read authorization checkpoints,
not an atomic guarantee against a later change or a way to retract received data.
CSRF/origin checks and bounded single-value fields protect saves. A revision comparison
rejects stale/concurrent updates instead of silently overwriting newer details.
Saved addresses are **unverified** unless the client explicitly completes the
separately default-off [sign-in-provider confirmation](CONTACTS.md) for that exact
saved address/revision. Any profile edit clears confirmation. Neither state links
sign-in identities, authorizes orders or verifies agreements/payments. No mail
delivery provider, SMTP connection or individual identity-provider SDK is used.
Do not enable real contact collection before the parent's privacy/retention gates clear.

The parent remains open for production broker/provider configuration and
ingress deployment, configured-provider contact proof, other-address verification,
retention/expired-record cleanup and
deployed two-client/operator proof. `Browser` requires a live least-privilege store,
a configured broker and a private client secret; construction neither migrates
the database nor enables the injected flag. There is no production identity endpoint,
production customer intake, payment, queue, MCP or work execution. No paid service is used.

The separately default-off [project-request intake](REQUESTS.md) lets a synthetic
invited client submit a free brief and revisit a durable private receipt. It does
not create an order, approve a price, accept an agreement or authorize execution.
The independent false-default `portal-triage` gate adds read-only operator review
over those same immutable records, with current operator authorization and bounded
oldest-first pagination. It neither joins contact profiles nor approves work.
The independently gated [draft proposal history](PROPOSALS.md) lets the operator
prepare bounded immutable scope and price versions; it does not dispatch an offer,
obtain acceptance or authorize work. Independently default-off exact client
acceptance records an audited
version/content-bound receipt after explicit review; it never approves payments or
worker execution. See [the consent boundary](PROPOSALS.md#exact-client-review-and-acceptance).

Private external invoice records and bank-credit evidence are retired by ADR 0030
(#117, #120): [portal billing](BILLING.md) issues Numina invoices and collects
cards through Stripe instead. Their historical tables remain, unwritten, as work
approval evidence until #268 binds approvals to an order's funding record.

The separately default-off [work-approval review](WORK-APPROVALS.md) persists
an operator decision against exact agreement, invoice, funding and membership
evidence for 168 elapsed hours. It retains terminal history and a confined current
selection; retries cannot renew, restore or resurrect authority. Native EN/DA
operator forms show the exact agreement and selected invoice, complete credit
revision history, current approval status and bounded terminal history. Approval
and revocation require separate explicit submissions with stale-form comparisons;
GET and HEAD never record a decision. The independent gate has its own production
setting, off unless set. No worker or API/MCP endpoint is added, and client work is not
activated.

Schemas v1 (identity), v2 (sessions), v3 (contacts), v4 (requests), v5 (triage index),
v6 (draft proposals), v7 (explicit sharing), v8 (contact confirmation), v9 (exact consent)
v10 (external invoice records), v11 (bank-credit evidence), v12 (explicit invoice tax components)
v13 (durable membership incarnations), v14 (expiring work-approval evidence),
v15 (the case-by-case other-request category), v16 (orders and Numina charges), v17 (card
Checkouts and Stripe events), v18 (order ends and charge reversals), v19 (work approval bound
to the order's funding), v20 (an order end chosen by its client), v21 (order withdrawals),
v22 (early start, completion and withdrawal settlement) and v23 (the portal's emails)
are embedded and transactionally serialized with a contiguous version/checksum
ledger. The tax-component migration preserves the original v1–v11 bytes and old
receipts, while refusing incomplete new invoice rows.
Membership transitions are recorded atomically by database triggers, including
direct writes, value restoration and deletion. A new enrollment receives a new
incarnation even when its current values match an earlier membership. The
retained baseline describes only the state observed at migration, not earlier
history or a human actor. Runtime access to the transition ledger is read-only;
see [ADR 0018](../docs/adr/0018-durable-membership-incarnations.md). No approval,
consent renewal rule or work execution is implied by a membership incarnation.
Unknown, missing-prefix or changed versions fail instead of deleting records. Before
deployment, use a separate migration role and give the runtime only the explicit
table DML it needs, not ownership/DDL, superuser or BYPASSRLS. This library does
not implement database RLS. Contact handlers scope their actual queries in addition
to checking current membership; later handlers must preserve the same boundary.

## Build and run the combined package

From a clean repository root, with Git, Bash, Node 24/npm 11, exact Go 1.27.5 and a fresh
`runtime-dist` output directory:

```sh
npm ci
bash scripts/package-runtime.sh --release
node scripts/runtime-smoke.test.mjs runtime-dist
set -- runtime-dist/package.*/
if [ "$#" -ne 1 ] || [ ! -d "$1" ]; then
  printf '%s\n' 'Expected exactly one generated runtime package.' >&2
  exit 1
fi
PACKAGE_DIR="${1%/}"
(
  cd "$PACKAGE_DIR" || exit 1
  ./business-site --version
  ./business-site --listen 127.0.0.1:8080
)
```

The version command prints the source/public-digest receipt. Visit
`http://127.0.0.1:8080/` for the public snapshot; stop the local server with Ctrl+C.
The subshell leaves your original shell at the repository root.

The readiness line retains its `runtime ready;` prefix and reports the bound
listener as `listen=<address>`. HTTP acceptance starts before this single
announcement, so a slow readiness-output consumer does not block public requests.
For disposable process tests, use
`--listen 127.0.0.1:0` and read that actual endpoint instead of releasing a reserved
port before startup. This endpoint is operational readiness, not a portal or
production-deployment receipt. The compiled staging fixture bounds startup at
45 seconds, accepts only a numeric loopback address with a nonzero port, and
reports closed diagnostic categories rather than child output. Its private
512-byte error capture is concurrency-safe; unknown or oversized output never
appears in test diagnostics. One reaper owns child shutdown, including refusals
that happen before readiness.

Use a fresh output directory for smoke tests. `--release` requires clean source;
`--development` permits a labelled local build. Each directory contains the actual
Go executable, its digest-bound public snapshot, upstream Go notices and a build
receipt. An ordinary unconfigured `go build` cannot start a distributable server.
No package receipt proves deployment. CI builds and exercises the actual package
unconditionally alongside the existing identity checks. It also extracts and runs
`runtime-dist/business-site-runtime.tar.gz`, then uploads that permission-preserving
archive as the review artifact, not a production backend. After downloading the
artifact, extract the tar archive before running the executable; no manual `chmod`
is required.

Packaging copies the selected Go distribution's license and patent notice. Official
distributions keep both under `GOROOT`; Homebrew keeps `LICENSE` at the same-version
formula prefix and `PATENTS` under `libexec`. The resolver checks the compiler against
the distribution's `VERSION` and confines that fallback to its matching formula, not
another installed Go. Missing or empty notices still stop packaging. Run
`bash scripts/package-go-notices.test.sh` for the supported layouts and refusal controls.

With no `PORTAL_*` dependencies, startup serves public pages without broker/store
connections and reserves private routes as non-cacheable 404s. For later private
wiring, supply **all** `PORTAL_DATABASE_URL` (verified TLS, no insecure fallback),
`PORTAL_OIDC_ISSUER`, `PORTAL_OIDC_CLIENT_ID`, fixed HTTPS `PORTAL_CALLBACK_URL`
(`https://<portal host>/callback` with `--portal-host`, otherwise ending `/portal/callback`;
startup refuses any other pairing), and exactly one absolute `PORTAL_CLIENT_SECRET_FILE` or
`PORTAL_CLIENT_SECRET_PROJECTION_FILE`. The ordinary file input requires owner-only
permissions. The explicit projection input supports a non-root Unix process and
a root/current-user-owned regular file with read access for its primary group only;
writable groups, other-user access, execution/special bits and escaping links are
refused. Both readers bound the same-descriptor read to 16 KiB, remove only one
terminal LF/CRLF, and create no scratch copy. Mixed inputs fail before connections.
For the restricted image, project mode `0440` with group 65532 and searchable
directories. Configuration is snapshotted at startup; restart to rotate it.
Store the secret privately; never put it in arguments,
public assets, build receipts or logs. Partial/unsafe configuration fails generically.
Where no environment is available, `--portal-settings-projection <absolute-file>`
supplies these settings (with the projected secret input) and the production
identity profile from one confined `KEY=value` file instead; see
[the deploy package](../deploy/README.md#portal-settings-and-invitations). A file
without keys keeps the portal off, and none of these variables may also be inherited.
The exclusive `--portal-invite` mode uses the same file to create one invitation;
see [CUSTOMER-IDENTITY.md](CUSTOMER-IDENTITY.md#invite-a-customer).
The Unix service runtime requires an already migrated least-privilege store. Its
configured database login must match both the session and effective role before
the existing permission check and broker discovery; switching a broader login
into a restricted role is refused. It fixes its SQL schema, caps its pool/timeouts
and performs no DDL. Dependency configuration alone does not
turn on the OpenFeature gate; real federation/ingress/activation remain parent work.
This sign-in transport does not change the separate migration credential reader.
`/healthz` is public-runtime liveness only. On SIGTERM the site keeps
answering for five seconds, because visits can still be sent to a version that is
being replaced. It then drains open requests for up to ten seconds;
request/header/idle limits are explicit. Serve behind an eventual verified
TLS gateway before any production identity activation. No forwarded-header trust
or plain-HTTP cookie exception is added.

See [the package decision](../docs/adr/0004-combined-runtime-package.md).

### Separate schema migration job

The same verified executable offers an explicit one-shot `--migrate` mode. It
uses a private verified-TLS connection file and a separate, constrained migration
role; ordinary web startup never reads that file or performs DDL. The job has
bounded connection, statement, lock and overall deadlines, prints a generic
completion or failure, and exits without opening HTTP or contacting the broker.
See [the migration procedure](MIGRATIONS.md) for prerequisites, invocation,
permissions and failure handling. No migration enables a portal operation or
establishes a production deployment.

### Retention purge job

The privacy notice keeps a former client's portal records for 3 years after their last
portal membership ended (#614). The same executable's exclusive one-shot
`--retention-purge --migration-database-file <file>` mode deletes them; a Kubernetes job
passes `--migration-database-projection <file>` instead, as for the migration (MIGRATIONS.md).
It runs as the migration role, and checks first
that the role owns the complete schema. A client is due when all their memberships were client
memberships, none is still active, no invitation is pending, and the last membership change lies
more than `identity.RetentionYears` (3) years back; a member's move to another client counts as a
change. No order may still bill: monthly billing must have ended or been withdrawn, and a card
subscription needs Stripe's confirmed end, so the purge never strands a subscription the portal
could no longer stop. Each client goes in one transaction that locks invitations and memberships and checks the
client again, so a redemption during the purge keeps the client. It deletes billing, email, work,
proposals, requests, contacts, invitations and memberships, and the whole history of each of
the client's memberships, one chain of events from its creation across renames and moves, whose
last change is also 3 years old. A chain stays while it names another client that still has
records (so that client can still be found) or while a remaining work approval cites it.

The same job deletes a person's queued review invitation and their choice not to get one on the
last day of their sign-in, by the rule behind the operator's list of sign-ins to delete
(CUSTOMER-IDENTITY.md). It doesn't wait until somebody deletes the sign-in by hand. Both stay for
a member, a suspended customer, somebody with an open invitation and everybody who was also
staff. Nobody who has left is sent a review invitation, whatever these entries say.

The same job deletes a report of illegal content, with its decisions and message records,
`identity.HostingReportRetentionYears` (1) year after its case closed, so that a complaint about
the decision can be answered until then. A case is closed once its newest decision is recorded,
the reporter who left an email address has been sent it, and a restricted customer has been sent
the statement of reasons. The last of these starts the year, and a newer decision starts it again.
A report without a decision, or whose decision email or statement is unsent, blocked or
unconfirmed, still needs somebody and is never deleted, however old it is. When such an email
fails, the operator can record on the case that the person was told in another way, with the day
and a short note. That counts as sent, and the year starts at the end of that day.
The operator records a complaint on the case too. The report then stays, however old it is, until
a new decision has been recorded and its messages have been sent. Neither record can be edited, and
both belong to one decision: a new decision starts without them.
The audit log keeps the report's reference, never its text, for its own period.

The job prints only how many former clients lost records and how many closed content reports went.
Each of the two deletions runs even when the other fails. Any failure fails the job.

Invoices and other accounting records live in Numina and Stripe for 5 years, and backups age
out after 30 days. A daily CronJob in the package (`deploy/`) is to run it beside the portal
migration Job, on the same image and migration credential, with `concurrencyPolicy: Forbid`.

Closed workspaces shows the end of that retention period. A signed-in human operator
can confirm early deletion for test cleanup or an approved customer request. The action
removes workspace, contact, invitation, request and unaccepted proposal records once
access has ended. Workspaces with protected financial, agreement, work or booking
records remain subject to scheduled retention. Sign-in account closure history and the
operator audit trail follow their own deadlines.

### Weekly business numbers

The weekly business review needs to know where customers drop out (#1835). The exclusive
one-shot `--weekly-numbers` mode takes the same connection options as the retention purge and
prints totals for the last seven full days in Denmark and the seven before them: the name, the
last week, the week before. `requests-waiting` and `offers-waiting` are snapshots at each
week's end, not new cases during that week. They count requests waiting two Monday–Friday
working days for an offer and shared offers waiting seven days for an answer. These totals
do not send any reminders. A daily CronJob (`deploy/prod/cronjob-weekly-numbers.yaml`) leaves
them in the finished pod's status instead of its log. Agents in the cluster read them there,
without a sign-in or access to the database:

```sh
kubectl -n business-site get pods -l app.kubernetes.io/component=weekly-numbers \
  -o jsonpath='{range .items[*]}{.status.containerStatuses[0].state.terminated.message}{"\n"}{end}'
```

- **What is counted.** Our own workspace and its test payments are left out. `requests` leaves out
  the projects an operator started for a customer. `pace-requests` are
  wishes for a project that already exists. An offer shared again after a change counts again.
  An order is delivered when its full delivery is verified or its work is marked finished,
  whichever comes first.
- **What we don't build yet.** `asked-phone-app`, `asked-desktop`, `asked-shop` and `asked-other` count the
  requests an operator marked with that kind, in the week they came. Questions by email or the contact
  form count in the week the operator added them on the request list (#1916).
- **Hosting and Pace.** `running` is the number at the end of the week. An ending counts on the
  day it was decided, although the customer pays to the end of the month. Something that starts
  and stops within the same week appears in neither `started` nor `ended`.
- **Money.** Amounts are in DKK with VAT. `paid-dkk` has card payments and paid invoices. The
  portal can't see money sent back by bank transfer, so only card refunds are counted.
- **What can't be read** says `unknown`, never 0, and the job ends as failed after the rest.

The totals can describe a single customer while there are few. Don't publish them.

### Old enquiries

The privacy notice says that an enquiry without an agreement is deleted six months after the last
contact (#1804). The exclusive one-shot `--old-enquiries` mode counts them, so that the maintainer
knows when to look. It takes the same connection options as the weekly numbers and
`--mailbox-projection` with the mailbox sign-in. It prints two numbers and the dates of the last contact:

```text
old-enquiries/v1 checked=2027-07-15
old 1
unsure 1
old-last-contact 2027-01-15
unsure-last-contact 2026-11-15
```

- **`old`** began with one of the website's email drafts, and nobody has written for six months. Contact
  with the same person in another conversation counts too.
- **`unsure`** is just as old, but can also be something else: another subject, someone who signed in to
  the portal without ordering, or a conversation moved to a folder of its own.
- **Not counted:** customers with an accepted offer or an order, newsletters and automatic mail without
  an answer from us, and everything in the bin or among the spam.
- **It only reads,** and only folders and message headers. No name, address, subject or text is shown or logged.
- **A failure** says `unknown`, never 0, and the command fails. A mailbox that changes while it is read is
  read again, up to three times.

The sign-in is one JSON object with the keys `origin` (such as `https://mail.example.com`), `address`,
`username` and `password`. It needs read access to mail and nothing else. No job runs this yet: it waits
for that access.

### Separate native identity preparation job

The verified application executable accepts the exclusive `--identity-materialize`
mode to prepare private native ZITADEL init/setup/serve files. See
[CUSTOMER-IDENTITY.md](CUSTOMER-IDENTITY.md#private-native-phase-preparation) for the
exact four options, separate owner-file or atomic-projection inputs and private
output contract. No public artifact or extra compiler is needed by this job. It neither runs the native
service nor grants database, API-provisioning, deployment or portal access.
Ordinary startup remains unchanged; mixed web/migration options fail.

### Bounded identity staging

With the complete private identity configuration above, an authorized disposable
staging process may additionally supply `PORTAL_IDENTITY_FLAG` in the maintained
OpenFeature from-env provider's JSON format and `PORTAL_IDENTITY_LEASE_UNTIL`
as an RFC3339 timestamp in the future, at most ten minutes away. Both belong to
the operator's private process configuration, never public assets, images,
receipts or logs. No provider service, direct Google/Microsoft SDK or paid
enrollment is introduced. This does not authorize using real customer data.

The provider evaluates only `portal-identity`. Missing, false, malformed,
wrong-type or oversized values deny; unhealthy SDK state, process cancellation,
shutdown and lease expiry also deny, including existing sessions. The
`portal-requests`, `portal-triage` and `portal-proposals` decisions remain
separate and closed in this composition. A valid identity lease cannot submit a
request, approve an offer, confirm funds or execute work.

Configuration is owned by one process. Changing an external environment file
does **not** change that process: stop and restart it to rotate or revoke the
configuration. The lease cannot be extended in place. Expiry closes private
access while the verified public pages continue serving. Incomplete or unsafe
private dependencies and missing or invalid leases fail generically before a
listener opens. Invalid flag values deny private access during evaluation while
the public pages remain available.

The required Go suite runs the compiled command against a disposable restricted
database and synthetic TLS broker, covering actual on/off/error HTTP routes and
expiry. Separate real TLS-browser/session controls use the same maintained
provider and verify invitation redemption, current membership and revocation.
These are synthetic staging proofs, not live Dex/Google/Microsoft registration,
production ingress, customer isolation or a legal-compliance verdict. Keep
monorepo#3936/#3939, website #19 and portal #21 open for their remaining release
proofs. See [the staging decision](../docs/adr/0009-bounded-identity-staging.md).

### Explicit production identity profile

Long-lived invited access uses a separate operator selection:
`PORTAL_IDENTITY_PROFILE=production`, the existing maintained-provider JSON in
`PORTAL_IDENTITY_FLAG`, and no `PORTAL_IDENTITY_LEASE_UNTIL`. A typed false flag
is valid closed configuration. Missing, malformed, wrong-type or conflicting
production inputs fail with generic diagnostics before an HTTP listener opens.
Leaving the profile and activation values absent retains ordinary disabled startup.
The staging selection remains unchanged and cannot exceed ten minutes.

The selected provider inherits process cancellation and SDK shutdown instead of
borrowing a staging timer. Identity alone enables no other capability. Each optional
production setting below uses the same maintained-provider JSON as the identity flag:

| OpenFeature capability        | Production setting                 |
|-------------------------------|------------------------------------|
| `portal-contact-verification` | `PORTAL_CONTACT_VERIFICATION_FLAG` |
| `portal-support`              | `PORTAL_SUPPORT_FLAG`              |
| `portal-hosting-notices`      | `PORTAL_HOSTING_NOTICES_FLAG`      |
| `portal-requests`             | `PORTAL_REQUESTS_FLAG`             |
| `portal-request-cancellation` | `PORTAL_REQUEST_CANCELLATION_FLAG` |
| `portal-triage`               | `PORTAL_TRIAGE_FLAG`               |
| `portal-proposals`            | `PORTAL_PROPOSALS_FLAG`            |
| `portal-proposal-sharing`     | `PORTAL_PROPOSAL_SHARING_FLAG`     |
| `portal-proposal-acceptance`  | `PORTAL_PROPOSAL_ACCEPTANCE_FLAG`  |
| `portal-delivery-window`      | `PORTAL_DELIVERY_WINDOW_FLAG`      |
| `portal-update-terms`         | `PORTAL_UPDATE_TERMS_FLAG`         |
| `portal-invoice-billing`      | `PORTAL_INVOICE_BILLING_FLAG`      |
| `portal-card-billing`         | `PORTAL_CARD_BILLING_FLAG`         |
| `portal-eu-sales`             | `PORTAL_EU_SALES_FLAG`             |
| `portal-pace-purchases`       | `PORTAL_PACE_PURCHASES_FLAG`       |
| `portal-order-intake-paused`  | `PORTAL_ORDER_INTAKE_PAUSED_FLAG`  |
| `portal-work-approvals`       | `PORTAL_WORK_APPROVALS_FLAG`       |
| `portal-work-eligibility`     | `PORTAL_WORK_ELIGIBILITY_FLAG`     |
| `portal-hosting-periods`      | `PORTAL_HOSTING_PERIODS_FLAG`      |
| `portal-included-tasks`       | `PORTAL_INCLUDED_TASKS_FLAG`       |
| `portal-work-delivery`        | `PORTAL_WORK_DELIVERY_FLAG`        |
| `portal-work-questions`       | `PORTAL_WORK_QUESTIONS_FLAG`       |
| `portal-work-queue`           | `PORTAL_WORK_QUEUE_FLAG`           |
| `portal-agent-activity`       | `PORTAL_AGENT_ACTIVITY_FLAG`       |
| `portal-pace-work`            | `PORTAL_PACE_WORK_FLAG`            |
| `portal-pace-unattended`      | `PORTAL_PACE_UNATTENDED_FLAG`      |

### Agent activity

The optional `portal-agent-activity` switch is off by default. It changes no
worker permission. With the queue open, the configured maintainer sees questions
on the existing Overview, above the work in progress. One question has one
action. Delivery checks and customer questions keep their own forms. A stop
uses its existing event number and decision form. Use the private note to say what you need in the maintainer's
language. Write a question, a short reason, then a space, a vertical bar and a
space before your recommendation. For example, `Use the shop number? The other
number is private. | Use the shop number.` Keep this on one line. An older note
without a recommendation asks for review. Only the maintainer's explicit reply
to a refusal is shown to the customer.

Timeline reads recorded work, including changes under the original project.
The delay indicator uses the existing seven day queue threshold. The live link
opens a verified delivery when the delivery switch is open. Otherwise it uses
the existing website reader when available. The [mail schedule](BILLING.md)
uses Copenhagen time. Pauses cover a project, its customer or all work. Lift
each applicable pause separately. Closing either switch prevents new pauses.
The maintainer can still see and lift existing pauses on a project. A pause
for all customers can also be lifted on Overview without a project. The customer
and the read-only support view see the same hold. Continuing does not restore
a lease. Activity counts projects with agent work. Customer and maintainer
entries stay on Timeline without resetting the date of the last agent action.
A worker must renew its lease before each effect as in
[ADR 0032](../docs/adr/0032-client-work-queue.md).

### Other production capabilities

A typed true `PORTAL_ORDER_INTAKE_PAUSED_FLAG` pauses new orders. Use the same
confined JSON settings projection as the other production flags. Keep the existing
invoice and card flags at their approved values so customers can still view and
withdraw existing orders and those orders can continue through billing. After the
rollout, check that all portal replicas are ready and verify the order pause in a
test customer workspace. A typed false or absent pause setting allows new orders
when their existing gates permit them.

An absent or typed false setting keeps its capability off, even when another is on.
A true delivery-window setting requires a per-quote delivery window before
sharing, accepting or ordering paid software. An existing order can still be downloaded
or retried. Enable it as part of the checkout rollout after the delivery wording
is approved and outstanding quotes have been reissued.

The update-terms setting requires update coverage before sharing, accepting or
ordering a paid standalone software quote. A customer acknowledges statutory-only
coverage at checkout. Keep the setting off until the wording is approved and
outstanding quotes have been reissued. Existing order confirmations remain readable.
The hosting-notices setting opens the public form for illegal content on a hosted site,
its emails and the operator’s case list. Keep it off until the terms text is approved and
these reports have a stated retention period: the purge deletes only problem reports.
A supplied malformed, wrong-type or oversized setting refuses production startup.
The existing confined settings projection accepts these same named inputs and
refuses mixing them with inherited values. Staging still maps identity only, and the
preview only its own capabilities. Worker execution and unrecognized flags have no
production mapping. `portal-work-queue` admits the base worker calls of the client-work queue
([ADR 0032](../docs/adr/0032-client-work-queue.md)). A project is
served only while its own gates are open too, up to `portal-work-eligibility`, and an
included fix only while `portal-included-tasks` and `portal-hosting-periods` are. A Pace
feature is served only while `portal-pace-work`, `portal-pace-unattended` and the
proposal gates are open, and only after the operator released it. A gate that
cannot be read is closed.
Current issuer/subject invitations and membership still authorize every private session;
the profile grants no role, agreement, payment evidence or work authority.
Before listening, the real command still verifies its restricted database login
and configured TLS broker. Complete dependency configuration alone enables nothing.
Every operation retains its existing prerequisite gates. Actual customer intake and
payment activation remain a separate reviewed deployment after the applicable #21
legal, provider and deployed-user-path checks; this configuration adds none of them.

Configuration belongs to the operator's private process environment. Changing an
external environment file does not change a running process. Disable the flag
and restart through the reviewed deployment path to close identity access; remove
the profile and activation values to return to ordinary disabled startup. Do not
extend a staging lease to create production access.

The required suite exercises the compiled command's ordinary, staging, enabled,
disabled, invalid and conflicting profiles, plus real synthetic TLS/SQL invitation,
cookie-session, membership-revocation and cancellation checks. These are source
acceptance fixtures, not deployed Dex/ZITADEL, mail/MFA or visual-browser proof.
Source checks do not establish deployed acceptance: #305 retains runtime delivery,
[Issue #302](https://github.com/devantler-tech/business-site/issues/302) owns live
identity acceptance and #21 owns later intake/payment activation.

### Company workspace and customer support

**Open company workspace** opens the real Devantler Tech workspace for an active
operator using their own identity. The workspace uses the customer portal and stays
available when checkout is paused. Company requests reach the operator inbox.

**Start project** on a customer workspace creates a project there, so the operator can send an
offer without waiting for a request. The customer sees that Devantler Tech created it, and then
edits, cancels, answers and orders it like a request of their own.

**View as customer** starts from a customer workspace. A human operator records the
client’s support request, then sees the workspace’s access status, contact setup and
recent request status in the customer layout. The view is read-only and audited.

### Isolated practice fixture

The test fixture exercises the same customer routes, templates and release gates
over a fictional store with its own database and web role.

- **Routes** are registered with an audience (`routes.go`). The view serves every
  customer route and no other.
- **Switches** are the portal's. A capability is on or off in both at once.
- **What leaves the portal** has a stand-in (`preview_outside.go`): an order is stored
  in the fictional database and confirmed to nobody, a payment link leads to the view's
  own page, a project's code is an example, and no worker, provider, mail or launch
  place is touched. The launch places that are left are read from the portal.
- **The frame** above the page is all that tells the view apart.

`TestOperatorCustomerViewIsTheCustomersPortal` and `TestOperatorCustomerViewWithRemainingSwitches`
each compare the customer portal and the operator's view with all switches on,
as in production and with none on. They discover the routes and switches from
the code and take alternate switches for the checks with one switch off at a time.
`TestCustomerViewDiffersOnlyWhereItSaysWhy` finds code that treats the view differently,
and `TestOperatorCustomerViewHasWhatThePortalHas` a new link that the view lacks. A new
customer action needs a step in the comparison's walk.

### Production public-content template

Use `bash scripts/package-runtime.sh --release --production-template --svelte` to build
`runtime-production-dist`. This explicit profile refreshes the complete public
portfolio into build-local scratch and includes EN/DA company information, but
**never embeds the registered address**. Missing or invalid ranking data fails;
ordinary default builds remain network-free. `--development` labels local source.

Before starting this variant, supply `--company-disclosure-file` with an absolute
path to a regular, owner-readable private projected file containing the approved
two-line address. The same-descriptor read is bounded and root-confined. Missing,
unsafe or malformed input fails before opening a listener. The default profile
does not accept or read this input. No actual address belongs in package source,
build environment, image layers, logs or receipts.

For a root-owned, group-readable atomic volume projection, use the separate
`--company-disclosure-projection <absolute-path>` instead. This mode requires a
non-root process and a regular file owned by root or the process user. Any group
read permission must match the process's primary group; group write, other-user
access, executable bits and special modes are refused. For the restricted image,
project mode `0440` with group 65532 and searchable directories; the leaf and
its symlink targets must stay within the supplied parent directory. Reads are
bounded to 16 KiB on the same descriptor and create no scratch file. The approved
two-line content is retained only in the immutable in-memory serving snapshot.
Mixed or duplicate input options and the ordinary default profile reject this mode.

This is permanent, explicit company-content configuration, not a portal release
flag or an identity/migration-secret transport. The original owner-only reader
remains unchanged for `--company-disclosure-file` and other private credentials.
Synthetic image tests cover projection ownership and permissions; actual
Kubernetes volume wiring/controller proof remains platform#4854. Restart to rotate
the snapshot rather than claiming live rereads of a rotated volume.

`--version` reports `PublicProfile` and the signed template's `PublicDigest`.
`--check-serving-public --public <packaged-public-directory>` with the same
projection validates the effective immutable serving snapshot and reports its
separate `EffectivePublicDigest`, never the address or filename. This is a
deployment configuration check, not provider/portal activation or compliance
certification. Restart deliberately to rotate the projected disclosure.

### Two hosts

`--public-host` and `--portal-host` let one runtime serve the public site and the portal on
their own hosts (`devantler.tech` and `portal.devantler.tech` in the package):

| Host                 | Portal                                                    | Public pages                |
|----------------------|-----------------------------------------------------------|-----------------------------|
| portal host          | served at the root; `/portal…` redirects 301 without it   | redirect to the public host |
| `www.` + public host | redirect to the public host                               | redirect to the public host |
| any other host       | `/portal…` redirects to the portal host without `/portal` | served                      |

On the portal host a path the public site serves (other than `/`) goes to the public host and
everything else goes to the portal, so a public page must never take a portal path such as
`/sign-in`, `/requests` or `/contact`. The Stripe webhook is `/stripe/webhook`; a POST to an old
`/portal…` address is refused, not redirected, because Stripe does not follow redirects.

Redirects carry `Cache-Control: no-store`. The `www` redirect is 301, as it was on GitHub Pages;
the redirects between the public and portal hosts are 302. On a host that serves public pages, a
folder requested without its trailing slash (`/about`) redirects with 301 to `/about/`. A missing
page under `/da/` returns the built Danish 404 document when available. Other public misses use
`404.html`. Unsafe or encoded paths return a plain 404. Both host arguments are required together,
must be distinct lowercase DNS names, and are checked before a listener opens. The portal stays
behind its own default-off gates.

The same runtime/container smoke scripts support both profiles. Their production
controls use fictional private input outside the build context; image controls
exercise both an owner-only volume and a root-owned, matching-group atomic
projection in disposable, read-only volumes. CI preserves the
default checks, additionally tests and archives the production variant, and signs
that exact production-template image with source, digest and profile annotations.
See [the profile decision](../docs/adr/0008-production-public-content-profile.md).

## Restricted container distribution

After packaging clean source on Linux, return to the repository root with Docker
available. Build using **only the generated package directory as context**, not
this source checkout. Missing or multiple packages stop rather than choosing one
arbitrarily:

```sh
set -- runtime-dist/package.*/
if [ "$#" -ne 1 ] || [ ! -d "$1" ]; then
  printf '%s\n' 'Expected exactly one generated runtime package.' >&2
  exit 1
fi
PACKAGE_DIR="${1%/}"
docker build --file Dockerfile --label "org.opencontainers.image.source=https://github.com/devantler-tech/business-site" --label "org.opencontainers.image.revision=$(git rev-parse HEAD)" --tag business-site:test "$PACKAGE_DIR"
node scripts/container-smoke.test.mjs business-site:test runtime-dist
```

The digest-pinned, officially signed distroless base supplies CA roots and its
upstream notices; the application adds its linked Go notices. It has no shell,
compiler, test fixtures or source checkout. User/group 65532 serves port 8080;
run with a read-only root, all capabilities dropped and no new privileges.
Use HTTP GET `/healthz` for liveness/readiness (it proves the public runtime only).
The actual-image tests retain EN/DA GET/HEAD bytes, closed private/traversal paths,
network-disconnected startup, tamper rejection and bounded SIGTERM shutdown.

CI runs its image publisher only on main pushes after all required checks
and actual-image tests succeed, without a privileged cross-run trigger or rebuild.
Its 90-day `business-site-container-publication` artifact
contains `receipt.json`, the runtime receipt, verified signature and signed SLSA
v0.2 provenance. Consume `receipt.image` (the **full registry digest**) rather
than a tag. Verify its exact signer identity and GitHub issuer using Cosign, plus
the source/public-digest annotations and attestation source/subject binding.
The expected caller identity is
`https://github.com/devantler-tech/business-site/.github/workflows/ci.yaml@refs/heads/main`.
Run the same container smoke test against that digest and its matching CI runtime
archive. Registry push, signing and post-publication testing must all succeed;
a staging tag alone is not release proof.

If publication fails, keep the platform on its current release and diagnose the specific run; do
not deploy its unverified staging tag or rebuild an artifact under an old receipt.
A CI rerun on the same main source can retry distribution of its newly tested
artifact through the same gates. Roll back a future deployment only to an earlier
verified immutable digest, never by rewriting a receipt or moving a trusted tag.
No cluster, domain, identity or payment setting is changed by this publisher.
See [the distribution decision](../docs/adr/0005-signed-runtime-container.md).

## Actual database tests

Use Go 1.27.5, the `psql` client and a **fresh disposable** PostgreSQL 17 service matching
the [CI fixture](../.github/workflows/ci.yaml): its synthetic owner is `portal_fixture_owner`
with the test-only password `fixture-only`, allowed to create the fixture roles and databases.
The constructor test uses that exact owner too; an arbitrary privileged account is insufficient.
Never use a production service or an existing database containing real data.
Native fixtures need UTF8 encoding, matching CI; a C-locale `initdb` without
`--encoding=UTF8` creates SQL_ASCII instead and cannot validate Danish input.

The examples assume your owned disposable service is at `localhost:5432`. Confirm the port
belongs to that fixture, not another service. Tests accept only `localhost:5432`,
`127.0.0.1:5432` or `127.0.0.1:55444`; for the last option, change all three fixture URLs below
to that exact host and port. Do not relax the test's endpoint guard. From the repository root:

```sh
cd server
export FIXTURE_OWNER_URL='postgres://portal_fixture_owner:fixture-only@localhost:5432/postgres?sslmode=disable'
psql "$FIXTURE_OWNER_URL" -v ON_ERROR_STOP=1 -f testdata/provision.sql
export PORTAL_TEST_MIGRATION_DATABASE_URL='postgres://portal_migrator:fixture-only@localhost:5432/portal_identity_test?sslmode=disable'
export PORTAL_TEST_DATABASE_URL='postgres://portal_runtime:fixture-only@localhost:5432/portal_identity_test?sslmode=disable'
GOTOOLCHAIN=local go mod verify
GOTOOLCHAIN=local go vet ./...
bash ../scripts/check-portal-quality.sh
GOTOOLCHAIN=local go test -race ./... -list '^(Test|Example|Fuzz)' -count=1 -timeout=90s -json > test-inventory.jsonl
# Use bash with pipefail so tee cannot hide a failing Go process.
set -o pipefail
core_exclusions='^Test(Browser|Broker|Hosting|Machine|Maintenance|Member(IdentityLock|ship)|ProviderVerification|(Production|Staging)ProviderBrowser|SessionMigration|Status|Agent|News|Nobody|Only|Sign|Workspace(Picker|Switch)|Work(Approval|Review|Eligibility|Funding|Lease|QueueRevision)|Operator|Contact|(Actual)?Migration|Service|HostedWebsite|Private|Proposal|Sharing|Website|Consent|Acceptance|Invoice|Credit|Retention|RestoredCustomerRemoval'
core_exclusions+='|Addon|Appointment|Card|Checkout|ClientOrder|Customer|Company|InternalOrder|Practice|Preview|Portal|RootPortal|WorkspaceInvitation|ReturningCustomerReceivesWorkspaceInvitation|ReviewDispatch|VerifiedProjectHandoff'
core_exclusions+='|EarlyStart|Introduction|MonthlyBilling|Order|Paid|Request|Subscription|ProjectRequest|NewOrder|HostedOrder|SoftwareOrder|StandaloneOrder|StandaloneSoftware|LaunchStandaloneSoftware|MissingDeliveryWindow|HostedPaceChange|Pace|An?[A-Z]|The[A-Z]|Code|Offer|Progress'
core_exclusions+='|StoppedProject|DeliveredProject|ProjectThatNeedsTheCustomer|ProjectFeedback|Workspace(StaysOpen|DeletionWaits)|CompletedProject|CompletingTheProject|ConfirmedHandoff|UncertainProjectEmail'
core_exclusions+='|Withdrawal|WithdrawnOrder|Withdrawing|RefundingWithdrawnPace|StripeEnd|Ending|EndForm|Earlier(Hosting|Order)End|OpeningHoursEndWithTheHosting|OtherLanguagesPutEveryPost)'
GOTOOLCHAIN=local go test -race -coverprofile=coverage-core.out -p=1 ./... -count=1 -timeout=90s -json -skip "$core_exclusions" \
  | tee test-core.jsonl
commerce_tests='^Test(Addon|ClientOrder|EarlyStart|Order|NewOrder|HostedOrder|SoftwareOrder|StandaloneOrder|StandaloneSoftware|LaunchStandaloneSoftware|MissingDeliveryWindow|HostedPaceChange|Pace)'
GOTOOLCHAIN=local go test -race -coverprofile=coverage-commerce.out -p=1 ./... -count=1 -timeout=90s -json -run "$commerce_tests" | tee test-commerce.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-payments.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Card|Checkout|MonthlyBilling|Paid|Subscription)' -skip '^TestCardPace' | tee test-payments.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-projects.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(The[A-Z]|Code|Offer|Progress)' | tee test-projects.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-statements.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestAn?[A-Z]' | tee test-statements.jsonl
requests_appointments_tests='^Test(Appointment|CustomerAppointment|CustomerBooksAnAvailableIntroduction|CustomerRequest|Introduction|Request|ProjectRequest|Service)'
GOTOOLCHAIN=local go test -race -coverprofile=coverage-requests-appointments.out -p=1 ./... -count=1 -timeout=90s -json -run "$requests_appointments_tests" | tee test-requests-appointments.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-work.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestWork(Approval|Eligibility|Funding|QueueRevision)' | tee test-work.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-work-reviews.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestWorkReview' | tee test-work-reviews.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-leases.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestWorkLease' -skip '^TestWorkLease(Calls|Claim|Delivery|Storage)' | tee test-leases.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-lease-claims.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestWorkLease(Calls|Claim|Delivery|Storage)' | tee test-lease-claims.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-private.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(HostedWebsite|Private|Sharing|Website)' | tee test-private.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-agreements.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Proposal|Consent|Acceptance|Invoice|Credit)' | tee test-agreements.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-retention.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Retention|RestoredCustomerRemoval|CardPace)' | tee test-retention.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-operator.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestOperator' -skip '^TestOperator(CustomerView|Acceptance|Detail|Inbox|Portal|Sees)' | tee test-operator.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-operator-inbox.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestOperator(Acceptance|Detail|Inbox|Portal|Sees)' | tee test-operator-inbox.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-contact-migration.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Contact|(Actual)?Migration)' | tee test-contact-migration.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-preview.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestOperatorCustomerView' -skip '^TestOperatorCustomerView(WithRemainingSwitches|KeepsOrdersAndIdentityInSeparateStores)$' | tee test-preview.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-preview-switches.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestOperatorCustomerView(WithRemainingSwitches|KeepsOrdersAndIdentityInSeparateStores)$' | tee test-preview-switches.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-journeys.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Customer|Company|InternalOrder|Practice|Preview|Portal|RootPortal|WorkspaceInvitation|ReturningCustomerReceivesWorkspaceInvitation|ReviewDispatch|VerifiedProjectHandoff)' -skip '^TestCustomer(Appointment|BooksAnAvailableIntroduction|Request)' | tee test-journeys.jsonl
GOTOOLCHAIN=local go test -race -coverprofile=coverage-broker.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Browser|Broker|Machine|Maintenance|Member(IdentityLock|ship)|ProviderVerification|(Production|Staging)ProviderBrowser|SessionMigration|Status|Agent|Only|Sign|Workspace(Picker|Switch))' | tee test-broker.jsonl
project_lifecycle_tests='^Test(Hosting|News|Nobody|StoppedProject|DeliveredProject|ProjectThatNeedsTheCustomer|ProjectFeedback|Workspace(StaysOpen|DeletionWaits)|CompletedProject|CompletingTheProject|ConfirmedHandoff|UncertainProjectEmail'
project_lifecycle_tests+='|Withdrawal|WithdrawnOrder|Withdrawing|RefundingWithdrawnPace|StripeEnd|Ending|EndForm|Earlier(Hosting|Order)End|OpeningHoursEndWithTheHosting|OtherLanguagesPutEveryPost)'
GOTOOLCHAIN=local go test -race -coverprofile=coverage-project-lifecycle.out -p=1 ./... -count=1 -timeout=90s -json -run "$project_lifecycle_tests" | tee test-project-lifecycle.jsonl
node ../scripts/identity-cohorts.mjs
GOTOOLCHAIN=local go test -race -tags=contacttrialintegration ./internal/identity -run '^TestContactTrialHost' -count=1 -timeout=90s
GOTOOLCHAIN=local go run golang.org/x/vuln/cmd/govulncheck@v1.8.0 ./...
```

The Go database tests and explicit trial-host integration do not require Node;
the complete ordinary-suite evidence check uses the repository's Node 24 line.
The ordinary suite runs twenty-one complementary module-wide cohorts covering core,
orders and Pace, payments, offers with project progress and code, tests named "A …", requests and appointments, work, work reviews, work leases, lease claims, private access with customer websites, agreements and billing evidence, privacy retention,
operator, operator requests and offers, contact and migration, preview, preview switches, journeys, the identity broker and the project lifecycle.
The compiled inventory includes examples and fuzz seeds and requires every test to
pass exactly once. Each cohort retains its own atomic coverage profile.
It runs packages one at a time with the same 90-second deadline per package.
Only the inventory command compiles packages in parallel: it lists the tests without running them.

In CI, the identity job verifies core runtime behavior. The flows job uses six
independent runners with separate disposable databases and ten-minute budgets.
Each group runs in its own process.

On pull requests, `portal-coverage` checks all groups against the compiled
inventory. It checks every profile against the blocks from a run with no tests
before adding the counts. The `go-coverage` artifact contains the complete Go
profile and function report. Re-run all jobs together so every group comes
from the same attempt.

- `flows` checks orders with Pace and both lease groups. `lease-claims` takes
  `TestWorkLease` names followed by `Calls`, `Claim`, `Delivery` or `Storage`.
  `leases` takes all other `TestWorkLease` names. Both tagged contact checks run here too.
- `billing` checks privacy retention with card changes to Pace, payments, the broker with sign-in and membership boundaries, contact and migration.
- `operator` checks operator flows, operator requests and offers, and tests named "A …".
- `preview` checks requests, services and appointments, the first half of the switches and all other operator preview tests, portal journeys, invitations and review delivery.
- `access` checks private access with customer websites, agreements with billing evidence, and the `preview-switches` group for the second half of the switches and store isolation.
- `orders` runs approvals, eligibility, funding and queue revisions in `work`
  and all `TestWorkReview` tests in `work-reviews`. It also checks offers with project progress and code (including tests named "The …"), and the project lifecycle covering delivery, order endings, hosting and news.

The identity, billing and orders job summaries show the identity package time
for core, broker and project lifecycle respectively against a 60-second target.
The cohort verifier checks each runner's results against the complete compiled inventory. Packaging and
both required checks depend on every runner succeeding.
The real-process integration is selected separately so it retains its complete
refusal/journey controls without charging startup to the ordinary package's
existing 90-second budget. Source CI requires both, with no conditional or error-tolerant
step. Separately, use Node 24 from the
repository root to run `node --test scripts/portal-request-limits.test.mjs` against
the actual served browser asset. The required source CI job explicitly sets up
Node 24 and runs every control unconditionally. Its runtime contract rejects
a missing, conditional or error-tolerant browser check. Moving these controls to
their own runtime does not make them optional.

CI gives quality observers and database tests independent ten-minute jobs.
The quality job owns the locked npm install, checker controls and cohort-verifier
self-tests. The database jobs use Go, Node's built-in modules and disposable PostgreSQL.
Each runner retains its compiled inventory and the evidence for its assigned
cohorts. Packaging has its own ten-minute budget and requires the quality and
database jobs to succeed.

The constructor test also creates and drops its own uniquely named fixture database,
uses verified TLS through a synthetic loopback database gateway and discovers a
synthetic TLS broker; complete dependencies must still leave every private route closed.
It does not migrate through the runtime role or activate real providers.

The optional complete Go quality launcher verifies Go 1.27.5 and golangci-lint 2.14.0
built with Go 1.27.5 before running the entire module. It fails if version/build
metadata is missing or differs, never installs tools, and preserves linter failures.
`--no-config` prevents ambient machine configuration from suppressing diagnostics.
The two zero-valued display limits show every diagnostic; they disable no rule.
Line-level deduplication is also disabled, so findings sharing a line remain visible.
No linter configuration or suppression is required. Fixture response, connection
and transaction cleanup failures fail their tests. Production read-only descriptor
cleanup and rollback after a completed transaction preserve the operation's verdict;
pgx discards failed rollback connections before releasing them to the pool.

These URLs are test-only examples, not production configuration. Tests require
the exact fixture database and role names; missing configuration fails. They
grant runtime table DML within the fixture, exercise the restricted role, and
clear the thirty-seven fixture identity/session/contact/request/proposal/visibility/consent/invoice/credit/membership-history/work-approval/order/billing/card/order-end/withdrawal/mail/launch/add-on/closure/add-on-end tables between tests. The migrator deletes rows in dependency order within the
same transaction as the grant reset, retaining real constraints and membership
recording without rebuilding table files on every fixture. Database fixtures stay
serial; this is not concurrent reset isolation. The reset control populates every
relation first and requires all thirty-seven to be empty afterward. Domain-only work
approval controls own their real database, TLS broker and feature provider but do
not start an unused application server or session manager; browser journeys retain
their separate complete HTTP fixtures. Never reuse a database
with real data. CI provisions its own immutable-image PostgreSQL service and
aggregates this unconditional job into `CI - Required Checks`.

After testing, stop and remove only the disposable service and data directory you created.
Keep shared services and databases untouched; do not turn this fixture into a permanent service.

The [private frontend comparison protocol](PRIVATE-FRONTEND-COMPARISON.md) defines
the opt-in, real Go contact-journey benchmark. It uses these same disposable
database and synthetic TLS broker fixtures, separately from the correctness suite.
Its raw measurements are a comparator, not evidence that a Svelte private renderer
or a production portal is ready.

The explicit [Go-only trial host](CONTACT-TRIAL-HOST.md) launches that maintained authority
as a separate developer-only process over a retained loopback TLS listener and a
restricted disposable database. Its closed seven-field setup admits only `go`
or `closed` mode, with no renderer executable or worker. Its process restart
controls do not activate a portal or collect comparative measurements.

[ADR 0017](../docs/adr/0017-retain-go-private-presentation.md) retains Go for
private portal presentation. It records why the Svelte candidate failed the
maintenance objective before comparative measurements were collected. The
[historical plan](../docs/adr/0014-private-contact-renderer-experiment.md) and
[comparator amendment](../docs/adr/0015-private-contact-comparator-amendment.md)
preserve the frozen comparison boundaries.

The Go HTTP journey and post-wait authority controls run independently of
the process host and ordinary package suite:

```sh
GOTOOLCHAIN=local go test -race -tags=contactintegration ./internal/identity \
  -run '^TestGoContact' -count=1 -timeout=90s
```

Run this from `server/` after provisioning both disposable fixture URLs. Source CI
requires it unconditionally, including exact decimal revisions, two independent
clients, an operator and durable session loss at real SDK waits. It needs no Node
artifact and grants no permission to activate the portal.

For manual visual checks, build tag `portalvisual` exposes a bounded ten-minute
loopback-only synthetic fixture. Run it separately from database tests: they share
and reset the disposable records. Its HTTP gateway maps fixture cookies and origin
to the actual TLS application and broker; it is presentation/interaction evidence,
not production TLS, cookie, federation or ingress evidence. Ordinary untagged tests
exercise the real HTTPS boundary directly. No browser security warning is bypassed.

Review locked dependencies and their upstream licenses before every update.
The current compiled-module inventory is in [DEPENDENCIES.md](DEPENDENCIES.md).
Dependency notices do not license this module's own source. Include
the required upstream license/notice texts when distributing a binary; the runtime
packager carries the actually linked Go graph and Go standard-library notices.
