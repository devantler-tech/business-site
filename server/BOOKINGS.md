# Private appointment availability

The portal calculates availability for a free 30-minute introduction, records the reservation in
PostgreSQL and verifies the event in a dedicated Stalwart calendar. An explicit production
configuration and independent feature settings are required. The booking keeps its own place in the
client portal, separate from project requests and offers.

The picker shows a Monday-to-Sunday calendar with the available start times
for each day. A week link works while any part of that week is within the booking
window. The calendar selects the first day with bookable times. Choosing a date
within the window keeps that date selected.

## Operator policy

The booking window is Monday–Friday, 16:30–21:00, and Saturday–Sunday, 09:00–21:00,
in **Europe/Copenhagen**. The entire appointment must fit inside the window and
be free in Stalwart and each configured personal calendar. Dated openings can narrow the window. Dated closures take
precedence over both the ordinary window and dated openings.

The policy is disabled by default. Slot spacing, lead time, before/after buffers, weekly meeting-time
capacity and cancellation terms come from the operator. The operator must supply
the policy, including a cancellation-terms version. Optional-duration pointers distinguish an
explicit zero from a missing choice. Durations use whole minutes. The caller must supply the
meeting duration authorized for the particular introduction or accepted fixed quote. Synthetic
test values are not approved business terms. The first consultation is free; paid work uses fixed
quotes, with no hourly rate.

Weekly capacity counts elapsed meeting time within each Copenhagen Monday-to-Monday week,
including commitments outside the displayed search range. Calendar conflicts additionally include
the candidate's before/after buffers. Portal commitments include their own buffers too, so both
appointments' preparation/recovery time is protected. Buffers may extend beyond the customer
window; the meeting itself cannot. A changed policy applies conservatively to existing commitments.

Searches are bounded to 31 elapsed days, with at most 4,096 calendar intervals and 4,096 portal
commitments. Explicit openings and closures are each bounded to 366 dates. These are resource
bounds, not a promise to offer that much work. Missing zone information denies availability;
the package embeds Go's timezone data for restricted runtime images. Boundaries in a missing or
repeated DST hour close that date rather than silently choosing an offset. The weekly windows
follow local wall time through daylight-saving changes.

## Availability inputs and privacy

