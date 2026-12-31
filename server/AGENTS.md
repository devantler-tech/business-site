# Portal server maintenance

The parent repository's AGENTS.md and reviewed shared engineering contract apply.
This Go module is the unified product's **default-off browser identity boundary**,
not a deployed portal. It provides sign-in/callback/shell/logout and private contact
profile handlers, separately default-off free project-request intake and default-off
Numina invoice and Stripe card billing (`BILLING.md`). The separately configured operator
API accepts short-lived machine proofs with exact per-action grants alongside authenticated
human operators. Application configuration contains public machine policy, never a human
session or machine credential. Read `CUSTOMER-IDENTITY.md` for its closed grant catalogue,
audit-before-effects requirement and membership-incarnation-bound browser sessions.
Legacy unbound sessions must sign in again; deactivation never scans unrelated sessions.
Read `REQUESTS.md` for the request boundary. Read `WORK-APPROVALS.md` before changing internal work
decisions; its independently default-off operator review uses native forms, with
no client decision route, queue or execution adapter. Contact emails remain
self-declared unless the separately default-off broker confirmation in `CONTACTS.md`
succeeds; they are never identity or order authority. Never present synthetic broker
tests or the loopback visual gateway as Google/Microsoft login or production
ingress/cookie proof.

## Area rules

Each area keeps its rules in the `## Agent rules` section of its own document. Before you change an
area, read its whole document, starting with that section: other parts, such as a dated amendment
required for a changed baseline, bind the change too. This file does not repeat them.

