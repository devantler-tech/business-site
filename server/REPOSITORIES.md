# Customer repositories

A customer can connect a GitHub repository, so that the portal registers the projects that its settings
file, `.github/devantler-tech.yaml`, describes. [ADR 0024](https://github.com/devantler-tech/monorepo/blob/main/docs/adr/0024-customer-repository-onboarding.md)
describes both ways to connect. Nothing in production uses this yet.

## Example settings file

Use the [checked example](internal/identity/application-file.example.yaml) as the starting point for the
onboarding guide. It describes one fictional website. The portal's reader tests the same file, and the
first line points editors to the [published schema](https://devantler.tech/schemas/devantler-tech.schema.json).

## What is built

`internal/repository` uses the GitHub App for these operations.

### Reads the settings file of one connected repository

1. It checks that the installation exists, isn't paused and belongs to the connected owner.
2. It asks GitHub for a token for that repository's number and the right to read this file. GitHub enforces
   both. When the token reaches more, it isn't used.
3. It reads the file, or reports that there is none.
4. It revokes the token, also when the answer that held it broke off or was too long. When GitHub doesn't confirm that, the file is thrown away.

GitHub grants the right to a single file only for the paths in the App's own settings. The App must
therefore list `.github/devantler-tech.yaml` as its one file with read access.

### Lists what the person may connect

GitHub sends the person back from its install page with a one-time code and the installation's number.
Anybody can write another number in that address, so the number alone proves nothing.

1. It exchanges the code for the person's authorization, and checks that this is the GitHub account that is
   linked in the portal.
2. It finds the installation among those that GitHub lists for this person. It must be one of our App's and
   not be paused. A person who comes from GitHub's sign-in page names none, and then gets all of these.
3. It lists the repositories there that the person administers. A list that isn't complete is refused.
4. It ends the authorization. When GitHub doesn't confirm that, the list is thrown away.

The caller must first check its own one-time value, so that the answer belongs to a visit that this person
started.

### Names the connected repositories

The portal stores GitHub's numbers, because an owner can change a name. For showing them, it asks for a token
that reads only names. GitHub puts the names in the answer with the token, and the token is ended at once.

### Suggests settings for one connected repository

The customer picks one of their connected repositories and chooses **Suggest name and address from
GitHub**. A metadata-only token limited to that repository reads its name and homepage. The form
only offers values the settings-file reader accepts, keeps anything the customer entered and
stays available when GitHub gives no suggestion. The customer still chooses a product and prepares
the file separately.

## The page

**Connect a GitHub repository** is at `/repositories` in the portal and is linked from the customer's account.
`PORTAL_REPOSITORIES_FLAG` turns it on, and it is off by default. It also needs [the App](#the-apps-settings).
Without both, every address answers 404 and there is no link.

1. **Continue to GitHub** needs a GitHub account that is linked to the customer's sign-in. The portal keeps a
   one-time value in the customer's session and opens GitHub's sign-in page with it. Somebody without our App goes
   on to its install page, with a new value.
2. GitHub opens `/repositories/return`. The value is used up before anything else. It must match, belong to the
   same workspace membership and be less than ten minutes old, and the linked account must be the same.
3. The portal keeps the list that GitHub confirms in the session for ten minutes. The customer picks one, and
   only a repository from that list can be connected.
4. The page shows what is connected, with a button to disconnect. That works also when GitHub gives no names.

When requests are available, **Preview the request** reads the settings file of the selected connection.
Choose an application if the file lists several. The ordinary editable request form starts with its title,
product and address. The preview creates no request. Sending it uses the usual request form, and a
missing or invalid settings file still lets the customer write a request by hand.

GitHub's install page lists every right [the App asks for](#before-it-is-turned-on), and the portal uses almost
none of them yet. The page says so before the button. Change its text together with the rights, or with what we
use them for.

Still to build: the pull request that adds the file.

GitHub's install page sends nobody back when the App is already installed there. That's why the button goes to the
sign-in page first. **Choose repositories on GitHub**, below the list, is the way to give the App access to more.
The customer then comes back to the page by themselves.

## The App's settings

`PORTAL_GITHUB_APP_PROJECTION_FILE` names one private file with everything about the App. It is optional, and it
needs the production portal and the customer directory (`PORTAL_ZITADEL_URL` and its two companions).

| Field            | Value                                                   |
|------------------|---------------------------------------------------------|
| `appId`          | the App's number                                        |
| `clientId`       | the App's client ID                                     |
| `slug`           | the App's name in its address, `github.com/apps/<slug>` |
| `privateKey`     | the App's private key, in PEM format                    |
| `clientSecret`   | the App's client secret                                 |
| `webhookSecret`  | at least 32 random characters, used for nothing else    |
| `signInProvider` | the ID of the GitHub sign-in in ZITADEL                 |

The portal reads the file once, when it starts. A new key therefore needs a restart. When a field is missing or
the file isn't usable, the portal doesn't start, and the error doesn't say which value was wrong.

## Messages from GitHub

GitHub sends the App's messages to `/github/webhook` on the portal's host. The portal checks the signature over the
exact bytes before it reads anything else, and handles each message once.

- An App that is removed or paused ends every connection of that installation.
- A repository that is deleted, moved to another owner or taken out of the installation ends its own connection.
- Every other message changes nothing.

This works as soon as the App is set up, also while the page is off. A message over 1 MB is refused. That and a
message that never arrives are safe, because every read asks GitHub first.

GitHub doesn't send a failed message again by itself. The App's page on GitHub lists it with a button that does.
### Checks connections daily

With the App set up and the portal flag on, the worker checks the saved connections once per UTC
day across all replicas. It checks the App identity and installation, asks GitHub about each saved
repository using a token for that repository alone, and revokes each token. If any check fails or
GitHub gives an incomplete answer, the entire run leaves the connections as they are. After a
complete check, the portal removes confirmed losses together and preserves any connection that was
made again while the check was running.

## Before it is turned on

- Create the App. It must ask for the person's authorization during installation, with
  `/repositories/return` as its only callback address and `/github/webhook` as its webhook address.
  Its name is Devantler Tech Engineering. It may read and write code and pull requests, write commit statuses,
  and read checks and the one settings file.
- Compare GitHub's install page with the text on ours, in both languages, on a phone and a wide screen.
- Try all of it with our own repositories, with the flag on for us alone in a staging portal, including linking a GitHub account to an existing sign-in.
- Update the privacy notice.

## Agent rules

- Give no caller a token or a person's authorization. Add an operation here instead, with a token of its own.
- Ask for the fewest rights the operation needs, and compare GitHub's answer with them before use.
- Revoke on every way out, also when the caller has given up.
- An error names the step. It never holds a token, a repository's name or what GitHub answered.
- The content of the file is the customer's. Check it with the portal's own reader before use.
