# Confirm a saved contact email

An invited client can explicitly ask the configured sign-in provider to confirm
the email already saved in their private contact profile. Confirmation requires
both `portal-identity` and independently false-default
`portal-contact-verification` through the injected OpenFeature SDK. Missing, false,
wrong-type, failed or unhealthy evaluations keep confirmation closed. The production
provider reads `PORTAL_CONTACT_VERIFICATION_FLAG` separately from the identity setting.

## Client path and proof

Save the contact profile, then choose **Confirm with your sign-in provider**.
The protected native form carries an expected revision, not an email, client ID,
role or verification claim. The server snapshots the saved client/address/revision
with the current issuer and subject in an expiring, single-use database attempt.
Only this flow requests `openid email` and the email claims in the signed ID Token;
ordinary sign-in still requests only `openid` and never confirms a contact.

Like sign-in, the form POST finishes in a no-store broker handoff document with
an immediate native navigation and accessible continuation link. It does not
redirect the submitted form through every upstream provider. Both paths share
this handoff and retain the broker-only form policy; never add provider origins
to that allowlist. Transaction purpose, original client/revision and expiry
remain bound across the navigation.

The actual callback consumes the contact-purpose attempt before the maintained
code exchange, PKCE and token verification. Both consumers filter the stored
purpose; a browser-session marker only selects which consumer to invoke.
Signature, issuer, audience, authorized party, nonce and expiry remain mandatory.
Confirmation additionally requires the same issuer/subject and a literal boolean
`email_verified=true` with an exact email match. No case folding, replacement,
email identity matching or account linking occurs. Missing, malformed, false or
different claims leave the address unconfirmed and offer a localized recovery path.

The standard verified-email claim describes the provider's assertion of control
at its verification time. A fresh nonce-bound assertion is not a delivered-mail
challenge, proof of present deliverability or proof of fresh interactive login.
See [OpenID Connect standard claims](https://openid.net/specs/openid-connect-core-1_0.html#StandardClaims).
An address different from the provider-confirmed email remains unverified; another
verification method requires a separate delivery/data-processing decision.

## Billing details

The same profile holds an optional billing country, address and CVR number for the
customer's Numina contact. Denmark needs a street, a four-digit postal code and a city.
A CVR number needs Denmark and a company name. With `portal-eu-sales` on, the form also offers the
other EU countries, which need an address. A VAT number there needs a company name; the form adds a
missing country prefix. A form without these fields keeps the
saved ones. It also holds whether card invoices are emailed and an optional address for them.
[BILLING.md](BILLING.md) describes how orders use them.

## Persistence and authority

The separate migration role applies checksummed v8 after unchanged v1–v7.
Existing attempts retain ordinary sign-in purpose. The runtime table privilege
set is unchanged; no new service, dependency, table ownership or DDL is granted.
Keep confirmation off until every serving private runtime supports v8. Once a
contact has a confirmation timestamp, an old v7 runtime cannot clear that timestamp
on an edit and the provenance constraint refuses its write. Rolling back to that
runtime after confirmation is therefore not a transparent edit-compatible rollback.
Current client membership is locked while the exact contact address/revision is
compared. Success records a confirmation timestamp and advances the revision.
Flags, SDK readiness, token/session expiry and cancellation are checked after
database and SDK waits before commit. Concurrent/replayed callbacks cannot
confirm twice. These are authorization checkpoints, not atomic wire-time
revocation or the ability to retract a response already received.

Any contact-profile edit clears confirmation and its timestamp. A recovered
unsaved draft cannot inherit confirmation from a different saved value.
The optional control is evaluated before the private read's final authorization
checkpoint. Go buffers the complete response and revalidates original durable
session/client authority and displayed confirmation eligibility after SDK waits.
The mandatory separate `contactintegration` suite covers the actual native HTTP
journey and retained post-wait controls; no private rendering worker is required.
Confirmed email never changes sign-in identity, assigns operator access, approves
an agreement/payment or grants worker execution authority.

## Validation and release

Use the [actual disposable database suite](README.md#actual-database-tests), including
the real TLS broker/callback path, purpose/replay controls, historical upgrade,
contact changes, current client access and late SQL/SDK checkpoint failures.
The rendered-link contract covers enabled, confirmed and recovery forms in EN/DA.
Native browser checks use only fictional accounts and disposable stores, not real
Google/Microsoft accounts or customer data. A visual gateway does not prove broker
or browser-policy acceptance. An explicitly selected real ZITADEL/Dex fixture
remains local acceptance, never production activation.

[#93](https://github.com/devantler-tech/business-site/issues/93) tracks review of the
temporary gate after rollout. Production acceptance covers broker and connector
email claims, isolation between two clients and an operator, privacy, retention,
recovery and deployment. The parent launch criteria remain tracked under monorepo#3936/#3939
and business-site#19/#21.

## Agent rules

What a change to this area must preserve. [AGENTS.md](AGENTS.md#area-rules) indexes the other areas
and the rules every area shares.

Contact confirmation additionally requires false-default `portal-contact-verification`;
its retirement review is business-site#93, due 14 November 2026.
Only an explicit, CSRF-protected purpose-bound flow requests email claims. Confirm
the exact saved revision/address for the same broker identity and current client;
never use email to link identities, grant roles or authorize work. Ordinary sign-in
does not confirm contacts. SDK waits precede private-read authorization and final
write expiry/cancellation checks. Edits clear confirmation/provenance; recovered
draft values cannot inherit a saved address's confirmation. Bounded staging remains
identity-only. The explicit production capability settings in README.md are
independently false by default and preserve every operation's prerequisite gates;
configuration alone grants no membership, agreement, funding or work authority.
Preserve unchanged v1–v7;
v8 adds bound purposes and confirmation provenance without broadening table authority.
