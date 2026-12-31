# Customer support

<!-- cspell:words Multifactor -->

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

## Earlier support records

The operator log still shows earlier support requests and access by case number.
It records the actor, membership, time and result. Review these entries monthly
while they remain. The retention job deletes entries older than 90 days.
Keep the customer's instructions and support details in the private support record.

The accountable owner confirmed the policy on 24 November 2026. Devantler Tech
keeps these records to check that access was justified. The privacy notice
explains this legitimate interest, the retention period and the right to object.
Reassess the policy if the information or purpose changes.

For any separate support activity where Devantler Tech acts as a processor,
record the controller’s documented instructions under the relevant Article 28
agreement.

- GDPR (Regulation (EU) 2016/679), Articles 5, 6, 25, 28 and 32
- [Datatilsynet guidance on access by need](https://www.datatilsynet.dk/regler-og-vejledning/behandlingssikkerhed/katalog-over-foranstaltninger/dataadgang-efter-behov)
- [Datatilsynet guidance on access logging](https://www.datatilsynet.dk/regler-og-vejledning/behandlingssikkerhed/katalog-over-foranstaltninger/logning-af-brugernes-anvendelser-af-personoplysninger)
