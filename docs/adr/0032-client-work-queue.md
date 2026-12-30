# 0032: The client-work queue

- Status: Accepted, 29 November 2026 (maintainer direction). Amended 30 December 2026:
  [one approval for a customer's project](#amendment-of-30-december-2026-one-approval-for-a-customers-project).
  The remaining [working defaults](#working-defaults) are not yet confirmed by the maintainer.
- Scope: #20, #661, #663, #664, #889 and #890, under #814
- Builds on: [0018](0018-durable-membership-incarnations.md),
  [0024](0024-included-maintenance-authorization.md) and [0030](0030-numina-first-billing.md)
- Replaces: the strict oldest-first order in #661

## Context

Customers buy three things: a project, hosting that includes maintenance, and a pace for ongoing
features. Agents must pick up that work by themselves. There is one worker and few customers.

The maintainer decided:

- Slow, Medium and Fast Pace cost DKK 500, 1,500 and 3,000 a month, VAT included. A higher pace is
  served first, and nobody is promised a deadline.
- The automatic queue is part of the launch.
- The prices stand on one condition: "we would have to monitor to ensure it stays profitable, and
  cannot be abused".

The portal already has the parts that keep two workers apart: one lease slot with a rising fence,
lease windows that cannot overlap, and a queue revision that every eligibility change advances when
it commits. It also has the authority for paid projects
([`server/WORK-APPROVALS.md`](../../server/WORK-APPROVALS.md)) and for included fixes (ADR 0024).
It has no order, no way to call a lease, no pace authority and no worker.

## Decision

### Three classes, each with one authority

| Class        | May be worked on when                                                                                                                                | Judged by                                                                                          | Ends by                                                                              |
|--------------|------------------------------------------------------------------------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------------------|--------------------------------------------------------------------------------------|
| Paid project | The current operator approval is valid: exact agreement, settled first charge, memberships, early start or the end of the 14 days, confirmation sent | `inspectWorkEligibility`                                                                           | Closure, completion, revocation, a newer approval or 168 hours                       |
| Included fix | The operator's task decision is valid under its hosting period                                                                                       | `portal_maintenance_authority`                                                                     | Revocation, a replaced or ended period, a membership change or the operator's finish |
| Pace feature | The customer's pace is paid and the project's order still bills monthly                                                                              | one new SQL function, `portal_pace_funding`, with the existing withdrawal and confirmation readers | Closure or the operator's finish                                                     |

- Every class also needs an open workspace, a repository the operator recorded for the project, and
  an item that is not held, ready or finished.
- The customer says whether a request is a feature of a project or something new. That label can
  only spend the customer's own pace. It never makes a fix.
- A feature needs no quote and no approval because of its size. If it would raise the hosting
  price, it is held until the customer has ordered the new total. Other work continues meanwhile.
- Hosting alone makes fixes eligible, never features.
- An unreadable fact fails the whole selection. It is never skipped as if it were known to be false.

### One order

The worker never picks. It asks for work, and the server takes the first item of one ordered list.
One pure Go function, `orderWork`, is the only place that orders work. Every page and the worker API
read its result.

First, each customer has at most one feature in the list: the started one, or else the oldest. A
held or ready feature does not block the customer's next one. Then the ranks:

1. **Included fixes**, oldest decision first. The operator admits each one.
2. **Seven days without a turn:** any project, and any feature within its allowance. Longest wait
   first.
3. **Features within the month's allowance:** Fast, then Medium, then Slow. Within each pace,
   started features come first, then new ones. Each group is oldest first.
4. **Paid projects**, oldest first.
5. **Features past the allowance:** started before new, then Fast, Medium, Slow, oldest first.

Ties end on request ID by byte order, then task ID.

- The wait starts at the latest of: the request was sent, the project's first approval, the pace was
  first paid without a break, a hold was lifted, or the item's last turn ended. Seven days are 168
  elapsed hours.
- Rank 5 is served only when the other ranks are empty. A started feature goes before new ones
  there, but not before customers who are within their allowance. Months follow Copenhagen time, and
  on the 1st the allowance is new.
- A newly eligible item never interrupts a turn.
- A customer with a pace may have ten open features. Every other hosting customer keeps one open
  request, and features do not count against it.

### Lease and turn

- A lease is one 30-minute window for one item of one class. It stays immutable and is released once.
- Renewing releases the window and takes the next one, with a new fence, in one transaction. Every
  check of the class runs again. The next window copies its item, authority, repository and turn from
  the window it follows. The caller names none of them, and a project's newer approval or another
  repository ends the turn instead.
- A turn is at most four hours, counted from its first window, and no window reaches past it. The
  item then competes again. Once a pace's allowance is enforced, its turn also ends with what is left
  of it.
- A claim names the queue revision and the last issued fence that its selection was read at. The
  revision covers every fact about an item, and the fence covers a turn that came and went without
  an event. Either one having moved makes the selection again, at most three times in one call.
- The worker renews just before every push, pull request or other effect. An active window is not
  cut by a refund, a withdrawal, a revocation or a closure. The next renewal refuses instead. A
  customer's cancellation is a closure of every class, so the next claim and the next renewal
  refuse it too, also a fix's.
- Each writing call takes its locks in one order: the evidence (the request, the memberships, the
  charge, and the rows a lease or an event refers to), the slot, the lease, and the revision last.
  Nothing takes an evidence lock after the slot. A project that is passed over gives its evidence
  locks back first. A lease has no foreign key to the charge that pays for it, because
  that key lets a refund and a claim deadlock. The selection trigger reads the charge, and the
  revision keeps that reading true until commit.
- The lease tables stay closed to the web login. Only owner-controlled functions write them.

### Stops

One append-only event table holds notes, pauses, holds, ready, resumed and finished. Only functions
of the database owner write it, and the web login never may. Each one locks the evidence it refers
to, then the slot, and then refuses a caller who has not seen the item's latest event, so every caller
that writes an event names the last one it saw. A worker therefore cannot overwrite a hold or a finish that it has not read, and
an operator cannot lift a hold that came after the page was read. A renewal names the last event too,
so an operator's decision reaches the worker before its next effect.

Only the operator resumes or finishes, and the function checks the operator's own current
membership. A hold names one reason: the customer's answer, the operator's decision, a possibly
illegal request, a new infrastructure technology or a higher hosting price.

`ready` is the worker's claim and asks for the operator's check. An agent's word alone never
completes work.

After a verified handoff, the operator can see the time from the first recorded work start to
that handoff's recorded ready event, then from ready to verified delivery. A manual closeout can
show time to delivery when a start is recorded. Each interval comes from its own evidence.

### Worker API and grants

Four calls under the operator API, with the same dispatch, audit and contract checks: claim, current,
renew and release. The MCP adapter has the same four tools and no state, queue or rule of its own. It
does not renew by itself, because a hung worker must lose its slot.

- The grants `work.claim`, `work.current`, `work.renew` and `work.release` are their own closed
  catalogue, each listed explicitly. It has no default reads, and neither kind of machine identity
  can be given the other's grants.
- The brief holds the class, an opaque item ID, the language, the title and the customer's text
  marked as data; the accepted scope or the recorded task; the repository; the operator's
  instruction; and the notes that earlier turns left on this item, whichever worker wrote them.
- A worker can never list the queue, choose an item, a repository or its own window, see another
  customer, a contact, a price, a payment, an email or a membership, approve, quote, classify, resume
  or finish, or call another operator action. The sole exception to the ban on customer-facing
  worker text is a reviewed clarification below.
- The same key and input returns the same answer while that lease is active, and the same key with
  other input is refused. A repeated release answers the same afterwards too. The last event that the
  caller saw decides whether a call may act. It is not part of what a key is bound to, so a worker
  that lost an answer, and has read the item again since, still finds it. A call whose audit record
  cannot be written has no effect.

### Worker identity

The worker signs a short-lived token for each call with a key pair made on its own machine. The
portal holds only the public key and the exact grants, in its settings. Removing that setting
ends the worker's access. A token that fails never falls back to another identity. The Dex machine
identity stays as it is for administrative agents.

### Customer labels

Customers see fixed English and Danish labels, derived when the page is read: waiting for payment, in
the queue, in progress, we need your answer, on hold, ready for you to look at, finished. There is no
position, date, percentage, note or agent text in a progress label.

**Reviewed clarification (#2202).** With questions enabled, the worker may draft one plain
question about the request it holds, in the customer's language, up to 500 characters.
The server checks length, markup, control characters, links, email addresses, phone numbers
of seven digits or more and numbers next to a currency sign or code. It gives a reason to rewrite.
A price, a promised date, an offer or the wrong language must never pass review. An independent reviewer with a separate identity,
key and read and decision grants checks the unchanged draft against that brief. A pass publishes
it only while the same lease and authority still hold. A rewrite stays with the worker.
Only a real offer, promise, changed term or one of the eight exceptions in #2197 warrants
a reviewer stop for the maintainer.

Show the AI agent label and the option to ask for the maintainer instead. Treat both texts as
untrusted data. Pause only that work, send one reminder, and never infer an answer. After three
published questions on that item, a further attempt needs the maintainer.

On the operator's request detail, **Order to work start** measures from the recorded order to the
earlier of the first authorized project lease and the first operator update marking work in progress.
The history still counts after a lease ends. The measurement appears only when there is a start
record for the order. The customer continues to see the progress labels.

For a fixed-quote appointment the measurement uses the operator's progress update.
Free introductory bookings are recorded in appointment history.

### Profit and abuse

- Worked time is the sum of lease windows, cut at month boundaries in Copenhagen time. A window that
  was never released counts in full.
- One constant, the net DKK an agent hour must earn, gives both the monthly allowance and the floor.
  A pace's allowance is its net monthly price divided by that number. Zero means measured and not
  enforced. Changing it is a normal reviewed change.
- The allowance belongs to the customer, not the order, so ending and restarting a pace gives no
  second one. `orderWork` is the only place that enforces it. A running turn is never cut.
- The operator sees, per customer and month: the pace, its net price, agent hours, the allowance and
  the DKK earned per hour. A customer past the allowance two months in a row is marked, and the
  operator decides.
- The monthly operator report counts features marked finished in Copenhagen
  time and features still open at month end, or at the time of viewing for the
  current month. An earlier cancellation excludes a request from both counts.
- The same workspace report lists the median elapsed time and sample count for
  each measured stage. A stage belongs to the Copenhagen month in which it
  ends. The report uses the exact shared version chosen for the order, the first
  recorded work start, and the review event attached to a verified handoff.
  Stages without evidence contribute no sample. The operator's request detail
  totals completed periods marked as awaiting customer input. The monthly report
  shows their median and count in the month the project status changed.
  Delivery dates come from the applicable offer.
- The other bounds: one feature at a time per customer, ten open features, the request's length
  limit, the four-hour turn, and fixes only by the operator's decision.

### Isolation of unread pace text

The operator has read a project's text before approving it and has written a fix. Nobody has read a
pace feature, so it is untrusted input to an agent. It may run unattended only in an isolated worker:

- a fresh container per turn, holding one client repository's checkout and the adapter;
- outbound traffic only to the model provider, GitHub, the portal and the package registries;
- credentials that can only make model requests and open pull requests in that one repository, and a
  branch rule that refuses the worker's own merge;
- pull request checks that can read no secret;
- no home directory, personal credentials, cluster access or local network.

The worker is an untrusted author. Its branch is reviewed as text and runs only in CI.

### Gates

`portal-work-queue`, `portal-pace-work` and `portal-pace-unattended` are false by default and
independent of each other and of the existing gates. Each has its own production setting. A setting
grants no approval, funding or membership.

## Confirmed allowance

- An agent hour must earn 100 DKK net, so Slow, Medium and Fast get 4, 12 and 24 hours a month. The
  maintainer confirmed this on 16 December 2026 (#891), with no rollover and a review after three
  months of real numbers. The terms publish no hours: they say that a higher pace is served first
  unless a request within its share has waited seven days, and that past a used-up monthly share a
  request waits behind all other work until the 1st. `paceHourDKK` stays 0 until the release that
  publishes those terms sets it to 100.

## Working defaults

These are not yet confirmed by the maintainer. Building continues on them, and changing one does not
change the rest of this decision.

- The worker signs in with a key pair.
- Until the isolated container is proven, each pace feature waits for one click from the operator,
  who has read it. The click is not a price or size approval.
- A pace that was paid keeps working to the end of the 14th of the next month. A new pace waits for
  its first paid month, and an ended pace gets no extra days.
- The weekly approval of each paid project, the operator's decision on each fix and the click on each
  feature stay in the code until the [amendment](#amendment-of-30-december-2026-one-approval-for-a-customers-project)
  replaces them (#2198, #2199).

## Amendment of 30 December 2026: one approval for a customer's project

The maintainer decided that agents handle the work once a project is approved,
and that the operator pages help the maintainer follow it. Only a request that goes beyond what we offer
and support today, or that needs a change to infrastructure, asks for an approval (#2197).

This amendment wins where the text above or ADR 0024 says otherwise.

### What is approved once

Sharing an offer from the maintainer's own account approves the project, its scope and its price. There
is no separate approval of a customer. A customer says who they are before their first request, and the
maintainer sees it next to each request that waits (#2188). An order for exactly that offer, with its first charge settled, may be worked on until the project
is finished, cancelled, withdrawn, refunded, disputed or paused. There is no weekly approval. Every
claim and renewal still checks the evidence in the table of the three classes again.

Hosting makes a reported fault eligible, and a paid Pace makes a feature eligible, both without a
decision by the maintainer. Size is never a reason to ask.

### What always waits for the maintainer

1. A new project, and any offer that differs from the prices and terms on the
   live site. An add-on, hosting or Pace at the live price needs no approval.
2. Something we don't offer or support today.
3. Infrastructure: a new technology, service, provider or account, more server capacity than the
   project's plan, or a change outside the customer's own project. A higher hosting price also needs the
   customer's acceptance.
4. Money: a refund, a discount, or another price or term.
5. Law and people: something possibly illegal, or personal data of a kind the project does not hold.
6. Security: weakening a protection, or access to another customer's data.
7. What can't be undone: deleting a customer's data, or ending a project the customer has not ended.
8. Doubt: two agents disagree, or the same work has failed twice.

The list is not complete. An agent that meets something like it stops and asks. When an answer will be
needed again, it is added here as a rule.

### Who decides

- **Access carries the limits.** The worker reaches one customer's project. It can't change
  infrastructure, prices, payments, terms or another customer's data, whatever a request says.
- **A second agent reads each request first.** It does not do the work. It can let the request start as a
  fix or a feature within the accepted scope, or stop it with one of the reasons above.
- **An agent can only stop work.** No agent lifts a stop that waits for the maintainer.
- **The maintainer can pause** a project, a customer or all work. The next renewal then refuses.

### How work ends

A fix or a feature finishes when its checks passed, an agent that did not write it reviewed it, it is live
and a check of the live website found it. A new project also needs the customer's confirmation. Silence
is never a confirmation. Work without this evidence stays open.

### What stays

The order of the queue, the lease, the turn, the allowance, the gates and the
[isolation of unread pace text](#isolation-of-unread-pace-text) are unchanged. That isolation now
applies to every class. Nothing is switched on before a rehearsal with a project of our own (#2203).

## Alternatives

- **Strictly oldest first (#661).** A higher pace would buy nothing.
- **Pace before everything.** Projects and the slower paces could wait forever. Seven days bounds it.
- **A list the worker chooses from.** It would show other customers' work and let the worker choose.
- **Renewal as a longer lease.** Evidence would not be checked again, and the row would change.
- **A Dex client for the worker.** It needs a shared secret outside the cluster and a grant that
  covers the whole identity broker. Move to workload identity when the worker runs in the cluster.
- **Published progress text.** Agent text would need review before a customer may read it.
- **Separate allowance and floor settings.** One follows from the other.
- **Unattended pace work without isolation.** Refused.

## Consequences

- One customer's work is done at a time, in turns. A large feature takes several turns.
- A customer may wait up to a month after ordering a pace for its first paid month.
- Work that loses its authority stops within 30 minutes, and in seconds before an effect.
- A credit note made in Numina leaves no record in the portal. The operator holds or ends the work.
- Until #2198 is live, a project longer than a week needs a new approval each week.
- After a database restore the issued fence must be raised above every fence seen before it.

## Verification

Use disposable restricted-role PostgreSQL and fictional customers. Cover:

- each gate unset, false, wrong type and malformed stays off, and no setting opens another gate;
- every rank and allowance boundary one second either side, input in any order giving one order, a
  customer with ten features, and each rule shown to fail its test when it is removed;
- two workers and one claim, a claim racing each change of evidence, and the lock rules shown to
  deadlock without them;
- renewal refused after each of refund, dispute, withdrawal, revocation, expiry, closure and loss of
  membership;
- every grant alone, wrong keys and lifetimes, and text in a brief that cannot change any field;
- two customers who never see each other's work, notes or hold reasons;
- from inside the container, each forbidden reach refused, and allowed again when its rule is
  removed.

Source tests activate nothing. Each class is switched on alone, after a rehearsal with two fictional
customers on the deployed portal.
