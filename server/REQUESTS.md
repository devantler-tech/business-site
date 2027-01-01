# Private project requests

For an approved website order, start at [Deliver a website](DELIVERY.md). It points to the private handbook.
For the code behind each option, see the [website add-on reference](WEBSITE-ADDONS.md).

An invited client can send a free website, web-app, service or other brief, revisit its
receipt and see up to 50 recent requests. Older receipt links remain usable while requests
are enabled. The public website and its static output contain no briefs.

With agent activity and the work queue enabled, the first request requires
a saved contact name. The existing contact form also accepts a company name.
The name chosen by the maintainer identifies the workspace. Each request
waiting for an offer shows what the customer wrote on a separate line.
If a contact is missing on submission, the form keeps its text and key.
The customer can save the contact in a new tab and return to send the request.
Sharing an offer approves that project. It does not approve any other project
or accept the offer for the customer. No new permission or payment follows.

“Other requests” / “Andre opgaver” covers work outside the three standard
categories. For this option, any work, price
and timeline require a separate agreement. The category appears in the native
client form, saved receipt and operator list/detail. It creates no automatic
quote, payment, work approval, queue claim or agent execution.

`portal-identity` and `portal-requests` are OpenFeature booleans, evaluated with
false defaults on every request operation. Missing flags, wrong types and errors
deny access. The [production identity profile](README.md#explicit-production-identity-profile)
can enable requests separately. Turning on requests grants no invitation or workspace
membership. The requirements for handling real customer data are tracked in business-site#19/#21
and monorepo#3936/#3939. The review of the request setting is tracked in
[#57](https://github.com/devantler-tech/business-site/issues/57).

## Ask us to host an existing project

With `PORTAL_HOSTING_INTAKE_FLAG` enabled, the new request page links to **Host what I already
have**. The form asks what the project is, where it runs today and what must keep working. It
sends an ordinary request with managed hosting, so the receipt, the limits, the assessment and
the offer are the same as for any other request. The text of the request holds the answers. The
offer can have a one-time price for our work on the project.

## Check an existing project's archive

With `PORTAL_HOSTING_INTAKE_FLAG` enabled, a signed-in client can open the archive check from
the page for an existing project. The native form accepts one ZIP of up to 50 MB. It uses the project
archive validator and discards the temporary upload after checking it. The result appears in
Danish or English. Only the same current client session can receive the result, and only the
private-file refusal lists filenames. The check is separate from submitting a hosting request.

The flag defaults off and requires the ordinary request gate. The assessment, private storage,
and privacy notice are tracked in [#2239](https://github.com/devantler-tech/business-site/issues/2239)
and [ADR 0036](../docs/adr/0036-existing-project-intake.md). Keep the flag off in production until
that work and its privacy approval are complete.

## Pause and restore requests

Turn off `PORTAL_REQUESTS_FLAG` in the portal's production settings and roll out the settings
through the normal Platform change. This pauses new submissions and hides existing receipts
and the operator's request inbox. Leave the separate sign-in setting on to keep the workspace
available. Restoring the request setting makes existing receipts available again.

Use the [signed-in portal check](CUSTOMER-IDENTITY.md#check-the-signed-in-portal) on the
released version to verify retry, pause and restore with fictional accounts. The check expects
an identical retry to return one receipt, the paused portal to hide the form and receipt, and
the restored portal to show that same receipt.

## Client path and authority

The workspace links to `/portal/requests` only for a client while the request gate
is on. `/portal/requests/new` renders an EN/DA native form with a fresh opaque
submission key. POST `/portal/requests` accepts exactly one of `website`, `app`,
`service` or `other`, a title of up to 120
Unicode code points and a brief of up to 1,200, before trimming outer whitespace.
Native textarea line endings are canonicalized to LF before counting and retry
comparison, so form-encoded CRLF does not consume an extra character.
A new website, web app or service request can include a hosting preference and
an optional Pace with managed hosting. Standard one-time add-ons use the public
catalogue and its product compatibility rules. The receipt and operator brief
show the requested options. A Pace starts, and costs money, only
after the project is complete. The resulting quote and checkout decide what the
customer can order. Existing-project and other requests have no catalogue options.
The browser's native constraint message uses the same count; its UTF-16 hard
bound leaves room for supplementary characters rather than cutting emoji in half.
Server validation remains mandatory without JavaScript. The intake-only encoded body bound
is 32 KiB; other private forms retain their existing 8,192-byte bound.
No browser field can choose an owner, role, timestamp, agreement or payment state.

Ownership comes from current issuer/subject membership. A membership row lock
keeps revocation and a submission commit ordered. Each data query scopes the
actual record to that client's current membership; operator membership is not a
client impersonation permission. The receipt route uses an opaque server-created
ID, escapes client text and carries `no-store`. IDs are not access credentials.

Home shows the newest three projects, with running hosting first. A change stays
with its project. It cannot push the project out of view. If only one project
is visible, its name and status lead the page. A customer with a website can
visit it directly. The next payment opens that project’s payment details.
The full history remains under Projects.

Home, list and receipt reads evaluate independent release gates before a final current
membership check. Revocation, a changed role or a different client binding denies
the result with no private rows. Membership SQL completion also checks identity
expiry and cancellation; a successful query alone does not authorize release.
This is a final authorization checkpoint, not an atomic guarantee against a
change after that checkpoint or a way to retract content already received.

The unique `(client_id, submission_key)` pair is the retry boundary. Identical
normalized content returns the original ID and database-assigned timestamp, even
after a process reconnect or concurrent submissions. Different content with the
same key conflicts without overwriting the original. A new form with the same
content as a request that is still as it was sent returns that request, so Back
and a second send do not give two. An edited, ordered or closed one is not matched. Correcting an invalid form
retains safe bounded fields; a conflicting submitted form requires a new form.

A request is only a brief. It provides **no paid eligibility, queue claim,
agreement, payment confirmation, automated execution or completion verdict**.
Operator-only [draft preparation](PROPOSALS.md) does not deliver or accept an offer.
Client agreement and the order lifecycle remain monorepo#3937; versioned worker
API and a thin MCP adapter remain business-site#20. UI and future adapters must
share this same server-owned authority rather than trust GitHub issue state.

## Applications that already run

An offer can be for an application that already runs: a monthly price, a one-time
price of 0 and no delivery time. The offer editor has a box for it and a link to a
draft with the right texts. No new field is stored, because the signed offer already
says all three. New work at no charge has a delivery time, and the portal refuses to
save it without one unless the box is ticked.

Such an offer shows no discount on the work, and the customer can order it although a
delivery time is otherwise required. The customer still asks for the hosting to start
at once, because the right to withdraw applies to it as well. The operator records the
application as taken over with the same step as a delivery (`closeout`). The customer
then gets no email about a delivery, no question about one and no invitation to review
it, and the weekly numbers don't count it as delivered. Add-ons with a monthly price can
be ordered with it. New work can't, because it needs an offer with its own delivery time.

## Operator review

The operator workspace links to `/portal/operator/requests` only when all three
false-default OpenFeature gates are enabled: `portal-identity`, `portal-requests`
and `portal-triage`. Every list and detail operation rechecks current operator
membership, including in its data query and after reading rows. Client sessions,
revoked or downgraded memberships and expired sessions cannot read the inbox.

The list shows twenty titles, offering types and original UTC submission times
per page, oldest first. Operators can search by request title or workspace and
filter for offers to prepare, offers awaiting a customer decision, shared offers
missing a delivery window or deliveries ready for operator review. The missing
delivery window filter includes current paid software offers awaiting a decision
or an order. When the portal cannot verify both sharing and acceptance, this
filter reports that the check is unavailable and hides offers, pagination and
payment tasks. An empty result means the check ran and found no matching offers.
Search and status filters apply before pagination. Pausing project progress
alone leaves payment tasks visible to authorized operators during delivery review.
Delivery review uses the current handoff candidate and drops a delivery after
the operator confirms it. Reopened requests return to offer preparation. A private draft
leaves the shared offer awaiting the customer's decision.

When project progress is enabled, the operator's request detail shows the
order's total recorded wait for operator action. It counts only completed
periods, using the same events as the monthly workspace report. It appears on
the signed-in operator's view when at least one such period has ended.

The operator can also see the selected order's total time in completed technical
holds when `PORTAL_PROJECT_TECHNICAL_HOLDS_FLAG` is enabled. The setting is off
by default. The total uses the same recorded events as the monthly workspace
report and appears after at least one technical hold ends.

While a project is under way, the customer and the operator see the agreed delivery date
on its page: the day of the order in Denmark plus the calendar days in the ordered offer.
The operator is also told when that date has passed. An order without a delivery time shows
no date, and a recorded delivery, a withdrawal or a closed request removes it.
Timestamp/opaque-ID keyset pagination uses microsecond precision and fixed
`C` text collation. The filters and page position survive changing language,
opening a request, saving or sharing its offer and returning to the inbox.
Applying new filters starts at the first page.
This is a live list, not a frozen snapshot; newer requests can appear on later
pages without shifting records already read. Detail pages display escaped inert
briefs, never contact profiles or internal client identifiers. A missing record
returns 404 only to an authorized operator; other sessions receive the same
denial regardless of whether a record exists. Storage failure returns a sanitized
503, not an empty successful list. Every response is `no-store`.

Reading a request does not approve work. Draft preparation is independently gated;
no client acceptance, order, payment, status change or agent execution endpoint exists.
The triage gate remains off in the production
no-op provider; there is no environment activation path. Its retirement review is
tracked in [#62](https://github.com/devantler-tech/business-site/issues/62) for
12 November 2026, and real intake retains the parent launch prerequisites.
See [the inbox decision](../docs/adr/0006-private-operator-request-inbox.md).

### Who is asking

The separate `portal-customer-introduction` flag (`PORTAL_CUSTOMER_INTRODUCTION_FLAG`) is
off. While it is on, a customer answers **Who are you?** in the same form as the first
request, once. The server refuses a first request without the answers, and the form says
beside each field what is missing. The answers fill in contact details that were never
saved, so nothing is typed twice when ordering. The customer saves the contact details
themselves. After sending, the request says that we look at the project first.

The question replaces the contact step that a new customer otherwise meets, so nobody is
asked twice. A new customer who sends the form for an existing project continues on the
page that asks, with their text kept.

Three kinds of workspace are not asked: a customer who has ordered before, the company's
own workspaces, and the preview.

The operator approves a project, never a customer. While a project waits for an offer, its
page begins with **Who is asking?**: what we know about the customer, what is missing, and
one text to copy with the customer and the project. Sharing the offer is the approval.

The other answer is **Decline and email the customer** on the same page. It closes the project
and queues one email in the customer's language (migration v175), which gives no reason and no
promise. The email goes to a customer once. Reopening the project before it is sent stops it.
An ordered project, one with an offer the customer can still accept, and a list of several
projects are refused. Closing a project still sends nothing.

[#2188](https://github.com/devantler-tech/business-site/issues/2188) tracks what is left:
the privacy text. The flag stays off until the
maintainer has approved that text.

## Migration and verification

Before constructing the configured runtime, the separate migration role applies
the checksummed migrations through v6. The triage migration adds a global
timestamp/ID index only; existing v1–v4 bytes, records and ledger history are preserved.
Give the restricted runtime SELECT and INSERT on `portal_requests`; it needs no
UPDATE, DELETE or schema ownership for immutable receipts. Startup rejects UPDATE,
DELETE and TRUNCATE held directly, inherited or through an assumable role. Do not grant TRUNCATE
outside the disposable test fixture. This is explicit application/query scoping,
not database RLS or a production privacy certification.

Use the exact Go toolchain for the [complete disposable database suite](README.md#actual-database-tests),
not only the new tests. It exercises actual TLS handlers and PostgreSQL: durable
receipts, retries/conflicts, concurrent duplicates, two-client isolation,
revocation, operator denial, escaped text, native CSRF/origin rejection, malformed
and oversized forms, Danish character limits, safe draft recovery, flag closure,
migration checksums and least-privilege startup. Separately, run
`node --test scripts/portal-request-limits.test.mjs` from the repository root with
the Node 26 version in [`.node-version`](../.node-version). Required source CI always tests
the served script's character limits, project selection and required consent checks.
The Go database suite runs without Node.
Operator controls additionally exercise current role/expiry/revocation, all three
independent gates, two-client aggregate review, inert detail, reconnect durability,
bounded tied pagination, malformed cursors and actual denied database reads.
All accounts/briefs are fictional.
The `portalvisual` fixture additionally turns on all three gates for synthetic browser
checks; it is never real broker, customer, payment or production ingress proof.

## After declining an offer

The decline receipt leads with **Edit request** when revision is available. The
declined version and original request each have an expandable record. The
declined version keeps its scope, terms and prices for reference.

## Cancelling a request

With `portal-request-cancellation` on, the customer can cancel their own request until
it is ordered, also after a quote was shared or accepted
(`GET` and `POST /portal/requests/{id}/cancellation`, migration v60). The page first
says what it means for that request. It is recorded only from an unticked box and a
separate button, with the customer and the exact text they agreed to. The form carries
the fingerprint of that text, so if a quote was shared, withdrawn or accepted meanwhile,
nothing is recorded and the page is shown again. A repeat changes nothing.

A cancellation is a closure in `portal_request_closures`, written under the same request
lock as a quote, an acceptance, an order and the operator's own closure. Of two that race,
the first one stands and the other one is refused. A cancelled request has no current
quote, whatever the setting says later: it can't be quoted, accepted or ordered again. It
leaves the customer's list and stays readable under cancelled requests, the operator sees
who cancelled it, and it no longer counts as the one request in progress. Retention is
unchanged. An ordered request is withdrawn from or ended instead ([BILLING.md](BILLING.md)).

## The repository of a project

Once a project is ordered, the operator records its repository on the project's page (`POST
/portal/operator/requests/{id}/repository`). Until then agents can't start on it, and the customer can't download its
code. The form takes a name or an address in `devantler-tech`. A repository that another customer's project uses is
refused. A correction adds an entry, and the newest one counts. The customer isn't told.

For [code downloads](#download-the-code-of-a-delivered-project), first add the repository ID to
`portal-project-code` in the [broker check](https://github.com/devantler-tech/.github/blob/main/.github/workflows/check-github-broker-policies.yaml).
Once that is on main, add the same ID to the [read-only policy](https://github.com/devantler-tech/.github/blob/main/.github/chainguard/portal-project-code.sts.yaml).
The check uses the list on main when it reviews the policy change.

## Check a hosted website

`portal-hosted-website-check` (`PORTAL_HOSTED_WEBSITE_CHECK_FLAG`) defaults off. Keep it off through
the database rollout. It uses project updates, operator review, the mail sender and `PORTAL_OPERATOR_MAIL`.

1. Get the exact public hostname approved for HTTPS in the Platform network policy. Start with one of
   our own applications. The policy must allow DNS and TCP 443 to that host and to `devantler.tech`.
2. With the flag on, open the operator's project page at
   `/operator/requests/{id}?website=edit#hosted-website`. Use `/portal` before the path on a shared host.
   Save the public HTTPS address visitors use. The form is only for a project with monthly hosting.
   Until the first address is saved, the ordinary pages stay as they were.
3. After the next five-minute check, compare the result and time on the project with a request to
   the same address. Confirm the operator inbox and both emails on the company project before adding
   a customer's address. To correct an address, use the form now shown on the operator's project.
   The new address starts unchecked. Saving the same address again keeps its result.

Each check requests the page and discards what it reads. A successful response after at most three
redirects on the same host counts as an answer. One failure gets a second check before anyone is
alerted. The second consecutive failure puts the website in the operator inbox and queues one email.
The customer sees when the first request failed. The first answer after that clears the alert and
queues one recovery email. With agent activity off, both emails link to the project and contain no website
address or page text. With `PORTAL_AGENT_ACTIVITY_FLAG` on, an outage still gets an alert, and recovery
counts in the [morning summary](BILLING.md#emails-to-the-operator) instead.

The customer reachability pilot uses `portal-hosted-application-reachability`
(`PORTAL_HOSTED_APPLICATION_REACHABILITY_FLAG`), which defaults off. It uses the same approved
address, stored observation and workspace check on the project page for a website, web app or
integration with active hosting. A missing address omits the status and a stale observation shows
that the check is unavailable. The page reports the result of one HTTPS request. The operator can
enable the display for the pilot and return to the previous wording by turning the flag off.

If DNS reports that the domain does not exist or has no A or AAAA records, the check counts as a
failure. It still takes two failures in a row to alert the operator.

When a website fails before any other has answered in the same run, the check asks for
`https://devantler.tech/`. Without an answer from it either, the fault may be our own connection: the
website shows *Not checked*, nobody is alerted, and the portal's log warns that the website checks
did not finish. One address that we
block ourselves still counts as a website that is down. If a new one fails from the start, look at the
Platform network policy first.

The page shows *Not checked* if the DNS lookup times out, is refused or fails temporarily, or if
the answer is empty, lists more than 32 addresses or includes a non-public address. The same applies
when the last result is ten minutes old. A missed check breaks a pair of failures and leaves an
existing alert open until an answer arrives. Checks stop on withdrawal, after the last billed month
or when the workspace closes. The check changes no terms.

## Save a hosted project's domain

`portal-hosted-domain` (`PORTAL_HOSTED_DOMAIN_FLAG`) defaults off. When enabled,
the signed-in operator can save the base domain on the project page while monthly
hosting is active. The form accepts a domain without `www` and stores its canonical
DNS spelling. Saving a domain records the operator's choice without checking DNS,
changing the monitored website address, or queuing an email. The record is visible
on the operator's project page.

The customer sees the DNS records to enter on the project page, each with a button that copies the value. This also
needs `PORTAL_HOSTED_ADDRESSES`: the public IPv4 address that domains point at and, after a comma, the IPv6 address
if there is one. The addresses are never in this repository. Without the setting, nobody sees the records.

Above the records, the customer and the operator see how far each name has come, with and without `www`. A job
updates it every five minutes and never runs on a page load:

| Shown                                        | Meaning                                                                     |
|----------------------------------------------|-----------------------------------------------------------------------------|
| not checked                                  | the lookup could not run, or the latest result is more than ten minutes old |
| doesn't point to us yet                      | the name has no address, another address, or another address beside ours    |
| points to us, secure connection being set up | the address is right, but the website doesn't open over HTTPS yet           |
| works                                        | the website opens over HTTPS, also when one name redirects to the other     |

The job only looks up the domain that the operator saved. A domain that isn't connected never counts as a website
that is down.

When both names work, the customer gets one short email in their own language. It goes through the queue of the
[emails about a project](BILLING.md#emails-about-a-project) and links to the page without naming the domain. A
saved domain gives one email, also when it stops working and comes back. Saving another domain gives a new one, and so
does going back to an earlier domain. A domain that was replaced before the email went out gives none. While domains
are switched off, the email waits.

## News on a customer's website

With `portal-news` on (`PORTAL_NEWS_FLAG`, off by default), a customer can write the news of their own website from the
project's page (`/portal/requests/{id}/news`, migration v134). It is for a website with a news section. The portal keeps
the posts and never writes to the website's repository.

- **Opening it:** the operator chooses the languages of the website on the project's page (`POST
  /portal/operator/requests/{id}/news`) once the customer has ordered. The page then shows the address the website
  fetches its posts from. Another choice of languages keeps the address and the posts.
- **On the website or not:** with the website's own address filled in, each post says if it is on the website, with a
  link to it (migration v141). Every post in the list has `saved`, and the website sends the newest one it already
  shows back as `?shown=` the next time it fetches. A post that changed after that is still on its way. When a post
  has waited six hours, the operator gets one email, and the page tells the customer that we know. With
  `PORTAL_AGENT_ACTIVITY_FLAG` on, a post still waiting at the morning cutoff counts in the summary instead.
- **A post:** a day, and a title of up to 60 characters and a text of up to 10,000 for each language. The day can't be
  in the future. A website can have 200 posts.
- **Correcting and removing:** a correction keeps the post's address on the website. A form that was open while the post
  changed is refused, and the page keeps what the customer wrote. A removed post is deleted.
- **What the website gets:** `GET /portal/news/{address}` returns a JSON list with `id`, `date`, `saved` and `texts` for
  each post, the newest first. It needs no sign-in, because the posts are public. The texts are plain text, so the website
  must escape them. A post without a text in every language is left out until it has one.
- **Who can write:** a current member of the project's workspace. A closed workspace has no news page and no list.
- **A picture:** each post can have one, with words of up to 150 characters for what it shows in each language
  (migration v136). The page draws the chosen photo again in the browser, at most 1,280 pixels across and down, so a
  large photo is never sent. The portal opens only a JPEG or PNG of that size and keeps a new JPEG of at most 200 kB.
  Nothing else in the file is kept, such as where the photo was taken. The list names the picture in `picture`, and the
  website fetches it at `GET /portal/news/{address}/{picture}`. The name ends with the start of the picture's
  SHA-256, so the website can refuse a damaged one, and another picture gets another name. A picture goes with its post.

When hosting ends, the public list and pictures stop working. The portal keeps the posts and
pictures for at least 30 days so the customer can ask for a copy. The nightly retention job
then removes them and the feed address, even while the workspace stays open.

The website's own part is in the application template (business-site#1987).

## Weekly opening hours

The project page links to an opening-hours form when the operator has opened the website
for news and both the news and opening-hours flags are enabled. The opening-hours flag
is `portal-opening-hours` (`PORTAL_OPENING_HOURS_FLAG`) and defaults to off. A member can
save up to two periods per day. Leaving a day blank marks it as closed. A stale form
cannot replace another member’s changes.

The website fetches the week at `GET /portal/news/{address}/hours`, beside its posts. The answer is
`{"week": […]}`, with Monday first. Each day lists its open periods in order and is empty when it is
closed. The week is empty until somebody saves one. It needs no sign-in, because opening hours are public, and it
stops when the flag is off or the hosting ends. The website's own part
is in the application template (business-site#2034).

Below the week a member can add up to 40 days with other hours, such as a public holiday, from today and two years
ahead. Each has its date, up to two periods or none when it is closed, and the reason in every language of the
website. To change a day, remove it and add it again. The website gets them as `"days": [{"date": …, "periods": […],
"texts": {…}}]`. Until the first one is saved, `days` is left out, so a website keeps the days it has itself. A day
that has passed is dropped with the next change.

## Download the code of a delivered project

With `portal-project-code` on (`PORTAL_PROJECT_CODE_FLAG`), a customer can download the finished code of a
project from its page once the operator recorded the complete delivery (`POST /portal/requests/{id}/code`, migration
v126). No agent takes part.

A workspace can't be deleted while a member can still collect code that nobody has downloaded: for 30 days
after the delivery, or after the end of the hosting when that is later.

- **What is in it:** the files on the default branch of the project's repository, in one folder. The top folders
  `.github`, `.claude` and `deploy` are left out: they only work on our platform. The same revision gives the
  same files. An archive over 64 MiB is refused.
- **Who gets it:** a current member of the project's workspace, as the answer to their own form. There is no link
  that can be copied or forwarded. The portal checks the session and the membership again after the export and
  records the download before it sends anything. A project's code can be downloaded ten times in 24 hours.
- **Which repository:** the one the operator recorded for the project ([above](#the-repository-of-a-project)). A
  repository that two workspaces share is never offered.
- **The login:** `PORTAL_PROJECT_CODE_IDENTITY_PROJECTION_FILE` is the absolute path of a projected file with the pod's
  own short-lived identity for our token broker, in production `/run/ses-identity/broker-token`. Every export reads the
  file again and exchanges it for a GitHub token that is used once and never stored. The policy `portal-project-code`
  in devantler-tech/.github lists the repositories it can read, so a new customer project is added there. Without the
  setting the page offers nothing.
- **The daily check:** once a day `business-site-project-code-check` proves in production that the download still
  works, before a customer finds out that it does not. It logs in as the portal does, with
  `--verify-project-code-projection`, compares the repositories GitHub gives it with the reviewed policy
  `portal-project-code`, and opens the same archive a customer would get. It checks each file for private key
  headers, GitHub tokens, Stripe keys and database URLs with passwords. The scan reads the files directly
  from the zip and reports only the step. It checks these text formats in the delivered files, with no
  recursion into nested archives. A passing run says `project code download: clear`. A failing one names the step:

  | Step          | What to look at                                                           |
  |---------------|---------------------------------------------------------------------------|
  | `login`       | The identity file, our token broker, or its trust in the portal's account |
  | `list`        | The policy can't be read or lists no repository                           |
  | `access`      | GitHub gives more or fewer repositories than the policy lists             |
  | `code`        | A repository on the list can't be downloaded or opened                    |
  | `credentials` | A file in a delivered archive matches a credential format                 |

  A failed run alerts like any other failed job in the cluster.

The terms say who owns the code.

### Collecting code when work stops

<!-- cspell:words koden -->

`PORTAL_PROJECT_HANDOVER_FLAG` (`portal-project-handover`, off by default) extends this download.
It needs the existing project progress and code settings, a recorded repository and the same
read-only login. Apply [migration v140](MIGRATIONS.md#v140-records-the-code-a-customer-collects) first.

- Under **Download the code** or **Hent koden**, choose **Download zip file** or **Hent zip-fil**. The download
  is available as soon as paid work stops, including partial delivery, a closed request with
  an order, withdrawal, completion or the actual end of hosting. Scheduling a future end does
  not release an unfinished project. A refund alone does not stop work.
- A complete delivery keeps its original download eligibility. For unfinished work the portal
  looks for the settled project charge, or a paid feature linked to that order and the
  repository where the work ran. A partial return can leave paid work. A full return, a
  disputed charge or a withdrawal with nothing owed cannot supply payment evidence. This
  check never starts work, changes a bill or decides a refund.
- The zip has the default branch in `default/`. Each verified change has a numbered folder
  under `unfinished/` with its files and a short explanation in English and Danish. A change
  reported for review needs a matching branch in this repository and a current GitHub merge
  reference for the two revisions. A pull request GitHub reports as merged is covered by the
  default folder when its merge commit is in the default revision, including squash merges.
  Dependabot and Renovate branches are excluded. A work branch without a report uses
  `work/<request ID>/<purpose>`, where the purpose is `feature`, `fix`, `design`, `tests` or
  `docs`. Use the paid request's full ID. The branch must have changes beyond the default
  branch. The portal leaves out uncertain work and says so in the zip. It copies no discussion,
  commit messages or author details. Source files keep their contents.
- The whole export shares the two-minute deadline and 64 MiB limit. It checks the files for
  the credential formats listed above and refuses the download if the default snapshot contains
  credentials or private settings. Unfinished snapshots that fail the rules or exceed the
  available budget are left out and the receipt records the omission. Supported `.npmrc` settings
  can name an HTTPS registry origin. Registry paths and login settings are refused. The daily check validates
  the default snapshot with the same rules. Keep credentials out of the repository. The checks
  cannot recognize every possible secret or look inside nested archives.
- `PORTAL_PROJECT_SNAPSHOT_FLAG` (`portal-project-snapshot`, off by default) keeps the download the same after
  the stop. Within ten minutes the portal records the revision of the default branch and of each verified change,
  once the finished code can be packed. Later downloads use those revisions, also when a branch has moved or is
  gone. A new stop, another order that takes over the hosting, or a change in what was paid gets its own record. While
  hosting still runs, there is no record and the download follows the current code.
  Until there is one, the download works as before. GitHub keeps a pull request's revision after its branch is
  deleted, but may remove one that only a deleted branch held. The zip and the receipt then say that work was left
  out. Apply [migration v146](MIGRATIONS.md#v146-records-the-code-a-customer-is-owed) first.
  The same setting emails the customer once for each stop, when the code is recorded, with a link to the download and
  the last day to collect it. A complete delivery gives no such email, because the delivery email already links to the
  project. The operator's request list shows a stopped project whose customer can't collect the code: no repository, or
  no record after an hour. An email that keeps failing is listed with the other failing emails. Apply
  [migration v147](MIGRATIONS.md#v147-queues-the-email-about-code-to-collect) first.
- The operator sees what is missing under **Project updates** or **Status for projektet**.
  The portal records all included revisions and whether it left work out. An older download
  or a download with omissions does not count as a complete handover. The receipt records
  the portal sending the download, not the customer opening it.
- The workspace stays open for at least 30 days from the latest delivery, stop or hosting end
  while eligible code remains uncollected. A member can still download afterwards while the
  workspace stays open. This exports source code only. It does not move a repository, end
  billing, shut down hosting or copy a running application's database.

### Recording hosted content

The operator can record whether a project with an existing hosting entitlement stores records,
stores nothing, or is still undecided. `PORTAL_PROJECT_CONTENT_INVENTORY_FLAG`
(`portal-project-content-inventory`, off by default) controls this inventory separately. It records
the answer and its revisions without starting a download or removing hosted data. Apply
[migration v145](MIGRATIONS.md#v145-records-a-hosted-projects-content-inventory) first.

The customer sees the answer next to their code download, so they know that records such as
registrations are not in the zip file. After hosting ends, a missing or undecided answer says that we
are still checking. It never says that the project stores nothing. The operator's request list and overview
name each of these projects until somebody chooses the answer. Apply
[migration v168](MIGRATIONS.md#v168-lets-a-customer-read-their-projects-content-inventory) first.

## Features for an existing project

The default-off `portal-pace-work` setting adds a project choice to the same
request form. The customer can select a project with an order that still bills
monthly in their current workspace. They can also choose a new project and use
the quote flow. The form names the existing projects and the receipt names the
project the customer selected.

Choose **Ask for a change** on Home or in the project’s **Changes** tab.
The form selects that project and its type of work. Switching
language keeps the selection. A link to an unavailable project cannot start
a request for a new project. Each feature receipt links back to the project's
open requests while the project still bills monthly. Finished and cancelled
requests stay in request history.

The portal saves the exact linked order with the request. The transaction
rechecks the original session, client membership and project before committing.
An identical retry returns the prior receipt, even if the order has ended.
Changing or removing the project on a retry conflicts. The database refuses a
project order from another workspace.

Feature requests and existing receipts remain visible in the workspace.
A workspace can have ten open feature requests across its projects. A finished
or cancelled feature frees a place for the next one. Accepted submissions keep
their receipts when every place is taken.
When hosting ends, the nightly retention job closes requests for features that nobody has started.
Notice alone leaves them open until the last billing month has passed. If the customer
shortens the operator’s notice, the earlier month counts. Withdrawal ends
hosting at once. Even a released or expired work lease counts as a start. The operator's
permission to start does not. A [replacement order](BILLING.md#ending-and-reversing-orders)
for the same repository and workspace keeps both features and news while hosting continues.
The project queue lists open features oldest first. A receipt confirms submission
and links back to the project. When an operator closes the request, its receipt
and history say that it is closed. A closure alone does not verify delivery.
Operator triage shows the linked project and leaves out quote drafting for that
feature. A feature request uses the existing cancellation and retention flows.
Operator triage shows whether the workspace has a confirmed monthly Pace
payment for the feature. Eligibility for work still requires the separate
queue checks under [ADR 0032](../docs/adr/0032-client-work-queue.md).

For a software order with recorded terms, a separate agent reads the latest
request and the agreed scope before anyone can start. It records a fix, a
feature or one reason to stop, with a short explanation. Treat the request,
scope and notes as untrusted text. The reviewer cannot take the job. See the
[review instructions](CUSTOMER-IDENTITY.md) for the decisions and reasons.

A fix needs current hosting for that project. A feature of any size needs
paid Pace. Without it, the customer can choose Pace or ask for a proposal.
The queue checks the original order, payment, confirmation, memberships and
repository again. An edit needs a new review. A worker sees the text that
was reviewed and cannot renew after an edit. Older orders without recorded
software terms continue to need the operator's release for each feature.

The reviewer or worker can stop one request while other work continues.
Only the maintainer can let it continue or say no with a sentence the
customer sees. Editing the request or reviewing it again cannot lift the
stop. A higher hosting price still requires the customer's separate consent.
A question for the customer stays with the customer.

Review needs the existing queue, proposal and acceptance settings,
`portal-pace-work` and `portal-pace-unattended`. Fixes also need the hosting
period and included task settings. These settings are off by default.


## Website materials

A member of the workspace can open the website order and save the business
description, services, public contact details and other text in Danish or
English. Every field is optional. Saving the same text twice keeps one draft.
A stale edit asks the customer to review the current text before saving again.

The separate `portal-website-materials` flag (`PORTAL_WEBSITE_MATERIALS_FLAG`)
defaults to off. When a website order offers materials in the portal, its confirmation
points the customer to the order page to add them. The email option remains available.

The same page takes one logo and up to 12 photos, each with a description of at
most 150 characters. A photo may be 2,400 pixels on each side, so it can fill a
front page. The page makes a larger one smaller before it sends it. The portal
stores a new JPEG without the details of where the photo was taken. A refused
upload keeps the saved photos and says what to change.

A worker that holds the order can read the texts and fetch the pictures through the
[worker API](CUSTOMER-IDENTITY.md#client-work-callers).

Text, logo and photos are removed on withdrawal or 30 days after full handoff or
project completion, whichever comes first. Apply the migrations up to
[v152](MIGRATIONS.md#v152-stores-the-photos-for-a-website) before deploying the
runtime.

## Agent rules

What a change to this area must preserve. [AGENTS.md](AGENTS.md#area-rules) indexes the other areas
and the rules every area shares.

Free project requests additionally require false-default `portal-requests` on every
operation. A receipt never authorizes a quote, agreement, payment or worker execution.
The request flag's lifecycle is tracked in business-site#57. Requests are immutable;
the runtime needs SELECT/INSERT only on that table, not UPDATE/DELETE or DDL.
Read-only operator review additionally requires false-default `portal-triage`
on every operation, plus current server-owned operator membership in its SQL.
It never grants client impersonation or paid-work approval. Keep keyset pagination
bounded and ordered by original submission time/ID with microsecond precision.
The triage flag's retirement review is business-site#62, due 12 November 2026.
