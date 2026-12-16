# Bookkeeper

Bookkeeper collects supplier vouchers from a JMAP mailbox and sends them to Numina.
Its [own repository](https://github.com/devantler-tech/bookkeeper) publishes the
signed container. This tenant pins that image by digest and owns the CronJob and
its HTTPS egress to Stalwart and Numina. It uses the public Stalwart JMAP route at
`https://stalwart.platform.devantler.tech` and the Numina API at `https://api.numina.app`.

Production runs at 06:15 and the development overlay uses 06:30, both in
`Europe/Copenhagen`. The two schedules are suspended. The released package selects production through `deploy/prod`. Render the
separate development package with `kubectl kustomize deploy/bookkeeper/dev`. Jobs cannot overlap, have a
30-minute deadline and log counts only.

## Private inputs

The CronJob requires a namespace-local Secret named `bookkeeper`. The opt-in
`credentials/` and `dev/credentials/` overlays synchronize only the four entries
below. Bookkeeper reads each setting from a read-only mounted file. Each
environment selects its overlay after its private inputs are confirmed.

| Field            | Required value                                                                                                         |
|------------------|------------------------------------------------------------------------------------------------------------------------|
| `mail-user`      | The environment's JMAP mailbox login.                                                                                  |
| `mail-password`  | An app password scoped to the mailbox, with no administrator authority.                                                |
| `numina-api-key` | The destination company's key scoped to `documents:write`.                                                             |
| `since`          | The owner-approved first day of the production books or the development fixture date, in `YYYY-MM-DD` at midnight UTC. |

Platform owns the OpenBao Kubernetes-auth roles and the tenant's DNS visibility
for Cilium. The production overlay uses the `bookkeeper-prod` role for
`apps/bookkeeper/prod`. In `business-site-dev`, the `bookkeeper-dev` role
reads the synthetic mailbox login, app password and fixture date from
`apps/bookkeeper/dev-mailbox`. The development Numina key comes from
`apps/bookkeeper/dev` and belongs to the separate Numina test company.

## Activation

1. Confirm the production mailbox cutover, historical-mail import and start date.
   Confirm the development mailbox and Numina test company independently.
2. Select the matching credential overlay through Git while the schedule stays
   suspended. Confirm the Secret is ready and the collector has DNS visibility.
   Development uses its independent, non-paging delivery lane.
3. Enable the development schedule in a separate reviewed change. Send a synthetic
   voucher and verify its arrival in the test company's inbox. Verify a later
   run skips the same mail.
4. Enable production after development and mailbox acceptance. Verify the scheduled
   Job and the intended Numina inbox. Keep credentials and supplier details out
   of repository artifacts.

[Collector delivery](https://github.com/devantler-tech/platform/issues/6158) ·
[Production voucher delivery](https://github.com/devantler-tech/platform/issues/6160)
