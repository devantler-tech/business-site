# ADR 0037 — Show the last reachability check for a hosted application

**Status** Proposed

**Date** 2026-12-31

**Issue** [#812](https://github.com/devantler-tech/business-site/issues/812)

## Context

A customer who opens a hosted project should be able to tell whether its public address
answered and when it was checked. The portal already has a [hosted-website check](../../server/REQUESTS.md#check-a-hosted-website).
An operator records the HTTPS address of a project with active hosting. The worker checks that
address every five minutes and uses the address revision when saving results. The project detail
shows the result and the customer home can link to the address.

The check observes a single response from the platform's network. An answer proves reachability
for that attempt. Sign-in, data, background jobs and availability over time need their own
evidence. A failed request can also come from the network path used by the checker.

## Decision

Use the existing check and project detail for the first application-health view. Start with one
public HTTPS address per actively hosted project, including a web app or integration when it has
an address suitable for this check. Use the same operator configuration and hostname approval.
Show the monitored address, the last usable result and its time. Keep website editing links on
their existing paths and present the reachability result consistently for the supported project types.

| Evidence | Customer display |
| --- | --- |
| No approved address | Omit the status. The operator can see whether an address is configured. |
| An address with no usable result, including one ten minutes old | Check unavailable. |
| A current successful request | The address responded. Show the check time. |
| One failed check before an incident is confirmed | We could not reach the address. We will check again. Show the check time. |
| A current failure during a confirmed incident | We could not reach the address. Show when the first failed attempt occurred and that we have been told. |
| A current answer after an incident | The address responded. The existing recovery record closes the operator alert. |

A missed check breaks an unconfirmed pair of failures. An open incident remains visible to the
operator until a later answer, even while the latest customer result is unavailable. Leave the
worker, alert delivery, address replacement and expiry rules in the existing check. A portal
page read uses the stored observation. The browser has no check action, and a missing public
address creates no network request.

### Access and disclosure

Use the existing read for the exact request and workspace. It already requires an active hosted
order and current membership, and it checks the membership again before serving the private page.
A guessed link or an address used by another workspace cannot select a result. An operator uses
the existing operator view. An address correction starts a new revision with no result, and a
late result for the previous address cannot overwrite it.

Expose the approved public address, a status and the relevant times on the project page. Keep
request bodies, connection diagnostics, infrastructure addresses and other workspaces out of the
customer view. Application projects with private or unsupported endpoints stay outside this
first view. Keep the existing flag for the checker and use a separate default-off release flag
for a new customer view until the pilot is verified.

### Later evidence

Decide independently whether customers need detailed telemetry. Before offering it, identify a
source that can record equivalent observations for each eligible application, enforce workspace
and application scope for every read, and handle missing samples explicitly. Document retention,
redaction and operating costs before pricing. Service-level reporting needs an agreed measurement
window and a complete set of observations for that window.

## Verification

- Use the existing [hosted-website browser tests](../../server/internal/identity/hosted_website_test.go)
  for missed checks, recovery, address replacement and workspace isolation. Add one fictional
  project of each supported type. Verify that only the matching signed-in customer can see its
  result and that a guessed or cross-workspace request reveals neither its address nor status.
- Check the localized project detail in both flag states. Cover a missing address, a stale answer,
  one failed check, a second consecutive failure and the next answer. Confirm that ending hosting
  removes the status and that viewing the page makes no outbound check.
- For the pilot, verify a known public endpoint on a project we host ourselves. Compare the
  displayed result and time with a safe independent request, and use fictional failures to verify
  the refusal and recovery states before exposing the new view to customers.