`BusyProvider` is deliberately limited to a bounded interval query returning busy intervals and
coverage, completeness and freshness evidence. Stalwart expands the selected principal's events
through `Principal/getAvailability` with `showDetails` disabled. The portal accepts only intervals.
Provider and permission failures return a generic unavailable result. [JMAP calendar availability](https://datatracker.ietf.org/doc/html/draft-ietf-jmap-calendars-36#section-2.2)

`Available` requires a complete calendar snapshot covering the search and candidate buffers,
observed no more than 30 seconds ago and never in the future. It also requires complete durable
commitment coverage: every whole Copenhagen week touched by the search, extended at both ends
by the sum of the before/after buffers. The database query must include meetings overlapping that
coverage, even when they start outside it. A partial page cannot prove remaining weekly capacity.
Intervals are half-open: an event ending at a meeting's unbuffered start does not conflict.
Busy intervals may be unsorted or overlap; calculation preserves the caller's input.

Only the service constructs these inputs. Browser fields cannot attest coverage, completeness,
client identity, duration, eligibility or funding. Candidate slots are advisory: another request
or external event can change availability immediately. Before offering a future HTTP operation,
the service must evaluate its independent false-default OpenFeature gates and current membership.
The policy's enabled field alone grants neither of those authorities.

## Sequential delivery and evidence gates

| Child                                                              | Boundary                                                     | Required evidence                                                                                                                                      |
|--------------------------------------------------------------------|--------------------------------------------------------------|--------------------------------------------------------------------------------------------------------------------------------------------------------|
| [#656](https://github.com/devantler-tech/business-site/issues/656) | Internal policy and availability                             | Focused real policy tests, default-off/incomplete-state refusals and DST/buffer/capacity controls                                                      |
| [#657](https://github.com/devantler-tech/business-site/issues/657) | Durable reservations and introductory entitlement            | Real PostgreSQL overlap races, expiry/retry/restart, stable client IDs, one free entitlement, final conflict checks and current paid-service authority |
| [#658](https://github.com/devantler-tech/business-site/issues/658) | Private Stalwart availability and owned-event reconciliation | Native provider proof, interval-only reads, conditional writes, ambiguous failures and owned-only cancellation                                         |
| [#659](https://github.com/devantler-tech/business-site/issues/659) | Native EN/DA customer/operator journeys                      | Session/CSRF/current-membership isolation, honest states, mobile/keyboard/appearance, two synthetic clients, deployment and recovery                   |

The selected direction builds the small portal-specific policy and state machine in the existing
Go/PostgreSQL application, reusing calendar protocol libraries through the narrow interface.
A client-bound reservation ID and its append-only revisions are stored by migration v34,
after the shared service contract. The private hold writer serializes changes to the
single booking calendar. It re-reads the latest revision after obtaining the lock and
uses database time to exclude expired holds. Dual attempts for the same time can retain
one provisional hold. The booking service must also apply provider availability,
buffers, weekly capacity and current authority before confirming an appointment.
A second booking application would introduce another identity, business-state and presentation
boundary. No new service, subscription or paid enrollment is selected. The maintained MIT
[go-webdav CalDAV package](https://pkg.go.dev/github.com/emersion/go-webdav/caldav) supplies the
conditional event writes. Stalwart supplies availability and recurrence expansion through JMAP.

Owned-event observation uses a dedicated collection selected from the configured calendars.
It reads one resource using a server-generated key and checks the event's identity, stored
interval, revision and strong ETag. Creation submits one conditional write only after observing
absence. A conditional write is confirmed by reading back the exact event and its version.
A verified mismatch in the resource or its version signals a conflict that requires
operator resolution. A provider failure, invalid validator or unchanged prior revision
after a write leaves the outcome unconfirmed. These results carry no provider content.
Synthetic tests exercise the paths while private provider setup remains separate.
When a destination binding is supplied, the first booking confirmation records
one calendar creation intent in the same database transaction. The record keeps
an independent event key, the confirmed slot revision and a binding captured
from the normalized HTTPS host, selected collection and configured credential
account. Recording an intent makes no provider request.
A reconciler submits the saved event identity for a confirmed introduction or
fixed-quote consultation. It checks the exact reservation again before
recording a match or conflict. For a consultation it also verifies settled
funding before and after the provider call. A cancellation, withdrawal or
funding reversal stops new creation attempts and leaves the identity available
for event cleanup. An interrupted readback can use the original identity again.
An explicitly cancelled introduction with a successful creation observation
can be reconciled using that saved event version. If the creation attempt was
unconfirmed, the worker reads its original resource before cleanup. A matching
event supplies the version for conditional removal. A conflict is recorded
without removal. Absence after an unconfirmed write or an unavailable provider
leaves cleanup pending.
Workers hold a per-reservation lock from the first check through the provider
call and observation commit. Before a first write, the worker takes a fresh
availability reading and records a conflict if the slot became busy. A transient
read failure leaves the first write available for retry. Once prepared, the write
happens outside the database transaction. A lost connection can leave a write unresolved. Cleanup still needs to
account for that possibility before treating provider absence as final.
Retries carry that same binding across restarts and later revisions. Moving the
calendar or changing accounts requires operator resolution. Rotating the same
account's password preserves the binding, and each request still uses the
current credential. The binding and provider validator stay in private records.
[CalDAV object resources](https://www.rfc-editor.org/rfc/rfc4791#section-5.3)
[HTTP entity tags](https://www.rfc-editor.org/rfc/rfc9110.html#name-etag)
[Pinned CalDAV client](https://pkg.go.dev/github.com/emersion/go-webdav@v0.8.0/caldav)

## Stalwart connection

Select a dedicated service account and give it free/busy access only to the operator's approved
calendar. Use a collection owned by the service account for appointment events and subscribe the
operator to that collection. Select a short busy marker in the past on the approved calendar, with
no personal details in the marker. Stalwart can return an empty list after access is revoked, so
the portal checks that marker in the same JMAP request as every availability read. Removing the
marker or the grant closes availability until the connection is restored. The portal does not
offer the marker as an appointment. [Stalwart availability implementation](https://github.com/stalwartlabs/stalwart/blob/v0.16.27/crates/jmap/src/principal/availability.rs)

`PORTAL_STALWART_BOOKING_PROJECTION_FILE` names the confined production JSON projection. Keep the
service account credential in that projection. `version` is `1`. `origin` is the Stalwart HTTPS
origin, `ownedCalendar` is its dedicated CalDAV collection path, `accountId` and `principalId` are
the distinct JMAP identifiers, and `username` and `password` are the service account credential.
Set `accessProofStart` and `accessProofEnd` to the marker's UTC timestamps. The marker must be in the
past and last between one and 30 minutes.

Supply `policy.horizonDays`, `slotStepMinutes`, `weeklyCapacityMinutes`, `leadMinutes`,
`bufferBeforeMinutes`, `bufferAfterMinutes`, `cancellationMinutes` and `cancellationTermsVersion`.
`policy.closedDates` and `policy.openings` are optional local-date restrictions. An opening has
`date`, `startMinute` and `endMinute`, with the minutes counted from midnight in Copenhagen.
Restart the portal to rotate the projection. If the file cannot be read or validated at startup,
sign-in and appointment history stay available. New introductory bookings and calendar
reconciliation resume after a restart with a valid projection. Before activation, verify a known
busy interval, proper refusal after revocation, and a create and cancellation in the dedicated calendar.

Run the signed runtime with only `--verify-stalwart-calendar-projection /path/to/stalwart.json`
for the initial connection check. The confined JSON contains the Stalwart connection fields
from the booking projection, from `origin` through `accessProofEnd`. The check reads the
known busy interval, creates one private test event for that past interval in the dedicated
calendar, then removes the matching event and confirms its absence. Keep the connection and
marker fixed until cleanup is confirmed. The command reports a generic result.

### Personal calendar availability

Use version `3` for one iCloud calendar and one Google calendar alongside
Stalwart. Use version `2` for two distinct iCloud calendars alongside Stalwart.
The `personalAvailability` object contains the delegated Apple Account's
`username` and `password`. Each entry in `calendars` contains its CalDAV HTTPS
`origin` and exact collection path `collection`. Use a dedicated account with
private read-only shares for the approved calendars.

Version `3` also requires `googleAvailability.calendarId` and
`googleAvailability.serviceAccount` (the JSON key object). Enable the Google
Calendar API in the owner's Google Cloud project. Use a dedicated service
account with no project roles or domain-wide delegation, and grant it
**See only free/busy (hide details)** on the one selected calendar. Use the
Calendar ID under **Integrate calendar**. Keep the calendar identifiers and
credentials in private secret storage. The production portal reads them
through its protected projection. Google requests use the availability
scope and the fixed Google OAuth and Calendar API hosts.
[Google Calendar sharing](https://developers.google.com/workspace/calendar/api/concepts/sharing)
[Google Calendar API scopes](https://developers.google.com/workspace/calendar/api/auth)

The portal requests free/busy periods from Google. For iCloud it reads resource
paths and versions from the single selected collection without a date filter,
then asks iCloud to expand those resources for the booking window and return
only timing and busy-status fields. A moved occurrence can otherwise disappear
from an iCloud date-filtered resource list. A second collection sync must show
no changes during the read, and every timing response must match its original
resource version. An empty inventory, a truncated listing or an unresolved
event time makes availability unavailable. A selected iCloud calendar must
contain a busy marker so a successful empty listing cannot imply access.
[WebDAV collection synchronization](https://www.rfc-editor.org/rfc/rfc6578#section-3.2)
[CalDAV recurrence expansion](https://www.rfc-editor.org/rfc/rfc4791#section-9.6.5)

The portal keeps the source response in memory during the check and exposes
only busy intervals to the booking calculation. Customers get no calendar
source labels or event data. Missing, stale, malformed or incomplete results
from any source prevent booking. The worker checks the same sources again
before its first write to the dedicated Stalwart collection.
[Google free/busy query](https://developers.google.com/workspace/calendar/api/v3/reference/freebusy/query)

For an initial Google access check, run the signed production runtime with
`--verify-google-calendar-projection /path/to/google-calendar.json`. Provide
only that option. The confined JSON contains `calendarId` and
`serviceAccount`, the contents of the mixed booking projection's
`googleAvailability` object. The command checks a fifteen-minute window and
prints only a success receipt to standard output. Booking can stay closed
during this check.

For an initial iCloud access check, pass only
`--verify-icloud-calendar-projection /path/to/icloud-calendar.json` to the signed runtime.
In the confined file, use `personalAvailability` with exactly one calendar and add
`busyStart` and `busyEnd` for a known past busy interval lasting 1 to 30 minutes.
Supply both timestamps in RFC 3339 to the second. Use a marker with no personal
details. The checker expands only the timing fields around that interval and prints a
generic success receipt only if the expected interval is present. Use the same
collection and delegated account as the booking projection.

For the iCloud booking acceptance check, pass only
`--verify-icloud-calendar-acceptance-projection /path/to/icloud-calendar.json`.
Keep the existing `personalAvailability`, `busyStart` and `busyEnd` fields,
and add two known past markers under `movedOccurrence` and `allDay`. Each
has `start` and `end` timestamps in RFC 3339 to the second. Use 1 to 30
minutes for the ordinary event and the moved occurrence. The all-day interval covers one
Copenhagen calendar day from midnight to the next midnight, including days
affected by daylight saving. Leave a free minute at each marker boundary and
keep the verification windows disjoint so a different busy period cannot
stand in for a marker. The signed runtime returns a single receipt after
checking all three intervals.

On failure, both checks can identify the stage that stopped verification.
These diagnostics omit file paths, credentials, calendar identifiers, provider
responses and event details.

Before opening production booking, verify delegated access and supported
availability for both selected personal calendars. Check a known
recurring busy interval, an occurrence moved from another date, an all-day busy interval
and refusal when either share is revoked. Confirm a slot stays closed after
a new conflict appears and an unaffected check can write and cancel a
test booking in Stalwart. Keep self-booking disabled until the checks pass.

The operator's client preview uses the same slot picker. Its fictional calendar confirms
the appointment in the same transaction as the reservation, in the separate preview store.

The internal paid appointment order binds the original client, accepted fixed quote and exact held
revision. Its English or Danish agreement email includes the requested interval and the quoted
appointment terms. Confirmation requires the current acceptance, full settled funding, sender
acceptance of that agreement and a fresh calendar check. A committed appointment still counts
toward capacity after the provisional hold expires. A refund or dispute blocks another confirmation
attempt. The paid appointment flag defaults off. While it is on, the calendar worker also reconciles
confirmed consultations. The customer journey and recovery for an expired hold with a payment remain
part of the activation work.

## Customer appointment history

The free introduction picker groups the week's available start times by day.
Customers can select any offered time or open a single date from the week
navigation. Both views submit the same reservation form and recheck availability
before a time is held.

Appointment history shows confirmed and cancelled introductory
calls and recorded fixed-quote consultations for the signed-in customer's
workspace. Consultations appear only after the exact held slot is committed
as the appointment order's durable fulfillment. The history displays Copenhagen
time, shows upcoming appointments first and keeps past and cancelled appointments
under an expandable history section. The portal rechecks the original session
before releasing the page. Production uses the independently
default-off `PORTAL_APPOINTMENT_HISTORY_FLAG` and `PORTAL_APPOINTMENT_BOOKING_FLAG` settings.
The separate `portal-appointment-cancellation` switch enables the client form
for an active free introduction until its recorded cancellation deadline.
The form confirms the exact reservation revision and returns to appointment
history. The portal keeps the original meeting and records the cancellation
once. Paid consultation changes still need operator handling.

## Calendar conflicts in the operator workspace

The calendar conflicts page shows recorded conflicts with the scheduled time,
appointment type and workspace display name. A current human operator session
and a successful audit record are required. The
production `PORTAL_CALENDAR_CONFLICTS_FLAG` defaults off.
