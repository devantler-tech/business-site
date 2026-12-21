# Bookkeeper

Bookkeeper collects supplier vouchers from a JMAP mailbox and sends them to Numina.
Its [own repository](https://github.com/devantler-tech/bookkeeper) publishes the
signed container. This tenant pins that image by digest and owns the CronJob and
its HTTPS egress to Stalwart and Numina. It uses the public Stalwart JMAP route at
`https://stalwart.platform.devantler.tech` and the Numina API at `https://api.numina.app`.

The production CronJob is scheduled for 06:15 in `Europe/Copenhagen` and ships
suspended. The released package selects it through `deploy/prod`. Jobs cannot
overlap, have a 30-minute deadline and log counts only.

## Private inputs

The CronJob requires a namespace-local Secret named `bookkeeper`. The opt-in
`credentials/` overlay synchronizes only the four entries below. Bookkeeper
reads each setting from a read-only mounted file.

| Field            | Required value                                                                                                         |
|------------------|------------------------------------------------------------------------------------------------------------------------|
| `mail-user`      | The production JMAP mailbox login.                                                                                    |
| `mail-password`  | An app password scoped to the mailbox, with no administrator authority.                                                |
| `numina-api-key` | The destination company's key scoped to `documents:write`.                                                             |
| `since`          | The owner-approved first day of the production books, in `YYYY-MM-DD` at midnight UTC.                                   |

Platform owns the OpenBao Kubernetes-auth roles and the tenant's DNS visibility
for Cilium. The production overlay uses the `bookkeeper-prod` role for
`apps/bookkeeper/prod`. Platform owns
[on-demand receipt checks in a separate test company](https://github.com/devantler-tech/platform/issues/6158).

## Activation

1. Confirm the production mailbox cutover, historical-mail import and start date.
2. Select the production credential overlay through Git while the schedule stays
   suspended. Confirm the Secret is ready and the collector has DNS visibility.
3. Use Platform's on-demand check to verify a synthetic voucher reaches the test
   company's inbox and a repeat run skips the same mail.
4. Enable production after the sandbox check and mailbox acceptance. Verify the
   scheduled Job and the intended Numina inbox. Keep credentials and supplier
   details out of repository artifacts.

[Collector delivery](https://github.com/devantler-tech/platform/issues/6158) ·
[Production voucher delivery](https://github.com/devantler-tech/platform/issues/6160)
