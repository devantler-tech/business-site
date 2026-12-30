# ADR 0035 — Sign delivery evidence in a shared workflow

**Status** Proposed

**Date** 2026-12-30

**Issue** [#2227](https://github.com/devantler-tech/business-site/issues/2227)

## Context

The portal needs independent evidence before closing a customer's work. A worker can report which
change it delivered. The portal still needs to know that the checked and reviewed change is the one
deployed, and that the live result meets the request. New projects also require the customer's
confirmation. [Client work queue](0032-client-work-queue.md#how-work-ends)

## Proposal

Use a small reusable workflow maintained in the shared repository. Call it from a protected
delivery workflow in a repository we control. The first caller should serve one fictional project
in our own workspace. Pass a delivery record identifier. The workflow takes the target and required
checks from the portal's approved record and reads evidence from the systems that produced it.
The signing job executes only the pinned verifier and processes release and check metadata. Its
only write authority is submitting a delivery receipt.

| Place to sign | Assessment |
| --- | --- |
| Customer project release workflow | It already knows when publication finishes. Give it a way to announce the deployment. Keep receipt signing outside its control so changes to the project or its workflow cannot grant themselves closing authority. |
| Shared reusable workflow | Approve the verification code once and use it across projects. Keep the signing job and its authority in a protected delivery context. Calling a shared workflow alone grants no signing authority. |
| Independent reviewer agent | Use its review as one input. It can judge the change, while the forge and deployment system provide the check and live revision evidence. Reserve signing authority for the protected workflow. |

Bind signing authorization to the approved caller and the pinned shared workflow, with an explicit
audience and a short-lived workload identity. Follow the portal's machine identity pattern. Generate
a dedicated key pair in the signing environment and give the portal only the key identifier and
public verification material. During planned rotation, verify existing receipts with the previous
key until they expire and sign new receipts with the replacement. A revoked key stops new
acceptance under that key. Use the forthcoming portal receipt contract.
[Portal machine identity](0032-client-work-queue.md#worker-identity) ·
[Receipt contract](https://github.com/devantler-tech/business-site/issues/2200) ·
[GitHub reusable workflows](https://docs.github.com/en/actions/how-tos/reuse-automations/reuse-workflows) ·
[GitHub workload identity claims](https://docs.github.com/en/actions/reference/security/oidc)

## What the signer checks

1. **Checks and review.** Read the repository and delivery reference from the approved work record.
   From the forge, verify a review on the exact pull request head that landed, with provenance that
   establishes the reviewer is independent of every author. Read the required checks and the
   protected merge record. When the landed tree differs from the pull request that was tested,
   require passing checks on the combined tree before signing.
2. **Publication.** Use the merge record to bind the reviewed head to the landed revision. Match
   that revision to the signed release artifact and confirm the registered deployment is serving
   its digest. Read the deployed revision again after the live check. A rollout during the check
   leaves the work pending.
   [Source-owned publication](0003-source-owned-publication.md) ·
   [Signed runtime container](0005-signed-runtime-container.md)
3. **Live result.** Run the checks agreed for the request against the registered deployment. A
   fictional example is a request to add opening hours. Verify the approved wording and hours on
   the expected page. Take the destination and check selection only from the approved delivery record.
4. **Receipt.** Bind the receipt to the approved request, delivery attempt, revision and deployed
   artifact, with references to the observed results. Missing, stale, inconsistent or unreadable
   evidence keeps the work open. A retry of the same accepted receipt closes the work once. The
   portal retains the checks for stops, funding, withdrawal and new-project confirmation.

The first rehearsal should take a fictional request from start to close. Repeat it with a failing
check, a review for another revision, an unverified deployment, the wrong opening hours, a rollout
during the check and a duplicate receipt. Each negative case keeps the work open or, for the
duplicate, leaves the original close unchanged. Keep signing and automatic closure disabled until
that rehearsal and the receipt format are reviewed.

## Customer wording for review

Use the approved change summary and a link to the customer's existing work record. Review both
messages before binding their version to a receipt. Keep the related deployment and review evidence
in the operator view.

- **English.** Your requested change is live. Open your request to see what changed and tell us if
  something is wrong.
- **Dansk.** Det, du bad om, er nu online. Åbn din anmodning for at se, hvad der er ændret, og fortæl os,
  hvis noget ikke virker.
