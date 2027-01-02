# Prepare the portal schema

This is a separate operator procedure for the unified application, not the
website's first-run path or permission to operate a production database. Use it
only on an authorized store through the reviewed deployment job. Agent shell
access remains read-only against production. The disposable tests described in
[README.md](README.md#actual-database-tests) require no production access.

Earlier releases used a second store for practice. References to both stores
below describe those releases. This runtime uses only the portal database.
Keep the existing migration history, checksums and grants intact.

## Prerequisites

Use the verified signed immutable application image or its matching runtime
archive. Check its source receipt and provenance using the
[distribution procedure](README.md#restricted-container-distribution). The
one-shot job uses that same executable and embedded schema versions; do not copy
SQL from tests or rebuild under an existing receipt. The job does not serve
public pages, so it needs neither a company-disclosure projection nor a broker.

Provision a dedicated logical database and separate migration and web-runtime
roles through the reviewed store/secret contract. The migration role needs
creation rights on the `public` schema and ownership of its migration ledger
and application tables and consent-binding domains. Table GRANT privileges do not replace ownership. It may
own its dedicated database. It must not
be a superuser, bypass row-level security, create roles/databases, replicate, or
assume another role. The database-scoped implicit `pg_database_owner` membership
is the sole membership exception. The effective and session identities must
match. Existing `portal_` relations in `public` must belong to the current role
before migration; the same ownership requirement covers `portal_` domains.
Managed `portal_` functions also belong to the migration role. Completion checks
the owned membership transition table and the membership and revision author triggers,
their fixed trusted search paths and complete enabled row-trigger bindings.
Success additionally requires the complete managed table set
to exist and belong to that role. A current readable ledger or table grants alone
cannot produce a successful job. Keep this table set aligned with the embedded
migrations when evolving the schema. The three consent domains must also exist
as owned domains in `public`, with their expected text/integer base types.
This check is not proof that the underlying
database is tenant-isolated.

Project the migration connection into an absolute-path, regular private file
readable by the job's UID. The file must have no group/other permission bits and
contain at most 16 KiB. Both this file and the CA file must be owned by the
job's operator UID or root. Every selected directory and symlink, including
directories reached through links, must have that ownership. Directories must
not be group/other-writable, except root/operator-owned sticky shared directories
whose selected entries have the same trusted ownership. A private leaf alone
does not protect an input under a replaceable parent. Use canonical absolute
input paths without `.` or `..` components. Confined projected-secret links are
supported; escapes, link cycles and non-regular files are refused. Use TLS with full certificate verification,
without insecure or plaintext fallbacks. Supply a complete `postgres`/`postgresql` URI
with explicit host, port, database, user and password. Only `sslmode=verify-full`
and an absolute `sslrootcert` path are accepted as query settings; no ambient
credential, service-file, client-certificate or query routing override is used.
The explicit job discards PostgreSQL-prefixed environment settings inside its
own process; it changes no persistent host settings. The CA bundle must be a
readable regular file containing at most 64 KiB. Its permissions need not be
private because it is public trust material, not a credential, but group/other
write permissions are refused to protect its integrity. The job reads a
confined nonblocking snapshot and passes a private temporary copy to the native
TLS parser, then removes it. Provide writable ephemeral temporary space even
when the application root filesystem is read-only; the reviewed restricted
container tests already supply this temporary mount. Temporary-copy paths must
meet the same ownership and directory-integrity requirements.
Administrative/default databases are refused. Keep connection values and passwords out of
arguments. Keep private paths and values out of application images, public
assets, receipts and logs. Do not
project this file or the migration role into the web deployment.

## Run the explicit job

From the extracted package directory, replace `MIGRATION_FILE` with the path to
that private projection. Inside the restricted image the executable is
`/app/business-site`; override its ordinary web arguments with only these job
arguments:

```sh
./business-site --migrate --migration-database-file "$MIGRATION_FILE"
```

To also grant the web login its runtime privileges, name that existing login:

```sh
./business-site --migrate --migration-database-file "$MIGRATION_FILE" --runtime-role portal_web
```

The role must be a lowercase SQL identifier, differ from the migration login,
be able to log in, have no superuser, bypass-RLS, create-role, create-database
or replication attribute, and not be able to assume the migration role. In the
same transaction as the schema changes, the job revokes what the migration role
earlier granted that role on every managed table, then grants schema usage and
exactly the privileges listed below. Grants made by another role are not
revoked; web startup still checks the runtime boundary below. A refused role
or grant rolls back the whole job; re-running converges on the same grants. The
list lives beside the embedded migrations in `internal/identity/migrate.go`
(`runtimeGrants`); a migration that changes runtime access updates both.
Without `--runtime-role`, the job grants nothing, as before.

In Kubernetes, the kubelet writes a Secret projection root-owned, and with the
pod's `fsGroup` it is readable by that group (mode 0440), which the private-file
option refuses. A Job reading a Secret uses `--migration-database-projection`
instead of `--migration-database-file`, running as a non-root UID whose primary
group is the `fsGroup`. Only that group may read the file, and no other user may.
Every other check above is unchanged, and the two options cannot be combined.

```sh
/app/business-site --migrate --migration-database-projection /run/portal-migration/database-url --runtime-role portal_web
```

No server, version, public-check, disclosure or portal-settings option may be
combined with this mode. Repeated migration options are rejected. The operation is off by default;
browser dependency settings and identity flags cannot activate it. Unbound
ordinary Go builds are not distributable migration jobs.

Success exits zero and prints `portal schema migration completed`. Failure
exits nonzero with `portal schema migration failed`; dependency values, SQL and
record contents are not printed. A failed job must stop the deployment sequence.
Never reinterpret a timeout or missing output as completion.

The job uses one connection, a five-second connect/statement limit, a one-second
lock limit and a thirty-second overall deadline including cancellation. The
actual embedded transaction serializes migrations with its advisory lock,
checks a contiguous ordered version/checksum ledger, and commits the ledger
with its schema changes. Unknown, changed or missing-prefix versions fail
instead of deleting records. Concurrent jobs either safely repeat or fail on
the bounded lock wait; there is no unbounded automatic retry. Investigate a
failure and retry explicitly only after the prior job has ended and the
obstacle is understood.

## Web-runtime permissions and deployment proof

Migration does not create roles, invite clients, change membership, dispatch
offers or enable any release flag. It grants web permissions only to an explicit
`--runtime-role`; otherwise the reviewed store provisioning must grant them. The
separate web role gets schema usage and only its required table DML:
SELECT/INSERT/UPDATE/DELETE on login attempts, invitations,
memberships, sessions and contacts; SELECT/INSERT only on immutable requests and
proposals, proposal-visibility events, acceptance receipts, external invoices,
bank-transfer identities and credit revisions; SELECT/INSERT/UPDATE
only on the bounded ephemeral proposal-review contexts. The shared key, event and
content-hash domains centralize binding validation; each column retains NOT NULL.
Neither direct nor assumable domain ownership belongs to the runtime: it could
alter those constraints. No schema/ledger ownership,
DDL, broad role membership or UPDATE/DELETE/TRUNCATE of immutable
request/proposal/visibility/acceptance/invoice/credit history belongs to that role. Review-context
DELETE/TRUNCATE is also refused. Context rotation never mutates the receipt ledger.
Actual
web startup independently checks this boundary and refuses incomplete grants.

The web role may also read the ledger (SELECT only on `portal_schema_version`, which
holds version numbers and checksums, never records). Web startup refuses to serve the
portal until the ledger holds every migration that release embeds, with unchanged
checksums. A new web revision waits briefly when the ledger contains only an intact
prefix of the expected migrations. It checks runtime privileges before serving.
A ledger with later versions is accepted,
so an older release keeps serving while a newer one migrates. The job itself refuses
a ledger newer than the versions it embeds, so roll back to such a release only if
it is compatible.

v14 adds `portal_work_approvals`, `portal_work_revocations` and
`portal_work_current` after unchanged v1–v13. Grant SELECT/INSERT on all three,
and UPDATE only on the current pointer's `approval_id` and `generation` columns.
Do not grant request/client key updates, immutable-history mutation, DELETE,
TRUNCATE, references, triggers, maintenance, delegation or ownership to the
runtime or an assumable role. The compiled migration job must own these relations
as well as every earlier managed relation. Only `--runtime-role` grants the web permissions.
See [the approval boundary](WORK-APPROVALS.md); this migration adds no endpoint
or client-work execution authority.

v15 extends only the immutable request table's product check to accept
`website`, `app`, `service` and `other`. Earlier migration bytes/checksums,
existing requests, indexes and runtime grants are preserved. Unknown categories
still fail the database constraint. This adds no priced product, payment or
execution authority and enables no release gate.

v16 adds `portal_orders`, `portal_order_charges` and `portal_numina_contacts` after
unchanged v1–v15 (see [portal billing](BILLING.md)). Grant SELECT/INSERT on orders and the
Numina contact map, and SELECT/INSERT/UPDATE on charges, whose state, provider reference and
send/settle markers change as an invoice advances. Never grant DELETE, TRUNCATE, references,
triggers, maintenance, delegation or ownership on them to the runtime or an assumable role.

v17 adds `portal_card_checkouts` and `portal_stripe_events` after unchanged v1–v16. Grant
SELECT/INSERT/UPDATE on card checkouts (every session is kept; only its state and subscription
change) and SELECT/INSERT only on Stripe events, which are applied once and never changed.

v18 adds `portal_order_ends`, `portal_card_cancellations` and `portal_charge_reversals` after
unchanged v1–v17 (see [portal billing](BILLING.md#ending-and-reversing-orders)). Grant
SELECT/INSERT only: an order's end, Stripe's confirmed subscription end and each refund or
dispute are recorded once and never changed or deleted.

v19 rebinds work approval to an order's funding (#268) after unchanged v1–v18. New approvals
name their order and its settled funding charge, and composite foreign keys bind the request,
client, acceptance and exact amounts. Earlier rows keep their invoice binding unchanged, and a
check refuses a row with both bindings or neither. No grant changes.

v20 lets a client end their own order's monthly billing (#21) after unchanged v1–v19.
`portal_order_ends` gains the `client` source with the client's issuer and subject, and a
check requires exactly those for a client end. No grant changes: the end is still recorded once.

v21 adds `portal_order_withdrawals` (#21) after unchanged v1–v20: a client's withdrawal from an
order, recorded once with the client's identity. It also adds `portal_withdrawal_cancellations`,
Stripe's confirmed end of a withdrawn order's card subscription, which takes precedence over an
end scheduled earlier. Grant SELECT/INSERT only on both, like the other fixed billing tables:
neither is changed or deleted.

v22 records the client's request, when ordering, to start work within the withdrawal period
(#21): `portal_orders` gains `early_start_at`, dated with the order. It also adds
`portal_order_completions`, the operator's record that early-started work is completely finished,
and `portal_withdrawal_settlements`, the amount owed for the work done before a withdrawal. Grant
SELECT/INSERT only on both; the order's new column is written only when the order is inserted.

v23 adds the portal's own emails (#21): `portal_mail_outbox`, an order confirmation or withdrawal
receipt queued with its order or withdrawal, and `portal_mail_deliveries`, one record per sent
email. Grant SELECT/INSERT only on both.

v24 adds `portal_launch_places`, the launch offer's places (BILLING.md, *Launch discount*): one
row per taken place, with the client, the order, the percent, the full one-time price and the
discount. Grant SELECT/INSERT only; the retention purge, as the migration role, clears the client
and order of a purged customer's place and keeps the place itself.

v25 adds `portal_order_addons`, the standard add-ons of an order (BILLING.md, *Add-ons*): the
add-on, its kind, units and unit price at the time of the order. Grant SELECT/INSERT only; the
order's prices already include them.

v26 adds `portal_request_closures`, the operator's record that a request is finished (BILLING.md,
*Pace and fair use*). Grant SELECT/INSERT only.

v27 adds `portal_addon_ends`, a client's end of one monthly add-on, and `portal_addon_removals`,
Stripe's confirmation that a card subscription no longer charges it (BILLING.md, *Add-ons*). Grant
SELECT/INSERT only on both.

v28 adds `portal_operator_audit`, one row per operator API call: who, what, when and how it
ended (CUSTOMER-IDENTITY.md, *Operator API*). Grant SELECT/INSERT only; the retention purge
deletes rows older than the retention period.

v29 adds `portal_workspaces`, including workspaces with no members yet, and records the
workspace IDs already used by invitations and memberships. Grant SELECT/INSERT only;
workspace identifiers are immutable. The existing former-customer retention
purge removes its workspace identifier together with its expired records.

v30 adds nullable producer evidence to the existing immutable mail outbox. New
complete-agreement confirmations use format 1 and bind the order, acceptance,
proposal version/content hash, terms hash and frozen body hash. Constraints refuse
partial metadata, a mismatched order/acceptance or a changed body. Existing rows
retain NULL metadata; no legacy email or sender receipt is upgraded into proof.
Runtime grants stay SELECT/INSERT only on the outbox and sender receipt tables.
This grants no service execution authority and does not prove inbox receipt.

v31 adds immutable simulated purchase receipts for the fictional client workspace.
The named preview database and runtime login receive SELECT/INSERT. The normal
runtime has no receipt privileges. The migration changes no billing or work records.

v32 adds workspace names and closure records beside immutable workspace IDs. Grant
SELECT/INSERT and UPDATE only on the display name and closure timestamp. Operator
deletion removes portal access and revokes pending invitations in one transaction.
The retained ID prevents reusing the workspace while its historical records remain.
The retention purge removes eligible closed workspaces and their settings together.

v33 records typed proposal terms and the original membership incarnations at
sharing and acceptance. Existing proposals remain in their original format.
The service fulfillment and consumer tables grant the runtime SELECT and INSERT.
Appointment sharing and prepayment remain held pending the booking workflow.

v34 adds client-bound appointment reservation IDs and append-only slot revisions.
Each revision records its interval and hold expiry. The runtime can read and
append both records. A paid appointment order references the selected revision.
The original confirmation uses producer format 3 for this order type. The
retention job deletes the order and its fulfillment before deleting the former
client's reservation and revisions. The booking service checks availability,
current funding and sender acceptance before recording the appointment consumer.

v35 records the initial calendar creation intent for a confirmed appointment
when a destination binding is supplied. The runtime can read and insert intents.
The record keeps an independent event key and points to the confirmed revision,
which also removes the intent during retention. Existing bookings are unchanged.

v36 records a shared software queue revision. Changes to requests, agreement,
approval, payment, membership, mail confirmation and closure evidence advance
it when their transaction commits. The web role can read the revision. The
migration-owned triggers are its only writer in normal operation.

v37 stores the first verified calendar result for a confirmed free introduction.
It records either the matching event's validator or a conflict for operator
review. The runtime can read and append observations. The original reservation
and intent also govern observation retention.

v38 records a 30-day removal deadline for customer sign-in accounts when an
operator permanently closes their workspace. It references the recorded
end of membership and follows its retention. The runtime can read and append
records. Provider removal is a separate operation.

v39 gives the web role a single function to hold its observed software queue
revision until transaction end. A changed revision returns false. The function
has no write path and its EXECUTE grant cannot be delegated. The web role keeps
SELECT-only table access and cannot call the migration-owned revision recorder.

v40 adds the single software-work lease slot and its claim records. PostgreSQL
assigns the next fence and acquisition time under the slot lock. An exclusive
lease window rejects overlaps, including during a concurrent insert. The claim
binds its request, approval, observed revisions and the actor's submission key.
Removing a former customer's approval removes its lease records and keeps the
global fence. The migration owner alone can access the lease storage. The
future work service must authorize selection, renewal, release and downstream
effects before it discloses a committed fence. Restore verification must prove
that a fence observed before recovery cannot authorize work afterward.

v41 records an account-removal deadline when an operator permanently removes
an individual customer or closes their workspace. The record must cite the
client deletion event from the same transaction, with its database timestamp.
The deadline is 30 days after that event. Temporary suspension remains a
membership update and is reversible.

v42 checks a new software lease against the selected approval generation and
the held queue revision. The database assigns the acquisition time after
locking the slot and revision. A missing, revoked or expired approval refuses
the insert without consuming a fence. The worker must still select the oldest
eligible request, validate all evidence and authenticate every operation.

v43 records the first calendar creation attempt before contacting the provider.
An unconfirmed attempt survives a restart and allows only a read of the
reserved event on retry. Provider absence during that read leaves the attempt
unresolved. The attempt follows retention of the immutable calendar intent.

v44 records the calendar result of cancelling an introductory meeting. It
references both the cancellation and the original creation observation. One
verified absence or conflict is retained per reservation. Retention of either
source removes the result with it.

v45 preserves the original software lease and allows one release only while
its window is open. PostgreSQL timestamps that release after acquiring the
row lock. An unchanged repeat preserves the original release. Existing lease
records and the retention deletion path are unchanged. The migration adds no
runtime grant or worker authority.

v46 requires new software leases to start without a release timestamp. Invalid
inserts stop before acquiring the slot lock or allocating a fence. Existing
lease history stays intact. A release is still a separate, database-timed
transition.

v47 limits the end of a new software lease to the expiry of its exact
approval. The lease and approval intervals both exclude their end, so an
equal expiry is valid. A rejected insert consumes neither a fence nor its
submission key. Historical lease records are preserved.

v48 stores hosting entitlements, period revisions and their current pointers.
Each revision references the accepted software proposal for the same workspace
and request, including the confirmed version and content hash. The database
locks and checks the current operator membership before insertion. Period
bounds are finite and exclude the end. Web startup refuses any privileges on
these tables or their operator guard, including grants through another role.
The existing retention purge removes a former workspace's hosting records
before deleting its agreements and preserves operator history referenced by
remaining hosting periods. The portal's authorization and period locking are
required before a workflow begins writing real hosting periods.

The operator hosting coverage query can execute under the web login. It
returns only the effective period or next scheduled period for the exact
project and workspace. The query validates the current operator membership
and refuses inconsistent period heads. The web login still has no access to
the hosting tables, and the display requires the explicitly enabled hosting
periods capability.

The hosting-period recording function checks the exact typed acceptance and
copies its maintenance terms. It holds the workspace and entitlement locks
while it checks for overlap and appends the period and its current revision.
Its runtime grant is limited to execution. Recording requires both the hosting
periods and proposal acceptance capabilities.

v55 lets an operator correct one recorded hosting period. The correction
function appends a revision with the same accepted terms and moves only that
period's current revision, under the same workspace, membership and entitlement
locks and overlap check. It refuses a stale revision number, an unchanged
correction and a closed workspace. The period list returns only the current
revisions of the exact project and workspace to the current operator, at most
101 of them. Both runtime grants are limited to execution. Recording a
cancellation or dispute requires the hosting periods capability; stating agreed
coverage also requires proposal acceptance.

v56 stores an operator's decision that one described task is included in a
hosting period's exact current revision, and its revocation. Its functions take
the same workspace, membership and entitlement locks. One function judges every
decision: authority ends for good when the period's current revision changes,
the service period ends, or the approving operator's or accepting client's
membership changes. Inconsistent periods make it unavailable, and a closed
workspace pauses it (closing also ends the customer memberships, which ends it
for good). Each period revision admits at most 100 decisions; that
bound never affects a recorded decision or a revocation. The web login holds no
privilege on the tables or the two inner functions, and startup refuses one. It
executes the list, record and revoke functions only for the included-task page,
which stays closed until `portal-included-tasks` is explicitly enabled. Recording
also requires the hosting periods capability; revoking does not. Enable the page
only once every retention job runs a release that contains v56. The retention
purge removes a former workspace's decisions and keeps the operator history
that remaining decisions cite.

v57 lets a customer read their own project's current and coming hosting periods
and included tasks. Both functions check that the caller is a current member of
the project's workspace, and grant no access to the ledgers. A task's state comes
from the same function that judges it for the operator. The request page shows
the periods once `portal-hosting-periods` is enabled, and the tasks once
`portal-included-tasks` is enabled too. Both runtime grants are limited to
execution.

The workspace early-deletion migration grants execution of two owner-controlled
functions only. They report eligibility and delete ordinary records of one exact
closed workspace without granting runtime table DELETE. The deletion function
rechecks the closure timestamp, current operator membership and protected records,
leaves the identity closure history intact, and records the outcome in its transaction.
Both functions pin their search path. Runtime startup verifies ownership and refuses
public execution or delegated grants.

Workspace invitation emails have one queued notice and one delivery receipt
per pending invitation. The runtime can read and append both rows and update
only the timestamp of the last delivery attempt. Acceptance and invitation
cleanup remove both rows through their foreign keys. The scheduled retention
job clears recipients of revoked and expired invitations.

Customer account deletion records the issuer, subject, provider organization and
exact account creation time before ending workspace access. Pending and completed
identities cannot receive invitations or open a workspace session. The runtime
may add an intent and update only its confirmation time. The operator action
requires a separately guarded provider capability and an independent journal
for the intent and the verified provider outcome. Recovery can replay confirmed
removals. An intent without confirmation must be resolved before the affected
restored account can sign in.

Grant SELECT only on `portal_membership_transitions`. Membership DML invokes
migration-owned triggers; never grant direct event writes, delegated event
privileges, membership TRUNCATE/TRIGGER/MAINTAIN, trigger-function execution or
trigger-bypass parameter authority to the runtime or an assumable role. These
grants are unnecessary for ordinary sign-in and trusted provisioning. The v13
baseline and subsequent immutable events stay with the database across process
restarts and deletion/re-enrollment. Do not prune them or reset incarnations as
routine maintenance. The only pruning is the retention purge (README, *Retention purge job*):
3 years after a client's last membership ended, it deletes the client's approvals, then the
whole event chain of each of its memberships whose last change is as old. A chain that names
another client with records, or that a remaining approval cites, stays, so no approval outlives
the history that invalidates it.
There is no application history cap; physical database/storage failures still
refuse a transaction rather than claim unrecorded success.

Before staging or publication, demonstrate the restricted-role
startup, persistence/restart, backup/restore, resource bounds and rollback through
the enacting deployment path tracked by monorepo#3939. A schema commit or source test does not prove
those outcomes. Never downgrade or erase the ledger for a rollback: choose a
compatible reviewed artifact and recover from a verified backup when required.
Broker registration, real-provider isolation and privacy/legal checks remain
separate release conditions; keep public Pages unchanged until replacement live
publication and rollback are proved.

v58 lets the one work lease serve three classes of client work: a paid project, an
included fix or a pace feature. Every earlier lease becomes a project lease in its
own turn, and nothing else about it changes. A new lease must name its class and
carry only that class's columns. The database refuses it unless the item is open and
the class's own authority holds at that moment: a project needs its selected approval
as before, and a fix needs an unrevoked decision that the included-task function calls
valid. A fix's window ends with its period. Pace leases are refused until a later
migration gives them an authority. A release now requires the slot: one that skipped
it is refused while a claim holds the slot, because the two could otherwise wait for
each other forever. Two append-only tables record a project's repository and what
happened to an item, and both leave with the project or the fix they describe. The
queue revision now also follows ended orders, workspace settings, hosting periods,
included tasks and both new tables. Nothing calls any of this yet, so v58 grants the
web login no privilege. Startup refuses one that could run a lease function, change,
remove or pass on a row of the new tables, or add an event. A later release may grant
reading both tables and adding a target without stopping this one. Events are added
only by calls that hold the slot, so the latest one is always the last committed. The
web startup and the retention purge of a v57 release accept this store. After
restoring a database, raise `portal_work_lease_slot.issued_fence` above every fence
seen before the restore, so that no fence is ever issued twice.

v59 adds the client-work queue's calls. The web login may run seven functions: one
reads the facts of every item that may be worked on, four claim, renew, release and
show the caller's own window, one sums worked time, and one records what the operator
decides about an item. They run as the schema owner, startup refuses one that is
missing, changed, shared or handed on, and the web login still reads and writes no
lease and no event itself. Their five helpers stay owner-only. Every writing call
takes its locks in one order: the evidence its rows refer to, the slot, its lease, and
the queue revision last. `portal_work_events` may only ever be written by such a
function, and it must lock the slot first and refuse a caller who has not seen the
item's latest event; the web login must never receive INSERT on it. A claim is bound
to the queue revision and the issued fence its selection was read at. A renewal copies
its turn, item, authority and repository from the window it follows, for which
v59 adds one empty column to the leases. Recording an operator's event checks that
operator's own current membership. Nothing in the portal runs the calls yet, and they
refuse while `portal-work-queue` is off. The web startup and the retention purge of a
v57 or v58 release accept this store.

v60 lets a customer close their own request before it is ordered. A closure then
names the customer instead of the operator, and holds the exact text the customer
agreed to; it names exactly one of the two, and closes every kind of work on the
request, where the operator's leaves its fixes open. Existing closures are unchanged, and so
are the web login's rights: it adds a closure and can neither change nor remove one.
The web startup and the retention purge of a v57, v58 or v59 release accept this store.

v61 adds a project-order link for new feature requests. Earlier
requests have an empty project link. Both the order ID and workspace must match.
The foreign key is checked at commit so the existing retention transaction
can remove orders and requests in its normal order. The runtime keeps its
existing grants on both tables.

v62 adds the scoped, read-only `portal_pace_funding` function. It uses
settled monthly charges and the accepted prices for the feature's workspace.
The web role can execute the function without delegating access. The function
uses the caller's existing table privileges.

v63 keeps existing mail and its digests
intact. It allows up to 32,000 characters for an order confirmation containing
both language copies. Withdrawal receipts keep the 20,000-character limit.
Both portal databases must migrate before the new runtime serves orders.
After a larger confirmation is produced, recovery must use a release that
can also download it.

v64 adds an optional delivery window to a software quote. Quotes without a
window keep their existing content hash. New quotes with a window bind its
calendar-day count to that hash in both the web runtime and PostgreSQL. Existing
orders and their original confirmation bodies are untouched. Migrate both the
live and practice stores before serving the new release. Once a quote has a
delivery window, use a release that understands its hash when recovering the
portal so the customer can still accept it and read the original confirmation.

v65 allows a proposal with no monthly price to omit monthly terms. A proposal
with a monthly charge still requires those terms. Existing proposals, accepted
agreements and their digests are unchanged. Migrate the live and practice stores
before deploying the updated editor.

v66 adds update coverage to standalone software quotes and records the buyer's
acknowledgement with the order when the quote includes statutory updates only.
The quote hash binds the coverage. Quotes without update terms keep their
existing hashes, and stored confirmation bodies remain unchanged. Migrate both
the live and practice stores before deploying the reader, and use a reader that
understands v66 if any quotes have been shared with update terms.

v67 keeps Pace funding active through the last paid month of a cancelled
order. It compares a card order with its UTC renewal month and an invoice
order with the Copenhagen calendar month. The existing function signature,
grants and recorded charges are preserved. Apply it in the live and practice
stores before serving the new release.

v68 records optional hosting, Pace and one-time add-on preferences on project
requests. Existing requests keep empty preferences and the request keeps its
original submission key. The options do not change offers, orders or payment.
Apply it to the live and practice stores before deploying the new intake.

v69 stores declined offers by version alongside the existing acceptance
records. The migration prevents old and new application revisions from
recording both decisions for the same version during rollout. It preserves
existing acceptances. Migrate the live and practice stores before rollout.

v70 stores customer edits as append-only request revisions. The original
submission and its retry key stay intact. Offers are bound to the request
revision they were prepared for. The database refuses to share an older
revision, including during a rolling deployment. Workspace purges remove
request revisions with the original request. Apply v70 in the live and
practice stores before serving the new editor.

v71 records the verified catalogue prices behind a saved offer, alongside the
operator's actual prices. Existing offers and manually priced drafts have
empty baseline fields. The runtime keeps its existing SELECT and INSERT access
to the append-only proposal ledger. Migrate the live and practice stores before
serving the price review form.

v72 stores private agent drafts against the current request revision. The runtime can select
and insert drafts. The database removes them when an authorized workspace purge removes
the request. Migrate the live and practice stores before serving this API.

v73 retains the original agent suggestion when an operator saves an adjusted offer. The
database requires the suggestion to belong to the same workspace, request and revision.
Its reference is optional on previously saved offers and on drafts started from the catalogue.

v74 stores the project status updates published by operators. Each update belongs to its
original workspace and request, and the workspace purge removes it with the request.
The runtime can read and append updates. The publication and display switch defaults off.
Apply v74 in the live and practice stores before serving this release.

v75 binds the internal funding approval to the existing company workspace.
The migration creates no approval. Only the migration owner can add one,
and purging the workspace removes it. Recreating the workspace does not
restore the approval. Internal orders keep the agreed list prices and must
reference this approval. An active internal Pace add-on funds feature work on
internal projects in the approved workspace until the agreed end date. Apply
this migration to the live and practice stores before enabling internal checkout
or work approval.

The exclusive `--grant-company-workspace` command records this approval in a
migrated store with a current operator in the open company workspace. Run it
through a reviewed deployment job as the migration owner with exactly one
`--migration-database-file` or `--migration-database-projection`. It can be
retried safely. Runtime internal ordering is still subject to its separate
feature setting.

v76 adds a read-only aggregate of Pace time by the payment period recorded
on each lease. The report uses only eligible settled payments and includes
the work they financed during the following month. The existing calendar
month total stays available. The runtime cannot read or change lease rows.

## v77 checks the authority for a readiness report

A readiness report requires a fresh check of the exact lease and the current
queue revision. A project must retain its original approval and funding.
Maintenance work must retain its authorization and hosting period. A supplied
pull request must belong to the lease's repository. Pausing an open window
still works after project authority ends. Replaying a recorded outcome does
not add another event. The existing release function remains available to
older runtimes for cleanup and replay.

## v78 records verified project handoffs

Operators can confirm a full or partial handoff against the project's current
ready event. The migration stores the verified outcome and links it to the
ready and finished events. An existing order, closure or payment does not
become delivery evidence when the migration runs.

The web role can read the handoff record and call the two functions that check
operator membership and bind the current work event. Only the confirmation
function creates a record. Customers see the outcome and date for their own
project. The pull request and worker notes stay private. Apply v78 in the live
and practice stores before serving this release.

## v79 reads the current project status

The web role can call one read-only function to derive a project status from
the current work event, lease, or order. The function checks the caller’s
current membership and returns a fixed status. Worker notes, the reasons for
internal holds and delivery references remain private. The migration adds
no status history and creates no delivery records.

## v80 records customer feedback on a verified delivery

Each delivered project can receive one response from its workspace. The
recording function checks the customer's current membership and the exact
delivery event. An identical retry keeps the original response. The web role
can read feedback and can write it only through the recording function.
Purging the underlying delivery removes its feedback. Apply v80 in the live
and practice stores before serving this release.

## v81 retains complete hosted order confirmations

An order confirmation can include both copies of the terms and the processing
agreement accepted at checkout. The server applies the larger size limit to
order confirmations only.
Apply v81 in the live and practice stores before serving this release.

## v82 checks access to the company workspace

The runtime can hold the company workspace’s internal funding grant during a
request. The operation reads the grant and holds it for the transaction.
Apply v82 in the live and practice stores before serving this release.

## v84 records account-wide review email opt-outs

The preference stores the sign-in issuer and subject. Removing a workspace
leaves this preference in place. The customer account deletion transaction
removes it, including when a deletion is replayed after recovery. The web
role can read and add preferences. Apply v84 in the live and practice stores
before serving this release. `PORTAL_REVIEW_PREFERENCES_FLAG` defaults off.

## v85 queues candidates for a review invitation from a verified delivery

The queue binds an opaque reference and the verified delivery time to the
ordering account. Only a new handoff can add an entry. Replaying a handoff
preserves its original result, including when the invitation setting was off.
The web role can record the handoff but has no direct queue access. The queue
contains no email address, customer name, or deliverable contents.

A workspace purge removes the evidence pointer and preserves the account's
one-invitation limit. Customer account deletion removes the queue entry. Apply
v85 to the live and practice stores before serving this release.
`PORTAL_REVIEW_INVITATIONS_FLAG` defaults off and requires the review preference
setting. This migration queues candidates for later dispatch approval.

## v86 records review invitation submission attempts

The worker checks the ordering account's current verified email and the
latest objection before reserving an attempt. A definitive SMTP refusal can
retry up to three attempts with a fifteen-minute delay. A submission with
an unknown outcome stays held by its stable provider reference. When the
directory cannot verify an address, the worker defers that candidate without
spending an SMTP attempt so it can process deliveries for other customers.
SMTP acceptance is recorded separately from delivery to the customer.
The trigger selects both the review-page language and the matching standard
Trustpilot email template in Danish or English.

Dispatch also needs an approved Trustpilot inbox in the projected
`PORTAL_TRUSTPILOT_AFS_ADDRESS_FILE` and the default-off
`PORTAL_REVIEW_INVITATION_DISPATCH_FLAG`. Apply v86 in the live and practice
stores before serving this release.

## v87 records verified delivery outside the work queue

Operators can record what a customer received even when there is no GitHub
handoff. The delivery note stays in the private work history, and the customer
sees the outcome and date. The same verified delivery record drives the
invitation queue when enabled. Apply v87 in the live and practice stores before
serving this release.

## v88 stores site, portal and hosted-content reports

The portal appends each report with an opaque receipt reference and an input
fingerprint. The web role can insert and read reports. It cannot change or
delete them. Signed-out problem reporting uses the default-off
`PORTAL_ISSUE_REPORTS_FLAG`. Hosted-content notices have their
own default-off `PORTAL_HOSTING_NOTICES_FLAG`. Apply v88 in the live and practice
stores before serving this release.

## v89 tracks workspace invitation delivery

The portal records mail attempts and holds invitations whose email submission
could not be confirmed. Existing delivery records and native setup invitations
remain intact. Apply v89 before starting a runtime that reads those attempts.

## v90 reads the time an order's work started

The web role can read the first recorded project start through a function
that checks the order and operator membership before returning a timestamp.
Apply v90 to the live and practice stores before serving this release.

## v91 binds Pace features to their project in the work queue

The queue can identify open Pace features with confirmed funding and a
repository recorded on the linked project. Funding may come from another order
in the workspace. Its repository cannot redirect the feature. These candidate
facts contain no request text and confer no lease or worker access.

Confirmed card cancellations and changes to the company funding grant advance
the queue revision at commit. Apply v91 to the live and practice stores before
serving this release.

## v92 binds Pace leases to their funding and repository

A Pace lease records the funding and repository of the selected feature. The
database refuses a new window or a readiness report if that authority has
changed. A window ends before any scheduled end of its funding. This migration
keeps the existing worker gates. Apply v92 to the live and practice stores
before serving this release.

## v93 records company test checkout

The order records whether the company uses Stripe test checkout. Test Checkout
attempts, sessions and subscription invoices reference that order and stay in
separate tables. The web role can add immutable checkout attempts and test
invoices. It can record a checkout session and update its provider state. Pace
requires a paid test invoice for the current cycle. Committed payment changes
advance the work queue revision. Earlier internal orders retain their recorded
funding. Apply v93 in the live and practice stores before serving this release.

## v94 lets operators pause Pace requests for review

The operator can pause an open feature for legal or technology review. A pause
records the decision and ends that request's active lease. Resuming keeps the
existing funding and queue checks. Apply v94 to the live and practice stores
before serving this release.

## v95 reads the verified ready time for a handoff

The operator can read the original ready time through a function bound to the
verified handoff, order and current operator membership.

## v96 records changes to eligible invoice-paid Pace plans

The portal appends a Pace agreement or cancellation, an optional withdrawal of
a purchase, and a delivery receipt for each email. The web role can read and
insert these records. It cannot change or delete them. The Pace pricing reader
runs with the caller's permissions. Work funding requires settlement at the
price and tier in effect for the billed month. Apply v96 to the live and
practice stores before serving this release.

## v97 binds card Pace changes to a Stripe subscription

The portal records the authorized card subscription and recurring Stripe price
with the agreement. An immutable receipt records when the portal confirmed
that Stripe applied the change. The runtime can read and insert these records.
Apply v97 before starting a runtime that processes card Pace changes.

## v100 tracks email outcomes for hosted-content reports

A human operator previews and approves a reporter email for a saved decision.
The delivery record references the exact decision revision. It uses the
address and language already on the report and keeps no copy of either or of
the message. Deleting the case also deletes its delivery records. The web
role can record an approval and update delivery state. It cannot change which
decision was approved or delete the record.

The reporter receives the outcome, case reference and operator-reviewed
instructions for challenging the decision. The message omits the reported
URL, original report and private case reasoning. The case displays a pending
or sent status and asks for follow-up if an SMTP submission is unconfirmed or
the three attempts have been used. A migration or a decision saved before it
does not queue an email. The hosted-content release gate controls both the
operator action and dispatch.

## v101 binds the processing schedule to hosted proposals

The migration adds optional English and Danish schedule text to the immutable proposal row. Existing proposal digests remain valid. New hosted proposal digests cover the schedule when it is present. Apply v101 to the live and practice stores before serving this release.

## v102 stores the affected customer's statement separately

An approved statement holds the exact decision revision, workspace, verified
contact revision, address digest, language and rendered message. The delivery
record keeps the pinned address digest so a contact edit cannot silently
change the destination. The runtime can change delivery state and attempt
counts. A case purge removes the statement with its decision.

The migration creates an empty queue in both stores. Earlier reporter messages
and decisions remain readable through their original tables. Apply v102 to
both stores before deploying the runtime that reads customer statements.

## v103 limits review invitations to recent deliveries

The worker lists and reserves mail attempts within 24 hours of the verified
delivery. An expired invitation stays in the queue as the record that enforces
one invitation per customer. Previously submitted and unconfirmed attempts
remain available for reconciliation. Apply v103 to both stores.

## v104 adds one operator retry for workspace invitation email

The migration preserves existing invitation delivery records and adds a marker
for an operator-requested fourth attempt after three confirmed failures. An
unconfirmed attempt stays held for reconciliation. Apply v104 to both stores
before deploying the runtime that offers the retry.

## v105 separates retry timing for order email

The migration adds a retry schedule for failed order and Pace email submissions.
The original messages and successful submissions keep their existing records.
Removing a message also removes its retry schedule. Apply v105 to both stores
before deploying the runtime.

## v106 records when a customer receives a Pace confirmation

The migration adds append-only confirmation receipts for new paid Pace
agreements. The receipt records the buyer's acknowledgement, withdrawal
deadline and first eligible renewal. Existing amendments keep their recorded
schedule. New paid changes require a notice while older pods are still serving.
The legacy view gives invoice workers the recorded renewal month after the
withdrawal window closes. Receipt-aware workers apply new card changes.
The agreement table retains its links to billing intents, withdrawals and
mail. Apply v106 to both stores before deploying the runtime.

## v107 adds the customer's billing details

The migration adds billing country, address and CVR number to the contact profile.
Existing profiles keep their details, and the new fields start empty. Apply v107 to
both stores before deploying the runtime.

## v108 emails card invoices as the customer chooses

The migration adds the customer's choice and optional address for invoice emails,
and a queue with one email per paid card charge. Existing customers receive the
emails at their contact address until they choose otherwise. Charges recorded
before every pod runs the new runtime are not queued. Apply v108 to both stores before deploying the runtime.

## v109 starts Pace at the next renewal after a completed project

The migration adds the buyer's request to start Pace within the withdrawal
period. Those agreements count from their agreed month without a receipt.
Existing agreements keep their recorded schedule. An append-only table keeps the Pace a customer
chose at checkout until the project is complete. Two append-only tables record
the renewal where Stripe must stop charging a withdrawn Pace, and that it has.
A paid month still funds the earlier Pace when a change to it is withdrawn.
Apply v109 to both stores before deploying the runtime.

## v110 records how an order is taxed

The migration lets a contact profile name another EU country and that country's VAT
number, and records each order's VAT treatment with the VAT number check behind it.
Checkout Sessions gain the Stripe customer of an order without VAT. Existing orders
are Danish and existing profiles keep their details. The runtime's table privileges
do not change. Apply v110 to both stores before deploying the runtime. Once an EU
order exists, recovery must use a release that understands its treatment: an older one
would read the amounts as VAT-inclusive.

## v111 records card money that pays for nothing

The migration adds one append-only table with card payments that match no charge, and
with the amounts Stripe has refunded or a dispute has taken back. The operator's page reads it to
say what to return. Nothing is backfilled: earlier partial refunds and unmatched payments are not listed. Apply v111 to both
stores before deploying the runtime.

## v112 emails the customer when an offer is shared

The migration adds a queue with one email per shared offer version, deleted together with the
offer, and records the language a request was written in. Offers that were shared
earlier get no email. The runtime gets SELECT, INSERT and UPDATE on the queue. Apply v112 to both
stores before deploying the runtime.

## v113 holds each Pace feature until the operator releases it

The migration adds an append-only table with one row per release of a feature request.
The table belongs to the migration role, and the runtime reaches it only through four
new functions. The candidate function for Pace now also requires a release for the
current text by someone who is still an operator. Each release records the text revision,
work event and the operator's assessment that hosting costs stay the same. A recorded
higher hosting price still blocks work after a generic resume. The query planner can
expect one price per order and month. The pricing calculation and grants stay the same.
Features sent before the migration keep their projects and wait for review. Apply
v113 to both stores before deploying the runtime.

## v114 lets the portal tell a customer that a service ends

The migration only admits three more kinds of email in the outbox: one for the end of all
monthly billing, one for each add-on and one for a card payment that Stripe stopped. Earlier ends get no email afterwards. Apply v114 to
both stores before deploying the runtime.

## v115 emails the operator about customers' actions

The migration adds a list with one row per event the operator is emailed about, deleted together with
the request. Nothing is backfilled. The runtime gets SELECT, INSERT and UPDATE on the list. Apply v115
to both stores before deploying the runtime. The runtime writes to the list only when
`PORTAL_OPERATOR_MAIL` is set.

## v116 emails the operator about new reports

The migration gives the list from v115 room for reports of problems and of illegal content, which belong
to no request. A row goes with its report. Nothing is backfilled, and the grants are unchanged. Apply v116
to both stores before deploying the runtime.

## v117 stores requests for an account

The migration adds one table for visitors who ask for an account. The runtime gets SELECT, INSERT and
DELETE on it, and UPDATE on the columns for the code, the confirmation and the email. Each row is deleted
after 24 hours. Nothing is backfilled. Apply v117 to both stores before deploying the runtime. The table
stays empty while `PORTAL_SIGN_UP_FLAG` is off.

## v118 records when a card subscription really ended

The migration adds one column to the table of card payments, where the runtime may already write. The
operator's order page shows that moment instead of the planned end. The planned end and the customer's last
month stay as they are. Subscriptions that ended earlier keep showing the planned end. Apply v118 to both
stores before deploying the runtime.

## v119 records which workspaces a customer opened

The migration adds one column to the table of workspace names, where the runtime may already insert rows but
can't change this column later. It stays empty for every workspace that exists today. Apply v119 to both stores
before deploying the runtime.

## v120 marks the projects the operator starts

The migration adds one column to the table of requests. It says that the operator wrote the request for the
customer, and every existing request keeps the default: written by the customer. The runtime may already add
rows there, and can't change the mark later. A feature for an existing project can't have it. Nothing is
backfilled. Apply v120 to both stores before deploying the runtime.

## v121 emails the operator about new customers

The migration gives the list from v115 room for the customers who open a workspace themselves. A row names
the workspace or a request, and goes with it. Nothing is backfilled, and the grants are unchanged. Apply v121
to both stores before deploying the runtime. No such row is made while `PORTAL_SIGN_UP_FLAG` has never been on.

## v122 records emails that came back

The migration adds a table where the operator notes that an email to a customer came back: the workspace, the kind
of email and the day. It never holds the address or the message. A row goes when the operator has handled it, when
the customer corrects the address, and when the contact is deleted. The runtime may read, add and delete rows, and
nothing is backfilled. Apply v122 to both stores before deploying the runtime.

## v123 records what happened after a decision about illegal content

The migration adds a table for two things the operator records on a decision: that the reporter or the customer was
told in another way because the email failed, and that somebody complained. A row holds the day and a short note, and
goes with the report. The yearly deletion reads both. The runtime may read and add rows, never change them, and
nothing is backfilled. Apply v123 to both stores before deploying the runtime.

## v124 emails the customer when their project needs them

The migration adds a queue with one row per email about a project that waits for the customer, is ready for their
review or is delivered. A row goes with its request and holds no address and nothing from the project. Nothing is
backfilled, so earlier changes get no email. The runtime gets SELECT, INSERT and UPDATE on the queue. Apply v124 to
both stores before deploying the runtime.

## v125 follows up when a customer is not happy with a delivery

The migration gives the list from v115 room for a customer's answer to a delivery, and adds a table that says when
the operator dealt with one. A row holds nothing from the answer and goes with it. Nothing is backfilled, but answers
from the last seven days are announced. The runtime may read and add rows, never change them. Apply v125 to both
stores before deploying the runtime.

## v126 lets a customer download their project's code

The migration adds a function that names a delivered project's repository to a current member of its workspace, and
a table with one row per download: the member, the repository, the revision and the time. A row goes with its
request. Nothing is backfilled. The runtime may call the function and read and add rows, never change them. Apply
v126 to both stores before deploying the runtime.

## v127 tells the customer what their project waits for

The migration adds a table with the message and the link that belong to a shared status. A correction adds a row, and
the newest one is shown. The rows go with their status and its request. Nothing is backfilled, so earlier statuses look
as before. The runtime may read and add rows, never change them. Apply v127 to both stores before deploying the runtime.

## v128 counts what people ask for that we don't build yet

The migration adds a table with the kind and the time for each request the operator marks, and for each question by
email or the contact form that the operator counts. A mark goes with its request. A row says nothing about who asked.
Nothing is backfilled. The runtime may read, add and remove rows, never change them. Apply v128 to both stores before
deploying the runtime.

## v129 tells the operator when a customer leaves something

The migration gives the list from v115 room for what a customer ends, withdraws from or cancels, and for the month
it stops after. Nothing is backfilled, but events from the last seven days are announced. The runtime's
permissions don't change. Apply v129 to both stores before deploying the runtime.

## v130 tells the operator when a sale goes quiet

The migration gives the list from v115 room for an offer without an answer and a request without an offer. Nothing is
backfilled, but what has waited for less than two weeks is announced. The runtime's permissions don't change. Apply v130
to both stores before deploying the runtime.

## v131 saves what the customer answers when their project waits

The migration adds a table with one answer per shared status, and gives the list from v115 room for the email about it.
An answer keeps the version of the text the customer saw, and goes with its status and its request. Nothing is
backfilled. The runtime may read and add rows, never change them. Apply v131 to both stores before deploying the runtime.

## v132 tells the operator when a closed sign-in is due for deletion

The migration gives the list from v115 room for a closed sign-in and its last day. Nothing is backfilled, but every closed
sign-in that is already due is announced, in one email. A row goes with the portal's own history of that person. The
runtime's permissions don't change. Apply v132 to both stores before deploying the runtime.

## v133 lets the operator record a project's repository

The migration lets only the newest repository of another customer's project keep a code download back, so a mistake that
was corrected no longer does. Nothing is backfilled. The runtime may now read and add rows in the table from v58, never
change them. Apply v133 to both stores before deploying the runtime.

## v134 keeps the news a customer writes for their website

The migration adds two tables: one with the languages of a website and the address it fetches its news from, and one
with a row per post. A correction replaces the row and a removed post is deleted. Both go with their request. Nothing is
backfilled. The runtime may read and add rows, change the languages and the content of a post, and remove posts. Apply
v134 to both stores before deploying the runtime.

## v135 measures how long projects waited for the operator

The monthly delivery report shows completed waits for the operator. Migration v135 adds the function that counts and times
them for a period. The runtime may only call it. Apply v135 to both stores before deploying the runtime.

## v136 keeps a picture for a post

The migration adds the picture of a post and a short name for it to the table of posts. Both are empty for the posts that
are there. The runtime may change both when a customer corrects a post. Apply v136 to both stores before deploying the
runtime.

## v137 records Stripe refund observations

The operator's payment list uses these observations after a card refund fails. Each observation records the
current amount returning to the customer and a Stripe failure code for the payment. The runtime can select
and insert observations. The migration does not backfill events. Apply v137 to both stores before deploying
the runtime.

## v138 lets a customer end monthly billing before the operator's scheduled date

`portal_earlier_order_ends` records the customer's last month and confirmation alongside the original operator decision.
The month must be earlier than the one the operator recorded. `portal_earlier_card_cancellations` keeps Stripe's reply
for that order and subscription. The original decision and Stripe reply stay intact. The runtime may only read and
append to the two new tables. The outbox can hold a separate confirmation of the earlier end.

Pace funding and work leases use the earlier end, and both records advance the work queue revision. Apply v138 to both
stores before deploying the runtime. Once a customer chooses an earlier end, use a release that reads it for billing
and retention, including during recovery.

## v139 records feature requests closed when hosting ends

An automatic closure names the hosting order linked to that feature in the same workspace. It records
no customer or operator decision. Existing closures and runtime permissions stay the same. Apply v139
to both stores before deploying the retention job. Its first run also closes requests for features that
nobody started before hosting ended.

## v140 records the code a customer collects

Apply v140 to both stores before deploying the runtime. It adds the work revisions and an omission
flag to each new handover receipt. Both stay null for older or default-branch-only downloads made
through the original setting. No receipt is rewritten. The runtime keeps SELECT and INSERT on
`portal_code_downloads` and gets EXECUTE on `portal_project_collection`. It gains no direct access
to work events. The migration turns on no feature.

## v141 follows a customer's news to their website

The migration adds the website's own address and the time of the newest post it shows to the table of websites with news,
and gives the list from v115 room for the email about a post that waits too long. Both columns are empty for the websites
that are there. The runtime may change both. Apply v141 to both stores before deploying the runtime.

## v142 tells the operator about an agreed delivery date

The migration gives the list from v115 room for two emails: one when an agreed delivery date is close and one when it has
passed. Nothing is backfilled, but a date that passed less than two weeks ago is announced once. The runtime's permissions
don't change. Apply v142 to both stores before deploying the runtime.

## v143 checks a hosted website

`portal_hosted_websites` keeps the public address the operator recorded, the last check and when a run of failures
began. It keeps no page content. An address correction starts a new check history. The incident number continues so
`portal_operator_mails` can hold one alert and one recovery email per incident. Both go with the request.

The runtime may read and add rows and update the address, revision, check result, times and incident state. It cannot
move a row to another project or workspace or delete it. No address is filled in for existing projects. Apply the
migration to both stores before deploying the runtime.

## v144 stores the weekly opening hours

Two nullable columns on the existing website news record hold the schedule and its
revision. Existing sites start without a schedule. The runtime can change these two
columns after a customer saves the form. Apply v144 to both stores before deploying the
runtime.

## v145 records a hosted project's content inventory

Apply v145 to both stores before deploying the runtime. It records the operator's answer as an
append-only revision for an existing hosting entitlement. The runtime can insert revisions and call
the operator-scoped read function. It gets no direct read, update or deletion grant on the inventory
table. If the entitlement is removed, its inventory is removed with it. The migration turns on no
feature.

## v146 records the code a customer is owed

`portal_code_snapshots` keeps the revisions a customer can collect after paid work stopped, one row per stop. It
holds revision numbers, a fixed word for the purpose of each change and what they belong to, but no code, names or
messages. The rows go with the request. The runtime may read and add rows, but not change or delete them. Nothing
is filled in by the migration, and it turns on no feature. Apply v146 to both stores before deploying the runtime.

## v147 queues the email about code to collect

`portal_code_mails` holds one row per project and stop: the last day to collect, the state of the email and when to try
again. It holds no address and no text. The rows go with the request. The runtime may read, add and update rows, but not
delete them. The migration sends nothing, and no email is queued while `portal-project-snapshot` is off. Apply v147 to
both stores before deploying the runtime.

## v148 stores a draft of the website text

Apply v148 to both stores before deploying the runtime. An existing order starts
with no draft. The runtime may read the draft, insert it and replace its text and
revision. It cannot change which order owns it or delete it. A withdrawal removes
the draft in the same transaction. The retention job removes drafts 30 days
after a completed delivery. Removing an order also removes its draft.

## v149 keeps days with other opening hours

`portal_news_sites.other_days` holds the days on which a website's customer has other hours than usual, each with its
date, its periods and the reason in the website's languages. It is empty until a customer saves the first one. The
runtime may read and update it. Nothing is filled in by the migration, and `portal-opening-hours` still decides if the
page is there. Apply v149 to both stores before deploying the runtime.

## v150 records that a customer finished sending materials

`portal_website_materials_completions` starts empty. The runtime can select records
and insert an order reference. PostgreSQL supplies the confirmation time. The
existing operator mail queue accepts one confirmation notice per request. The
customer's confirmation writes both records in the same transaction. The
migration sends no mail and turns on no feature. Apply v150 to both stores before
deploying the runtime.

## v151 stores one private logo with the website materials

`portal_website_materials.logo` starts empty. It holds a normalized PNG up to
512 KiB. The web role can replace it alongside the other materials fields. The
existing withdrawal, delivery retention and order deletion remove the same
materials row, including its logo. The migration turns on no feature. Apply
v151 to both stores before deploying the runtime.

## v152 stores the photos for a website

`portal_website_photos` starts empty. Each row holds one photo as a new JPEG up
to 1 MiB, and a description of up to 150 characters. It belongs to the order's
website materials, so a withdrawal, the delivery retention and the removal of
the order also remove its photos. The runtime may add, replace and delete
photos. It cannot move one to another order or choose when it was added. The
migration turns on no feature. Apply v152 to both stores before deploying the
runtime.

## v153 records the operator's approved domain for a hosted project

`portal_hosted_domains` stores one domain per request and binds it to the request's workspace.
The application converts international names to their ASCII encoding before storing them.
The database requires lowercase ASCII hostname syntax and limits the value to 253 bytes. Existing projects
start without an approved domain. The runtime can read and insert these rows and update
only the `domain` column. Removing the request also removes the approved domain in the same
transaction. Apply v153 to both stores before deploying the runtime.

## v154 keeps the latest name and address of a registered application

`portal_application_details` holds the title and description shown next to a company project. The runtime can
read them. A scoped database function updates them after checking that the same repository originally registered
the project and no one has changed the request, offer or repository. Existing registrations keep their original
details until the file changes. Removing the request also removes its details. Apply v154 to both stores before
deploying the runtime.

## v155 lets the offer cover the whole project

Apply v155 to the live and practice stores before deploying the runtime. An
optional column on each work approval binds it to the person who shared the
exact offer. Only a paid order with that binding can use a project approval
without a deadline. The original 168-hour dates stay in place for older
readers and all manual decisions. No existing decision changes.

The queue and project status functions keep their signatures, owners and
grants. There are no new runtime permissions or switches. After the first
project approval, use a release that understands it for recovery.

## v156 records a review before a fault or feature can start

Apply v156 to both the live and practice stores before deploying the runtime.
The migration extends the existing event and lease records. Old rows keep
their class and authority. The new columns record independent reviews, failed
attempts, customer replies and the exact hosting period of a reported fault.
Existing queue revision triggers and request deletion cover these records.

The web role gains execution of five owner-controlled functions to read one
request, record a review, list stops, answer one and read customer replies.
The four agreement and coverage helpers are owner-only. Use the runtime grant
job and startup checks together. No direct event or lease grants are needed.
Recovery after the first review requires a version that understands the new
events and lease bindings. No setting is enabled by the migration.

## v157 verifies a work delivery

The prefix now includes v153 through v156. The release job checks that this
step is v157. Keep the original checksums for all earlier steps.

Apply to both live and practice stores before rollout. Existing events have no
release transaction stamp and cannot be promoted. New checks and customer
responses follow their work events on deletion. The web role can execute
`portal_apply_delivery`, `portal_delivery_history` and `portal_answer_delivery`.
The owner-only overload of `portal_record_work_event` keeps the event
writer, slot and latest-event check common to all transitions. Only the
owner functions access the two new ledgers. The runtime can select,
insert and update the separate work notice queue. It stores no recipient,
summary or website address. No earlier work queues a message.

A rollback closes the delivery gate. Preserve checks, answers and work events.
Old readers do not know that a finished Pace feature can free a place. Keep
the queue off on older runtimes until open features have been reconciled.

## v158 records questions on a lease

Apply to the live and practice stores after v157 and before the runtime.
The three empty tables for drafts, reviews and replies follow the lease and
work events on deletion. They contain private text. The runtime has no direct
table access. It can execute `portal_ask_work`, `portal_pending_question`,
`portal_review_question`, `portal_question_history` and `portal_answer_question`.
Only owner routines can invoke the new overload of
`portal_release_work_checked` to validate a draft or make a checked hold.
The web signature stays the same. Notices reuse the v157 queue.

Turning questions off hides the conversation and stops new emails. Reconcile
existing holds from the operator view before rolling back. Keep the records.

## v159 reserves an order while its card payment pages are prepared

Apply v159 to the live and practice stores before deploying the runtime.
`portal_card_checkout_preparations` starts empty. It stores one temporary
reservation per order, so a customer request and a recovery worker can share
the same saved checkout pages. Reservations expire if a process stops. The
web role can read, insert and update them. No payment is started by the
migration.

## v160 adds project activity and pauses

Apply v160 to both stores after v159 and before deploying the runtime.
The web role may execute four functions to read activity, list or change
pauses as the maintainer and check a customer's own hold. It gets no direct
access to `portal_work_pauses`. Project and customer records leave with
the workspace's requests. A global pause belongs to no customer.

A pause releases the matching lease under the queue lock and advances the
queue revision. It leaves the v158 candidate reader and the seven day
wait clock unchanged. A worker needs a new lease after a pause. Continuing never
restores a lease or settles a review, delivery or customer question.

## v161 groups operator email

Apply v161 to both stores after v160. It adds a batch date to
`portal_operator_mails` and creates `portal_agent_mails`. The runtime gets
SELECT, INSERT and UPDATE on the new queue and may call the notice reader.
Neither migration enables a setting or sends an email. Keep the migration
grants and startup checks together. Use a release that understands active
pauses and pending batches for recovery.

## v162 records whether a customer's domain reaches us

Apply v162 after v161 and before deploying the runtime. `portal_hosted_domains` gets the time of the
latest check and one state for each name, with and without `www`. Existing domains start unchecked.
The runtime may update these three columns beside `domain`. An older release ignores them, so it can
run again without a change to the store.

## v163 emails the customer when their domain works

Apply v163 after v162 and before deploying the runtime. Each saved domain gets a revision, and
`portal_progress_mails` accepts one more kind of email, `domain-works`, with a negative event. Existing
rows keep their event and kind. An older release has no text for that kind, so let its queued rows be
sent or mark them `declined` before going back to one.

## v164 separates closing from ending service

Apply after v163 on the portal database. Run the normal grant and runtime role
checks before starting the portal. The project and workspace archives
start empty. Their dates do not start retention or end access. An operator
can reopen a project without changing its order or a customer cancellation.
An unordered project also uses the existing request closure under the same
lock as a new order.

The invoice check fills `portal_order_charges.void_at` after a credit note
or an unsent draft on a withdrawn order. A replacement invoice clears it.
The company checkout records the earliest confirmed subscription end in
`cancel_at`. An earlier sandbox subscription without a recorded end needs
confirmation through the existing end or withdrawal retry before deletion.
Never infer a confirmed cancellation from the last billed month alone.

`portal_confirm_company_end` records a confirmed end without changing
the web role's writable columns. `portal_lock_workspace_projects` and
`portal_lock_project_workspace` lock projects before workspace changes.
The same migration updates hosting, maintenance, purge and lease functions
in place.

If the job fails, correct the cause and repeat it. To roll the application
back to v163, drain the new processes and deploy the previous runtime without running its
migration job. Verify startup and grants before restoring traffic. Older
readers ignore archives and cannot record new sandbox end confirmations.
Keep the schema, grants, audit records and ledger intact.

The web role can read both archives. It can execute
`portal_project_close_reason`, `portal_archive_project` and
`portal_archive_workspace`. The owner alone calls `portal_cleanup_operator`.
An upgrade must keep earlier checksums. Before rolling back, reopen any
projects or customers that still need attention. Retain the audit log.

## v165 deletes a closed project after confirmation

Apply after v164. There is no data rewrite. Verify the migration owner and
runtime grants on the portal database. The web role calls `portal_project_delete_preview`
for a read-only review. The write path calls `portal_project_delete_state`
and `portal_delete_project` under lock. Only the owner can inspect the inventory, snapshot,
bookkeeping date and service history directly. No new table grant is needed.

Without the protected deletion journal, the portal checks and commits the
same transaction. After commit it writes one structured server log entry per
project. The only data field is the opaque request ID. This also applies when
deleting a customer. Backups keep a copy for up to 21 days. If an older
backup is ever restored, delete the project again. Use the IDs in the server
log to find the affected projects before reopening the portal.

With the journal connected, the portal records an intent before commit and
confirms it afterwards. A failed intent rolls back the transaction. A missing
confirmation holds recovery. Run the current recovery reader before opening
a restored store. Older readers cannot read project records. A rollback must
keep the recovery reader, log and migration history.

The review date is the earliest date to check retention. The operator action
never deletes real financial records. The test checkout belongs to the
company workspace. A project can be deleted there, but not the workspace.

## v166 records edits by the operator

Apply after v165. Retain the old revisions. Each revision has one author.
Only a call through the owner may set the operator on a revision. The web
role can read project titles and call `portal_edit_project` and
`portal_edit_workspace`. Both the job and the serving runtime check that
`portal_revision_author` runs before each insert. Verify the runtime grants
and removal inventory on the portal database before taking traffic.

Titles after acceptance belong to the display history. They do not update
agreements. A rollback must keep this history, the new author check and
the removal inventory. Older readers cannot show every edit. Reconcile
pending proposals and keep the new recovery reader in use. A failed
migration or grant rolls back in the same transaction. Correct the failure
and rerun the job. After commit, roll back only to a compatible application
that reads both kinds of authors and preserves project titles. Keep the
ledger and grants intact. Do not remove columns or replay an older schema.

## v167 totals completed operator waits for one order

Apply after v166 on the portal database. The web role can execute
`portal_operator_request_wait_minutes` with the exact order, request, workspace
and current operator membership. The owner-only interval reader also feeds
the existing monthly report, which keeps its signature and grants. There are
no new table grants or stored values. Run the normal runtime role check
before taking traffic. An older runtime can still read the monthly report.

## v168 lets a customer read their project's content inventory

Apply after v167 on the portal database. The web role can execute
`portal_customer_project_content` with the exact request, workspace and
current client membership. It returns the latest answer from v145 and
nothing for another workspace. There is no data rewrite, new table grant or
stored value. Run the normal runtime role check before taking traffic. An
older runtime does not call it.

## v169 records Pace suggestions

Apply v169 after v168 on the portal database. Keep all earlier
checksums unchanged. Update the migration command and runtime grants together.

The empty `portal_suggestion_events` history follows the project and feature
when either is removed. A suggestion needs a project order. An unordered
project has no suggestion rows. The runtime can select and insert. It can execute
`portal_suggestion_paid`, `portal_suggestion_enabled`, `portal_suggestion_window`,
`portal_suggestion_pause` and `portal_suggestion_notice_current`. Only the owner
runs the funding helper. The runtime has no access to the pause table.
A pause stops discovery and publication. After a restart, skip notices and
reminders that were due before work resumed. A later reminder stays on time.
A preview uses the existing checked release. The worker must still hold the
same repository, payer, tier and billing month.
The queue revision now tracks handoffs, delivery checks and answers as well as
suggestion events and archived projects and customers. The project deletion
check counts suggestion events as work. A build, a preview and an accepted
change block closing and deletion until the work or the hosting ends. Closing a project or
archiving its workspace records a stop. Reopening restores no permission.
Only the owner calls the new closure helpers. Close a linked repair when
it is finished. A separate
maintenance task still leaves its parent project alone.
The mail queue accepts a suggestion notice. Existing leases, grants for
review and payment records stay in place. Rerun the grant job. Check that
startup refuses a missing grant, update access or direct funding access.

Leave the switch off. Before returning to an older runtime, stop the queue
and reconcile open suggestions. Keep the history. An older reader cannot
distinguish a suggestion from an ordinary request.

## v170 records advance approval and undo

Apply after v169 on the portal database. Verify the migration owner and
runtime grants before starting the runtime. Existing suggestions keep asking first.
The new fields store the wording, language and membership for consent.
An automatic publication links to that consent. An undo links one published
work event to one new request. The deletion check includes this request.
The mail outbox accepts an automatic notice.

Grant the runtime execute on `portal_automatic_consent` and
`portal_automatic_allowed`. Keep the same read and insert access on events.
Keep the switch off. Drain live notices and check open undo requests before
returning to older code. Keep all records and deployed checksums.

## v171 reads the choices for company applications

Apply after v170 on the portal database. The new
columns on suggestion events are empty for all prior records. An application
gets a time allowance only through a company order and its registration.
An operator grant and a client membership must still be current. The new
calculation leaves all payments and existing orders unchanged.

Give the runtime execute on `portal_suggestion_registration`. Keep
`portal_application_budget` private to the owner. Rerun the grant job. Check
both the missing grant and an extra grant before starting the runtime.
The earlier grants on funding, review and leases stay in place. Only the
queue and work facts choose company funding for a suggestion. The ordinary
Pace funding query still runs with the rights of the web login.
Keep the switch off. Before returning to older code stop taking new work
and check open company suggestions. Keep all events and checksums.

## v172 lets the operator clear away tests

Apply after v171 on the portal database. It adds two private helpers and
replaces four routines. No table, column or row changes. A company test
order no longer needs an end date before closing. Unfinished work holds a
project only when money was paid for it. A closed project can be deleted
once nothing was paid, nothing is owed, no website is hosted and no agent
works on it. Paid projects keep their bookkeeping period.

`portal_project_paid` and `portal_order_owed` stay private to the owner. The
runtime grants are unchanged. Rerun the grant job and check that startup
refuses an extra grant. An older runtime can use the new routines. Its page
then shows a general reason for a project that is shared or paused.

## v173 counts completed technical holds in the delivery report

Apply after v172 on the portal database. The monthly report counts recorded
technical holds that ended in the selected Copenhagen month. The new reader
returns totals for the selected workspace and a current operator membership.
It shares the interval calculation with operator waits. No stored records or
table grants change.

Run the grant job and the normal runtime role check before taking traffic.
The runtime can execute `portal_technical_hold_timing`. The interval reader
`portal_completed_work_holds` stays owner-only. An older runtime can still
read operator waits through the existing functions.

## v174 keeps a new customer's answer to "Who are you?"

Apply after v173 on the portal database and before deploying the runtime.
`portal_customer_introductions` starts empty. A row holds what one new customer
answered with the first request: private or company, name, company, CVR number,
website and one sentence about what they do. The runtime may read and add rows. It
cannot change or delete them, and it cannot choose the date. Removing the workspace
also removes its row, both for an early deletion and at the end of the retention
time. The migration asks nobody anything: the question follows
`portal-customer-introduction`, which is off. Rerun the grant job, and check that
startup refuses a missing grant and an extra one. An older runtime ignores the table.

## v175 allows the email about a declined project

Apply after v174 on the portal database and before deploying the runtime.
`portal_progress_mails` also accepts the kind `project-declined`, with one fixed event far below
the revision of any domain, so a project has at most one. No row is changed and no grant is new.
Nothing queues the email until `portal-customer-introduction` is on. An older runtime never
reads the new kind.

## v176 stores which repository a customer has connected

Apply after v175 on the portal database and before deploying the runtime.
`portal_repository_connections` starts empty. A row holds GitHub's numbers for the App, the
installation, the owner and the repository, with the customer's workspace. A repository belongs to
one workspace at a time. The runtime may read, add and delete rows. It cannot change one, and it
cannot choose the date. Removing the workspace also removes its rows.

`portal_repository_messages` holds the number of each handled message from GitHub for 30 days, so
that a repeated one does nothing. Rerun the grant job, and check that startup refuses a missing grant
and an extra one. Nothing uses either table yet, and an older runtime ignores them.

## v177 stores an optional reason with a declined offer

Apply after v176 on the portal database. Existing declines and inserts from an
older runtime leave `portal_proposal_declines.reason` empty. The column accepts
one of five reason codes. Deleting a decline also removes its reason. The
runtime keeps its existing SELECT and INSERT access. Retain the column and the
migration ledger when returning to an older runtime.

## v178 records warning and confirmation emails for expiring sign-ins

Apply after v177 and rerun the grant job before deploying the portal. Both tables
start empty. The runtime can read, insert and update their delivery state. Verify
that the runtime role check rejects missing access and deletion rights.

`portal_account_expiry_warnings` follows the exact membership closure and goes
away with it. It binds the scheduled date to a fingerprint of the original
provider account and verified email. `portal_account_expiry_receipts` follows
the removal request so that the worker can finish after the account disappears.
It clears the recipient when the relay accepts the confirmation. The migration
itself sends no email and removes no account. Keep both tables and the ledger
on rollback. See [automatic expiry](CUSTOMER-IDENTITY.md#automatic-expiry-of-former-customers-sign-ins).

## v179 keeps what the operator approved to check at delivery

Apply after v178 and rerun the grant job before deploying the portal.
`portal_work_approvals.approved_delivery` is empty for every existing approval and stays empty for an
ordinary one. `portal_approved_delivery_record` returns it only for the worker's current lease, and only
the runtime may call the function. An older runtime ignores both. Keep the column, the function and the
ledger on rollback.

## v180 records daily repository checks

Apply after v179 and before deploying the repository worker. The new
`portal_repository_check_days` table starts empty. Rerun the grant job. The
runtime may read and add an App ID, and the database assigns the UTC day. The
runtime cannot change, delete or backdate an attempt. Startup checks that these
grants are present and that the runtime has no wider access. Older runtimes
ignore the table.

## v181 keeps the category of a retryable invoice email failure

Apply after v180 and before deploying the portal. The new
`portal_invoice_mails.last_failure` column starts empty for existing rows
and for invoices queued by an older runtime. The mail worker saves a fixed
category when it schedules another attempt. The status check can read it on
any replica. Keep the column and the ledger on rollback. Runtime grants are
unchanged.

## v182 totals completed technical holds for one order

`portal_technical_hold_request_minutes` totals completed recorded technical holds
for the selected order, request and workspace. It uses the interval rules from
v173 and requires a current operator membership. The interval helper remains
private to the database routines. An order without a completed hold has no total.

## v183 counts failed invoice PDF downloads separately

Apply before deploying the portal. The `portal_invoice_mails.pdf_failed_attempts`
column starts at zero for existing invoices because their retry counts combine
multiple kinds of failure. A successful PDF download clears this counter. The
existing retry schedule still uses the total failures. Runtime grants are
unchanged. Keep the column and the ledger on rollback.
