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

## Make a receipt

`cmd/delivery-signer` makes the receipt. A protected workflow still needs to
run it with its own signing key.

`PORTAL_DELIVERY_RECORD_PROJECTS` is the operator's project policy, as a JSON
array of records with `repository`, `origin`, `workerLogin`, `reviewers`,
`checks`, `rollout` and `deployer`. Each check names `name` and `app`. The
operator reviews the proposed page, required and removed text, and both
summaries on the work approval form. Recording the approval saves an immutable
copy of that text and the project policy. Leaving the fields empty keeps the
ordinary operator approval and closure paths available.

`PORTAL_APPROVED_DELIVERY_RECORD_FLAG` enables the optional form and read
route. The route requires a separate registered machine identity whose only
grant is `delivery.record.read`. It serves `GET /operator/api/work/v1/delivery-record`
with `worker`, `item`, `fence`, `event` and `pull` for the active lease. The
worker value is the actor digest, and the protected workflow supplies the pull
request number. The portal reads the original approval for that exact lease.

It reads one [approved record](internal/delivery/signer.go) as JSON from
standard input. The record holds the lease, the pull request, the accounts and
checks that count, the address, and the words a visitor must and must not see.
It holds no results: the program refuses a record that claims one.

```sh
DELIVERY_SIGNING_KEY=… GITHUB_TOKEN=… delivery-signer < record.json
DELIVERY_SIGNING_KEY=… delivery-signer public-key # for PORTAL_WORK_PROOF_KEY
```

The key is an Ed25519 seed as 64 hex digits. The token needs read access to the
customer's repository only. The program prints a receipt when it has seen all of
this itself:

- the pull request is merged to the default branch, by another account than the worker's;
- each commit is signed and by the worker's account, so no reviewer wrote part of it;
- a named reviewer's last decision approves exactly the last commit;
- each required check passed there, reported by the named app. When other work
  landed in between, the checks passed on the combined result as well;
- the release system reports, as a status on the landed commit, that production
  runs it and is healthy;
- the live page shows the agreed words and not the old ones;
- that status is still the newest one after the page was read.

Flux can post that status by itself: a [`github` provider](https://fluxcd.io/flux/components/notification/providers/#git-commit-status-updates)
reports each healthy rollout on the commit it was built from. A project needs one
release for each merged change, because a commit that shares a release with a later
one gets no status. The status is not taken back when an older version returns, so
the words on the live page decide what visitors get.

Anything else gives an error that names the missing evidence, and the work stays
open. The page is read as text. It can't prove that a style sheet leaves the words
visible, so choose another way to accept a change in looks. A Pace suggestion has a
receipt of its own and is refused here.

## Receipt format

Send the unmodified receipt as the optional `proof` string on
`POST /operator/api/work/v1/release`, with `outcome` set to `ready`.
On the shared host use `/portal/operator/api/work/v1/release` with `-at-root=false`.
The local adapter advertises this input on `work_release` only with
`-work-proof`. Use the original release key and identical proof on a retry.

The receipt is `body.signature`. Both segments use URL-safe Base64 without padding.
Sign the ASCII bytes of `portal-delivery-v1.` followed by the encoded body.
The decoded body must match Go's compact `encoding/json.Marshal` of
[`Receipt`](internal/workerapi/receipt.go), with all fields present in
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