| Area                                                                                          | Read before changing it                                        |
|-----------------------------------------------------------------------------------------------|----------------------------------------------------------------|
| Customer identity: `cmd/customer-identity-*`, sign-in, sessions, operators, `portal-identity` | [CUSTOMER-IDENTITY.md](CUSTOMER-IDENTITY.md#agent-rules)       |
| Contact confirmation, `portal-contact-verification`                                           | [CONTACTS.md](CONTACTS.md#agent-rules)                         |
| Project requests and operator triage, `portal-requests` and `portal-triage`                   | [REQUESTS.md](REQUESTS.md#agent-rules)                         |
| Connected customer repositories, `internal/repository`                                        | [REPOSITORIES.md](REPOSITORIES.md#agent-rules)                 |
| Draft proposals, sharing and client acceptance                                                | [PROPOSALS.md](PROPOSALS.md#agent-rules)                       |
| Work approvals, and the retired invoice and credit evidence                                   | [WORK-APPROVALS.md](WORK-APPROVALS.md#agent-rules)             |
| Orders, billing, card payments, withdrawal, order emails and the retention purge              | [BILLING.md](BILLING.md#agent-rules)                           |
| The private presentation maintenance inventory                                                | [CONTACT-MAINTENANCE.md](CONTACT-MAINTENANCE.md#agent-rules)   |
| `cmd/contact-trial-inputs`                                                                    | [CONTACT-TRIAL-INPUTS.md](CONTACT-TRIAL-INPUTS.md#agent-rules) |
| `cmd/contact-trial-host`                                                                      | [CONTACT-TRIAL-HOST.md](CONTACT-TRIAL-HOST.md#agent-rules)     |
| `cmd/contact-trial-report`                                                                    | [CONTACT-TRIAL-REPORT.md](CONTACT-TRIAL-REPORT.md#agent-rules) |
| Linters, scanners and the full quality check                                                  | [QUALITY.md](QUALITY.md)                                       |

Every area shares these rules:

- Each portal capability has its own false-default flag, checked on every operation. A missing,
  failed or mistyped evaluation denies.
- Immutable history grants the runtime SELECT/INSERT only, never UPDATE, DELETE or schema ownership.
- Synthetic, fixture and source tests are not production activation, customer authority or live proof.
- Private values never reach logs, diagnostics, receipts, images or build assets.

## Toolchain and tests

Use the exact Go version in `go.mod` with `GOTOOLCHAIN=local`; run `gofmt`,
`go mod verify`, `go vet ./...`, all ordinary race/coverage cohorts
and the pinned `govulncheck` command in CI. Follow README.md's exact inventory,
`-skip`/`-run` commands and complete result check; preserve `-p=1` on every command that
runs tests in `internal/identity` or `internal/runtimeapp`, which share one database (the
other packages have none, so they run side by side), `-count=1`,
every test and each existing 90-second package/cohort bound. Database tests require BOTH fixture URLs
documented in README.md and fail rather than skip if absent. Never point them at
a real customer database; they refuse non-fixture database/role names and truncate
only the fixture's thirty-seven identity/session/contact/request/proposal/visibility/consent/invoice/credit/membership-history/work-approval/order/billing/card/order-end/withdrawal/mail/launch/add-on/closure/add-on-end tables. Protected history resets use the fixture migrator, never deployed runtime grants. Provision a fresh disposable PostgreSQL
17 service with `testdata/provision.sql`; never start a permanent service for tests.
The tracked module-local `.go-test-fixture.json` also opts input-free organization
validation into its closed disposable PostgreSQL fixture. Keep its namespace and
database aligned with these test-only roles; never add endpoints or credentials.
Run `bash scripts/runtime-dependencies.test.sh` from the repository root. Packaging
compares `DEPENDENCIES.md` with the actual executable's modules and their license files
before copying upstream notices. A new version passes while its license files are
unchanged. Missing/extra modules, changed license files and incomplete reads fail;
test-only dependencies are not linked runtime modules. License links use verified
immutable raw files, not HTML presentation pages. This is not legal clearance.
Run `node --test scripts/portal-request-limits.test.mjs` separately from the repository
root with the Node 26 version in [`.node-version`](../.node-version). The required source
CI job installs that version and runs the command unconditionally. Keep the Go database
suite independent of Node.
Linters, scanners and the optional full quality check are in [QUALITY.md](QUALITY.md); read it
before changing one.

The dedicated `contactintegration` suite uses the ordinary Go HTTP handlers,
real TLS broker and BOTH disposable PostgreSQL fixture URLs. It retains the full
native journey, precise revisions, concurrent actors and 22 post-wait authority
controls. From the repository root, `bash scripts/check-go-contact.sh` runs it
separately from the ordinary suite and requires both actual top-level results.
Run the real Go trial host separately with `go test -race -tags=contacttrialintegration
./internal/identity -run '^TestContactTrialHost' -count=1 -timeout=90s`. Source CI
requires both dedicated steps after database provision, alongside the complete ordinary suite.
Preserve each package's existing 90-second bound;
never make these expensive real-process controls optional to fit the ordinary suite.

## Web handlers

Keep the portal's maintained generic OIDC boundary and current membership checks.
Sign-in and contact-confirmation POSTs complete in the same escaped, no-store
native navigation document,
not an HTTP redirect through the whole upstream chain. Preserve its immediate
refresh/native-link agreement, configured-broker-only destination and strict CSP;
do not add provider origins or arbitrary HTTPS form destinations.
The explicit offline `cmd/runtime-receipt` admits the public runtime publication
ZIP without extraction, network access or filesystem writes. Read `../deploy/README.md`.
Retain the closed receipt/member schema, bounded same-descriptor snapshot, complete
CRC checks and caller-bound original source/run/attempt. Its ordinary tests include
the compiled command. Admission is not signature, current-CI, release or deployment
proof; #276 owns the separate publisher caller and independent signed-pair proof.
`cmd/delivery-signer` signs that a customer's change is live, and only from
results it reads itself. Never give it a result as input, and never run it where
code from the change runs. Read `WORK-PROOF.md`.
`Browser` and the executable use Go presentation. Buffer the complete frame before
headers and revalidate the original durable session, expiry and query client after
SDK waits, including optional confirmation evaluation. Use the maintained context store and
codec and bind its decoded bytes in final SQL, not SCS's request cache. Never
extend a session on a read or treat rendered output as authority.

The web constructor binds both session and effective database identity to the
parsed login before its permission gate and broker discovery. Preserve the real
restricted-login positive control and mismatched-login refusal controls.
The actual executable's `--migrate` job requires a private verified-TLS migration
connection file, rejects broad/assumable authority and mixed server options, and
has fixed connection/statement/lock/overall deadlines. Its optional `--runtime-role`
grants an existing web login exactly `runtimeGrants` (beside the embedded
migrations) in the migration transaction; change both together, and keep
`CheckRuntimeRole` the independent startup gate. `--portal-settings-projection`
only installs the existing `PORTAL_*` settings from one confined file and refuses
inherited ones; `--portal-invite` is a trusted operator command, not an API. Read `MIGRATIONS.md` before
changing it. Normal web startup must never read migration credentials or perform
DDL. Exercise the compiled job against its uniquely named disposable databases;
source proof never authorizes a production migration or customer activation.
Customer-record handlers must authorize the server-owned record's client ID and
scope the data query; an application helper is not blanket database isolation.

Sign-in credentials select exactly one ordinary owner-only file or explicit
`PORTAL_CLIENT_SECRET_PROJECTION_FILE`. The latter requires a non-root process,
confined same-descriptor regular-file reads and root/current-user ownership;
optional group read must match the primary group. Reject mixed/relative inputs,
group writes, other-user access, executable/special modes and oversized/empty data.
Keep generic diagnostics, no scratch copy and restart-based rotation. Configuration
cannot activate identity. Preserve the separate migration credential transport.
Real constructor and compiled staging tests use atomic links and matching-group
files; actual Kubernetes controller/wiring remains platform#4854.

The production public-content profile accepts explicit company-disclosure input
only. Its separate `--company-disclosure-projection` mode reads a confined,
bounded, root/current-user-owned file with optional primary-group read access
into an immutable in-memory snapshot. Reject writable groups, other-user access,
execution/special bits, mixed input options and default-profile use. Preserve the
owner-only credential reader and use no writable scratch or copied private file.
Actual image controls use fictional atomic projections; platform#4854 still owns
real Kubernetes projection/controller proof. This configuration grants no portal
activation, migration or authentication authority.

## Database

Migrations run under a separate migration role; the runtime must not own schema
creation, the migration ledger, superuser or BYPASSRLS authority. Authorization
here uses explicit current membership, NOT a claim of database row-level security.
v13 appends database-owned membership incarnations and transition evidence after
unchanged v1–v12. Keep the BEFORE assignment and AFTER actual-row recording
separate so conflict-ignore and upsert cannot invent events. Runtime history is
SELECT-only; reject membership truncation, trigger/bypass authority, evidence
mutation and delegated grants, directly or through assumable roles. Preserve
function ownership, trusted search paths and enabled complete trigger bindings.
Transaction-local incarnation reads retain the caller's locks and transaction;
approval composition takes request locks before deterministically ordered
membership locks. Membership changes never scan or lock requests. Bootstrap
events are current observations, not recovered history or human attribution.

v15 extends only the existing request-product constraint with `other` after
unchanged v1–v14. Keep existing rows, checksums and runtime grants intact.
Both languages show the category and case-by-case assessment boundary; the
existing independent false-default identity/request gates remain mandatory.

Keep fixtures fictional. No tokens, login secrets, customer records or raw
database errors in public responses/logs. No server files under `public/` or the
Astro content collection. Application code stays here,
never in the monorepo or a separate portal source repository.
