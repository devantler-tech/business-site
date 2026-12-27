# 0033: The portal confirms a new customer's address first

- Status: Accepted, 27 December 2026
- Scope: #1859, part of #904
- Builds on: [0021](0021-customer-identity-provider.md)

## Context

Today a person has to send every new customer an invitation. That takes our time, and buyers
leave while they wait. A visitor should be able to ask for an account alone.

The sign-in service can register people by itself. That registration stays closed: it would make an
account before the address is proven, and it knows nothing about workspaces.

## Decision

The portal takes the request, confirms the address and only then creates an account. This decision
covers everything until the address is confirmed.

- **One table holds the requests.** Every row is deleted 24 hours after it was made. The mail worker
  does it, and the daily cleanup does it too, because a portal without email has no worker.
- **The code is made when the email is sent.** Only its digest is stored, so a copy of the database
  can't confirm anybody. A new attempt gets a new code.
- **Opening the link changes nothing.** It shows a button, because mail scanners open links.
- **The page never tells who has an account.** It gives the same answer to everybody and doesn't look
  the address up. The worker does that later, and someone with an account gets the sign-in link instead.
  When the lookup fails, no email is sent and the worker tries again.
- **No name in the emails.** Anybody can type any name and address, so the text must not carry
  a stranger's words.
- **Limits:** 3 requests for one address and 50 for everybody in 24 hours.
- **Against programs:** a hidden field and a minimum time of three seconds, measured in the visitor's session. No outside service.

## The limit for one network is left out

The portal can't trust the visitor's network address that reaches it, so a sender could pretend to be
many. A limit based on it would look like protection without being any. The total is therefore 50
instead of 100. Somebody who sends 50 requests closes sign-up for up to a day. The page then shows our
email address, so a buyer can still reach us. If that happens, a trustworthy address from our gateway is the next step.

## Consequences

- The switch `PORTAL_SIGN_UP_FLAG` is off. While it is off, the pages don't exist and nothing links
  to them. Only the maintainer opens sign-up.
- The privacy notice and the texts about invitations change with it. The website has its own setting,
  `FEATURE_PORTAL_SIGN_UP`, and `web/README.md` says in which order to switch the two. The notice does not mention
  a network address, because the portal keeps none.
- [0034](0034-sign-up-account.md) covers the account and the workspace. A confirmed request is deleted after a
  day like the others.
