# ADR 0038 — Pilot optional managed DNS for hosted domains

**Status** Proposed

**Date** 2026-12-31

**Issue** [#2333](https://github.com/devantler-tech/business-site/issues/2333)

## Context

A customer with a hosted project can connect their existing domain by entering the portal's
records with their DNS provider. The portal shows separate checks for the approved name and its
`www` name. A customer who wants help should be able to grant permission for those web records
without giving the operator access to email or transferring the domain. The manual connection
remains available to every customer. [Domain connection work](https://github.com/devantler-tech/business-site/issues/2166)

Delegating a dedicated subdomain gives a managed provider authority over a new subtree. It works
when a customer wants a new name such as `app.example.com` and is comfortable changing that
subdomain's name servers. It adds a delegation and a handover step for an existing website and does
not cover an existing apex together with its `www` name.

## Decision

Pilot a narrowly scoped grant in one fictional Route 53 hosted zone. The chosen records are
`A` and, when the hosting project has IPv6, `AAAA` for exactly the approved name and its
`www` name. The provider grant permits updates to those record sets only. It refuses wildcard
names, deletion, delegation, email and other record types. A dedicated zone-scoped role uses
short-lived sessions and has no broader DNS grants. The proof uses a
[fictional policy fixture](../../server/internal/identity/testdata/managed-dns-route53-policy.json).
[Route 53 record-set permissions](https://docs.aws.amazon.com/Route53/latest/DeveloperGuide/resource-record-sets-permissions.html)

1. The operator verifies the hosted project and inspects the current web records. Show the customer
   the exact names, record types, destinations, and any values that would be replaced. If a
   published name already has a conflicting record or the current values cannot be read, use the
   manual route until the operator and customer have agreed on a migration. The pilot has no
   permission to remove a conflicting record.
2. An authorized customer explicitly approves that plan and enables the scoped provider grant.
   Record the workspace, project, hosted domain revision, zone, and approved record values. Changing
   the domain, grant, or reviewed record values requires fresh approval. Recheck that the hosting
   and approval are current before each provider request. A project belonging to another workspace
   cannot use the grant, even if it supplies the same domain.
3. Apply the approved records as one batch. Record whether the provider accepted it, and let the
   existing domain check determine whether each name is connected. Show the customer the approved
   plan, the last result, and how to switch to manual management. A provider acceptance may appear
   before its records become visible to the public checker.
4. Before applying or retrying, read the current record sets. Send the batch only if the values
   still match the approved starting state. If they already match the approved result, treat the
   plan as applied. Show the manual instructions if another change conflicts or the grant has
   been withdrawn.

The estimated operator work for a routine connection is two actions, verifying the domain and
reviewing the result. The customer provisions the grant and approves the plan. A conflicting
record or unavailable grant is an exception that uses the manual path. Measure these steps in the
pilot before promising a faster connection.

### Handover and removal

Switching to manual management revokes portal approval and stops new DNS writes. Previously set
records remain in the customer's zone so the site keeps working. Show the last approved web
records and the manual connection instructions. The customer can remove the provider grant and
revoke its outstanding sessions, then edit or remove those records in Route 53 when they choose.
Let an already-submitted batch settle and show its outcome before handover. Record ownership and
cleanup stay with the customer when a grant is withdrawn or hosting ends.
[Revoking active IAM role sessions](https://docs.aws.amazon.com/IAM/latest/UserGuide/id_roles_use_revoke-sessions.html)

## Verification and follow-up

The [offline trial](../../server/internal/identity/managed_dns_trial_test.go) checks the selected
policy and approval rules with fictional records. It covers replay, project scope, changed approved
values, batches with an unapproved record, deletion, and grant withdrawal with existing web and
mail records preserved. AWS enforcement, DNS propagation and the portal screens need their own
verification.

The next implementation slice is a default-off preview for one hosted project. Reuse the saved
domain and its revision to show the proposed records and the existing manual instructions. Test
wrong-workspace access, changed domains, approval, dismissal and the manual route in both
languages. Before enabling provider writes, verify the grant and revocation behavior in a
disposable zone, with email and unrelated records in the same zone as controls.
