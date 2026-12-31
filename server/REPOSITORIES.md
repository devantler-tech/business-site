# Customer repositories

A customer can connect a GitHub repository, so that the portal registers the projects that its settings
file, `.github/devantler-tech.yaml`, describes. [ADR 0024](https://github.com/devantler-tech/monorepo/blob/main/docs/adr/0024-customer-repository-onboarding.md)
describes both ways to connect. Nothing in production uses this yet.

## What is built

`internal/repository` does two things.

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
   not be paused.
3. It lists the repositories there that the person administers. A list that isn't complete is refused.
4. It ends the authorization. When GitHub doesn't confirm that, the list is thrown away.

The caller must first check its own one-time value, so that the answer belongs to a visit that this person
started.

Still to build: the connect button with that one-time value, the stored connection, the signed events, and
the pull request that adds the file.

## Agent rules

- Give no caller a token or a person's authorization. Add an operation here instead, with a token of its own.
- Ask for the fewest rights the operation needs, and compare GitHub's answer with them before use.
- Revoke on every way out, also when the caller has given up.
- An error names the step. It never holds a token, a repository's name or what GitHub answered.
- The content of the file is the customer's. Check it with the portal's own reader before use.
