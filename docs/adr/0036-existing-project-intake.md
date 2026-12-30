# ADR 0036 — Submit an existing project for hosting assessment

**Status** Proposed

**Date** 2026-12-30

**Issue** [#2239](https://github.com/devantler-tech/business-site/issues/2239)

## Context

A customer who already has a website, web app or integration needs to tell us what runs today
and what must keep working. The operator needs those answers and the exact materials the customer
submitted before deciding whether we can host it. The [existing request flow](../../server/REQUESTS.md)
already ties a request to a workspace and checks who can act on it. Website materials use that
boundary today, with upload limits chosen for pictures.

## Decision

Add **Host what I already have** behind a default-off portal flag. Keep the project's type, current
hosting and continuity requirements on the request. Create one assessment record when the customer
submits it. Bind the record to the workspace and the request, and keep the submitted source fixed
for that assessment. Reuse the repository connection from [#2213](https://github.com/devantler-tech/business-site/issues/2213)
when it becomes available. A repository connection is another way to supply the source for the same
assessment and follows the approved access model for that feature.

For an upload, accept one ZIP archive. Check the customer and request before accepting the source.
Read the archive within explicit limits for uploaded bytes, entries and total unpacked bytes. Count
actual bytes during inspection. Accept regular files and directories within the archive root and
reject links, nested archives and ambiguous file names. Treat the bundle as data throughout intake
and assessment. Report each refused upload with one clear message in the customer's language. A
secret scan reports which file the customer should clean, with the secret value omitted.

Keep the accepted archive in private object storage. Give the assessment the only read path and
recheck its workspace, request and role before each download. A customer can submit or replace their
own source before assessment begins. Keep a replacement tied to a new source revision so a retry
cannot attach an older archive after a newer one. Stage the upload privately, publish its reference
only after validation, and expire staged objects when validation or attachment fails.

When we ask the customer to decide, record a deadline 30 days later. A decline or an elapsed deadline
ends assessment access and schedules deletion of the bundle. Deletion can be retried after a
storage error. Keep the flag off until the maintainer approves both privacy notices and the
customer can see the deadline and how their files will be used.

## First implementation

Deliver the upload path first. Choose and document the three archive limits with a representative
project fixture. Exercise the default-off path and a synthetic submission in Danish and English,
including phone and desktop layouts. Verify that refused uploads leave no readable archive, that a
replacement wins over a retried older submission, and that a guessed address, another workspace
and a role without assessment access cannot read the bundle. Verify that a decline and expiry
remove access and trigger cleanup. The GitHub connection can then use the same assessment flow.
