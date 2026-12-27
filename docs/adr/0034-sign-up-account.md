# 0034: A confirmed address opens an account without another email

- Status: Accepted, 27 December 2026
- Scope: #1860, part of #904
- Builds on: [0021](0021-customer-identity-provider.md) and [0033](0033-self-service-sign-up.md)

## Context

A visitor has confirmed an address. Now they need an account at the sign-in service and a workspace.
For an invited customer, the sign-in service emails a link for choosing a password. Here that would be a second
email, minutes after the first one.

## Decision

- **No second email.** The portal creates the account with a confirmed address and asks the sign-in service
  for an invitation code instead of an email. The page links straight to the choice of a password with that
  code. ZITADEL 4.23.2, the version in production, supports this in its API and in the sign-in pages we use.
  This was read in its source code. The walk-through in #1864 proves it on a running service.
- **The invitation path stays the only way in.** The account is invited to its own new workspace, and the
  first sign-in accepts the invitation, like for every customer.
- **The state is what exists, not a list of steps.** Every press finds the account by its address and makes only
  what is missing. A lock for each address makes two presses wait for each other.
- **An account gets a workspace this way once.** An account that belongs to a workspace, has been invited to
  one or did so earlier only gets the sign-in link.
- **The sign-in service chooses the account's ID.** An ID made from the request would make retries simpler, but
  our own check refuses chosen IDs, because an old ID could bring back a deleted customer's access.

## Consequences

- The mark on the workspace, `signed_up_at`, is what the later limits and the clean-up use (#1861, #1862).
- Each press makes a new code and ends the one before it. A customer who closes the page opens the emailed link
  again within 24 hours.
- An account that waits for its set-up email is left alone. It was invited, so its owner uses that email.
- After the password, the sign-in service sends the customer to its default page. That page has to be the
  portal before sign-up opens.
