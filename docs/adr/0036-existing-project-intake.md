# ADR 0036 — Submit an existing project for hosting assessment

<!-- cspell:words Crossplane -->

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
once assessment begins.

### Validate the upload before writing to Git

For an upload, accept one ZIP archive. Check the customer and request before accepting the source.
Keep it in private temporary staging. Read it within explicit limits for uploaded bytes, entries
and total unpacked bytes. Count actual bytes during inspection. Accept regular files and directories
within the archive root and reject links, nested archives and ambiguous file names. Scan the
staged files for secrets before any Git write. Report each refusal in the customer's language. If
the secret scan finds a problem, identify the file to the authorized customer and omit the secret value.
Treat the source as data during intake and assessment. If staging, inspection or validation fails,
remove the temporary bytes and keep any previously attached revision.

The limits are 50 MB for the archive, 100 MB unpacked, and 5,000 files and folders. This repository, a
large website, has 1,700 files that take 31 MB. `CheckIntake` in `server/internal/projectcode` holds the
limits and the reasons for a refusal.

### Provision a private repository for each uploaded project

Once the source passes validation, provision one new `devantler-tech` repository for the project from
`devantler-tech/application-template`. Use the existing Crossplane `Repository` declaration in
`devantler-tech/.github` under `deploy/repositories/`. Set private visibility in the creation
declaration. Use an opaque repository name and generic metadata. Keep the assessment binding,
customer details and uploaded content out of public artifacts. Keep uploaded content out of logs.
[Repository provisioning contract](https://github.com/devantler-tech/monorepo/blob/main/.claude/guides/github-artifacts.md#pull-request-conventions)

Preflight the creation policy so the repository is private and workflows are disabled from creation.
Before writing any customer bytes, verify the repository's identity, owner, private visibility,
effective access and disabled workflow state directly on GitHub. Repeat the checks before later
writes. Missing or conflicting evidence stops the write. Template and customer workflows stay
inactive until project acceptance. Keep the repository out of build, preview and deployment
automation during assessment, and treat Git metadata and workflow files as data when importing.

Commit the validated file tree under a dedicated source directory using a repository-scoped writer.
Keep the template's repository configuration outside the uploaded tree. Bind each source revision
to the repository identity and exact commit, and attach it only after the commit is verified. A
customer can replace their own source before assessment begins. A replacement gets a new validated
commit in the same repository. Require an open assessment and its current revision for writes and
attachment, so retries reuse their result and a stale upload cannot supersede a newer one. Erase
temporary bytes after attachment and expire any staging left by an interrupted attempt.

Only authorized assessment operators can read the uploaded source. The customer can see their
submission status and replace the upload before assessment begins. Recheck the flag, assessment
state, workspace, request and current role on every source read. Fetch the pinned commit with
repository-scoped access. A repository address or commit ID grants no access by itself.

### Remove declined or expired uploads

When we ask the customer to decide, record a deadline 30 days later. A decline or expiry closes
assessment access immediately and schedules deletion of the repository, including all submitted
revisions, and any remaining temporary bytes. Use the same cleanup for unused repositories left by
failed submissions. Retry transient cleanup failures while access stays closed.

Use the existing deletion preflight. Confirm the repository identity and that no accepted project
or active work depends on it. Withdraw its Crossplane declaration through the provisioning contract
and verify it can no longer be recreated. The declaration itself carries no delete authority.
Agent deletion must pass the repository deletion guard, including the trusted, named monorepo issue
and checks for managed resources, trusted commit and discussion authors, and readable history.
Verify repository absence and staging cleanup before marking deletion complete. Resolve any gap in
this lifecycle in the owning contract before enabling uploads.
[Repository deletion guard](https://github.com/devantler-tech/monorepo/blob/main/.claude/scripts/repo-delete-guard.sh)

### Customer-owned repository connections

The connection in [#2213](https://github.com/devantler-tech/business-site/issues/2213) remains a
separate way to supply source for the same assessment. It follows its own access model and leaves
the customer's repository in place. The upload provisioning, commit and deletion steps apply only
to repositories created for uploads.

## First implementation

Deliver the upload path first. Choose and document the three archive limits with a representative
project fixture. Exercise the default-off path and a synthetic submission in Danish and English,
including phone and desktop layouts. Keep the flag off until the maintainer approves both privacy
notices and the customer can see how their files will be used, when they will be deleted and how
the provider's recovery window applies.

- Verify that refused archives leave no source in Git or staging. Exercise the size limits, unsafe
  entries and a fixture secret. Verify that ambiguous visibility, unexpected access or workflow
  activity prevents the first content write.
- Verify that the template and uploaded workflows never run during intake or assessment. Exercise
  a successful retry and a replacement competing with a stale upload. Check the exact attached commit
  and that only one repository was created.
- Verify that a guessed address, another workspace and a role without assessment access reveal
  nothing. Verify that decline and expiry close access, and that cleanup can retry after a failure.
  Exercise guarded deletion on a synthetic repository with its template commit and an uploaded
  revision. Confirm the repository stays absent after reconciliation, staging is empty, and a
  customer-owned repository is unaffected.
