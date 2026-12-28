# Customer support access

<!-- cspell:words Multifactor -->

The Customers page can open a read-only view for a single active member of a
customer workspace. The portal retains the operator’s session and records their
identity. Each view requires a reference in the form `CASE-1234` and the
operator’s confirmation that the client’s request is documented. The reference
points to the private support record for that customer. Record requests
received by email or phone there before opening the workspace.

The view shows access status, whether contact details were saved, and up to
20 recent request timestamps and product categories when the client request
feature is available. It shows whether a proposal is shared when sharing is
available. It reads no free-text request content, contact values, draft proposal
details, billing records or credentials. Customer actions continue to require
the customer’s original session.

The operator audit identifies the actor, case reference, target membership
incarnation, time and result. It records the operator’s confirmation before
disclosing workspace status. The retention job removes support audit entries
after 90 days. The case reference must contain only its case number. Keep the
customer’s instructions and support details in the private support record.

## A customer who can't sign in

After too many wrong passwords or codes, the sign-in service locks the account, and only the
operator can open it again. A customer who has lost the phone with their authenticator app needs
the operator too. A customer who has only forgotten the password doesn't: they press
**Reset password** on the sign-in page.

### Check who is asking

- **Locked account:** opening it changes neither the password nor the second step. Write to the
  email address on the account, and open it when the customer confirms from there.
- **Lost phone:** call the customer on a number you had before they wrote, for example from the
  agreement or the company register. Never use a number from the message itself. If you can't be
  sure who it is, leave the account as it is.

### Open a locked account

1. Sign in at `https://accounts.devantler.tech/ui/console`, choose the organization **Customers**
   and open the customer under **Users**. Check the email address.
2. Choose **Actions** and then **Unlock User**. **Delete User** is right below it.
3. Ask the customer to sign in with the password and the authenticator they already have. If the
   password is forgotten, **Reset password** works again now.

### Replace a lost authenticator

1. If the phone is lost or stolen, ask the customer to lock or erase it first, and to choose a new
   password with **Reset password**.
2. Open the customer in the console as above. If the status is **Locked**, unlock the account.
3. Under **Password and Security**, find **TOTP** under **Multifactor Authentication**, remove it
   and confirm with **Delete**.
4. Ask the customer to sign in right away. The sign-in service asks for the password and then
   shows how to add the new authenticator.

Afterwards, write to the email address on the account and say what was changed, so the customer
can react if it wasn't them. Note the case, what you did and how you knew the customer in the
private support record, but never a password or a code.

[Check the signed-in portal](CUSTOMER-IDENTITY.md#check-the-signed-in-portal) tries both cases with
a made-up customer. The operator pages don't offer them, because few customers should need them.
Reconsider that if three customers have needed help within three months.

## Production activation

`portal-support` defaults to false and uses `PORTAL_SUPPORT_FLAG` only in the
production identity profile. The fictional client preview has its own boundary.

Before setting the flag, verify that the deployed English and Danish privacy
notices include the portal support section. This feature covers Devantler Tech’s
own portal. Where a separate support activity puts Devantler Tech in the role of
processor, record the controller’s documented instructions under the relevant
Article 28 agreement. A recorded support request is an access condition.

### Basis for the portal’s own support

For portal administration, Devantler Tech determines the purpose and scope of
support access. The legitimate interest is to diagnose account and
workflow problems reported by its customers. Where the issue can be resolved
from instructions or fictional data, use those first. When viewing the actual
workspace state is necessary, use the recorded case and only the status fields
needed to investigate it.

The balancing assessment takes into account the client’s request,
their expectation that an operator may investigate it, the use of timestamps
and status in place of free text, the lack of customer actions, and an auditable
90-day window. The accountable owner confirmed this support policy on
24 November 2026. Review the support audit monthly and reassess the policy if
the information or purpose changes. The public privacy notice explains the
access, audit retention and right to object.

- GDPR (Regulation (EU) 2016/679), Articles 5, 6, 25, 28 and 32
- [Datatilsynet guidance on access by need](https://www.datatilsynet.dk/regler-og-vejledning/behandlingssikkerhed/katalog-over-foranstaltninger/dataadgang-efter-behov)
- [Datatilsynet guidance on access logging](https://www.datatilsynet.dk/regler-og-vejledning/behandlingssikkerhed/katalog-over-foranstaltninger/logning-af-brugernes-anvendelser-af-personoplysninger)
