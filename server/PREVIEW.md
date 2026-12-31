# Show a website before launch

<!-- cspell:words kustomization ocirepository -->

Use this for step 5 of [Deliver a website](DELIVERY.md). The site gets an address
of its own on our platform, `https://<project>.platform.devantler.tech`, before
the customer's domain is connected. `<project>` is the name of the repository.

The link opens for everybody who has it. The project's name and the finished
pages become public too. Agree on a name that may be seen, and leave out
anything that must wait for launch. The repository stays private.

## 1. Build it for a preview

The repository must be scaffolded with `--tenancy`, also when the customer hosts
the finished site. Without it there is no signed release to show.

In `src/lib/site.ts`:

- Set `siteUrl` to the address the site gets at launch. Then only `searchable`
  has to change later.
- Set `draft` to `false` and `searchable` to `false`. The pages then ask search
  engines to stay away.

For a form, enter our own mailbox as `CONTACT_TO` in
`deploy/contact-form-patch.yaml`. Messages from the preview then come to us. Don't
set `ORIGIN`: without it the form works at the preview and the final address.

For a shop, set `ORIGIN` in `deploy/payments-patch.yaml` to the preview address
and use Stripe's sandbox.

Run the [checks][checks] and merge to `main`. The release makes the signed
packages. After the first one, set both packages to public under the
repository's **Packages**, as the [platform's guide][packages] says.

## 2. Give it the address

Open one pull request in `devantler-tech/platform`:

1. Copy `k8s/bases/apps/tenants/business-site/tenant.yaml` to a folder named
   after the project. Keep only the kind, both names and the `flux-system`
   namespace. Add a `kustomization.yaml` that lists the file.
2. List the folder in `k8s/bases/apps/tenants/kustomization.yaml`.
3. Approve `<project>.platform.devantler.tech` and `<project>.platform.lan` in
   [the hostname policy][hostnames]: a check of its own, and the name in the last
   check's list. The starter's route asks for both.
4. Add the project to `scripts/check-restored-projects/projects-without-files.yaml`.
   A website keeps no files. A project with a database follows
   [the guide for backups][backups] instead.
5. For a form or a shop, [declare the sender][mail] with our mailbox.

CI names a missing decision and prints the checksums that it wants updated.

## 3. Check it and share it

The pull request has to be live before the link works. Then check:

- The version that runs is the one you checked:
  `kubectl -n <project> get ocirepository,kustomization <project>`.
- Every page opens at the preview address, and shows `noindex`.
- A message from the form arrives in our mailbox.

For **Ready for review**, follow [step 5](DELIVERY.md#5-let-the-customer-try-it-before-launch) in the private handbook.

**A correction** goes to `main` in the project's repository with a `fix:` title.
The new release appears at the same link within minutes, without a change to the
platform. Check the version again before you share it.

## 4. After the review

| Who hosts    | What to do                                                                                                                                                                                                                                                                                              |
|--------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| **We do**    | [Connect the customer's domain][domain]. The preview keeps working beside it. Set the agreed `searchable` value, and the customer's mailbox both as `CONTACT_TO` and in the sender. For a shop, set `ORIGIN` to the final address. Send one message from each address.                                  |
| **Customer** | Hand over the files first, and say that `deploy/` and `.github/workflows/cd.yaml` only serve our platform. Then run `scripts/end-hosted-project.sh <project> <date>` in the platform's repository and merge the change: the link stops working. [Remove the project][offboard] later as the guide says. |

[checks]: https://github.com/devantler-tech/application-template/blob/main/stacks/svelte-site/docs/WEBSITE.md#what-ci-checks
[packages]: https://github.com/devantler-tech/platform/blob/main/docs/TENANTS.md#public-packages-no-image-pull-secret
[hostnames]: https://github.com/devantler-tech/platform/blob/main/k8s/bases/infrastructure/cluster-policies/best-practices/restrict-tenant-route-hostnames.yaml
[backups]: https://github.com/devantler-tech/platform/blob/main/docs/TENANTS.md#10-backups-of-a-hosted-projects-database
[mail]: https://github.com/devantler-tech/platform/blob/main/docs/TENANTS.md#11-sending-email
[domain]: https://github.com/devantler-tech/platform/blob/main/docs/TENANTS.md#12-a-hosted-sites-own-domain
[offboard]: https://github.com/devantler-tech/platform/blob/main/docs/operations/offboard-hosted-project.md
