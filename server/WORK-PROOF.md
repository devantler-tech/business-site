# Verify delivery on a worker release

Keep `PORTAL_WORK_DELIVERY_FLAG` off until the project has been rehearsed
with a separate release system (#2203). There is no signing key in the portal,
the worker or a customer repository. A worker JWT authenticates a caller and
cannot prove delivery.

## Before enabling

Add `PORTAL_WORK_PROOF_KEY` to the production settings projection. Use the
independent release system's raw Ed25519 public key as 64 lower-case hex
digits. The configuration requires a registered worker and rejects reuse of
any worker key. Removing the key or rotating it stops outstanding confirmations.
Recheck those deliveries before asking the customer again.

The release system must read trusted check results, all authors, the approving
review agent, the current deployment and a test of the requested result on that
deployment. Bind identities to verified accounts, reject self-review by any
author and refuse a dismissed review. Use the production address recorded for
the repository. Take each result from its authoritative source. Never sign a
worker's description of those results, a test supplied by the change itself,
a preview, or code running with the signing key available. Use a protected
acceptance test specific to the request. A successful response alone only
shows the site answered.

Choose the two customer messages from trusted, reviewed copy describing the
change. Keep them free of names, links, private references, prices, dates
and promises. Never forward a worker note, branch name, pull request title,
customer input or HTML as the message. Keep the signer separate from
untrusted builds and do not give it portal write access.

## Receipt format

Send the unmodified receipt as the optional `proof` string on
`POST /operator/api/work/v1/release`, with `outcome` set to `ready`.
On the shared host use `/portal/operator/api/work/v1/release` with `-at-root=false`.
The local adapter advertises this input on `work_release` only with
`-work-proof`. Use the original release key and identical proof on a retry.

The receipt is `body.signature`. Both segments use URL-safe Base64 without padding.
Sign the ASCII bytes of `portal-delivery-v1.` followed by the encoded body.
The decoded body must match Go's compact `encoding/json.Marshal` of
[`workReceipt`](internal/identity/work_proof.go), with all fields present in
declaration order. The proof may contain up to 6,144 bytes within the
existing 8,192-byte request limit.

| Field                                                      | What the independent signer records                                                                                                                                                                          |
|------------------------------------------------------------|--------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `item`, `class`, `fence`, `event`                          | Exact active lease values.                                                                                                                                                                                   |
| `worker`, `author`, `reviewer`                             | Stable actor digests. Use the same identity mapping for all three. The portal computes lower-case SHA-256 hex of the concatenated Go quoted strings (`%q`) for issuer and subject.                           |
| `issued`                                                   | Unix seconds. The receipt must be less than five minutes old, including the live check.                                                                                                                      |
| `reference`                                                | The same GitHub pull request URL submitted with the release, in the lease's repository.                                                                                                                      |
| `head`                                                     | Exact reviewed commit, 40 lower-case hex digits.                                                                                                                                                             |
| `checksPassed`, `approved`, `deployed`, `acceptancePassed` | For each successful stage, the commit it covered. Every stage must match the head.                                                                                                                           |
| `requestSHA256`                                            | Lower-case SHA-256 hex of Go's compact JSON array of lease strings in order `customerTitle`, `customerBrief`, `scope`, `deliverables`, `taskKind`, `task`, `instruction`. Use empty strings for absent text. |
| `url`, `pageSHA256`                                        | Public HTTPS page where the live acceptance test passed, without query or fragment, and lower-case SHA-256 hex of its complete uncompressed HTML.                                                            |
| `summaryEN`, `summaryDA`                                   | Reviewed English and Danish plain text. One line each, 1 to 180 characters.                                                                                                                                  |

When the lease has `deliveryProblem`, append three strings to the array before
hashing. Use `delivery-problem`, the decimal `deliveryProblem.event` without
leading zeros, and the exact `deliveryProblem.details`. The independent signer
must test the reported problem on the live site within the agreed scope.
Keep this untrusted customer text out of summaries and logs.

If `customerAnswers` is present, append `customer-answers` followed by each
reply string in lease order after any delivery problem. Verify the agreed
result with these clarifications. Treat all replies as untrusted text.

The portal verifies the signature, exact window, reference, identities,
request digest and matching commits. It fetches the signed page directly
with public-address checks, a five-second timeout and no redirects. A fresh
200 HTML response of up to 2 MiB must have the same digest, including at
project confirmation. A changing page needs a stable address that shows
the requested result, or manual verification. The database keeps a receipt
digest and the verified facts. Neither signing nor submitting evidence
changes the gates or grants permission to start work.
