# Bookkeeper

Bookkeeper collects supplier vouchers from a JMAP mailbox and sends them to Numina.
Its [own repository](https://github.com/devantler-tech/bookkeeper) publishes the
signed container. This tenant pins that image by digest and owns the CronJob and
its HTTPS egress to Stalwart and Numina. It uses the public Stalwart JMAP route at
`https://stalwart.platform.devantler.tech` and the Numina API at `https://api.numina.app`.

The production CronJob currently makes one trial run that reads one mail, at 06:15 in
`Europe/Copenhagen` on 3 January 2027. The daily run follows once its result is checked.
The released package selects it through `deploy/prod`. Jobs cannot overlap, have a
30-minute deadline and log counts only. The finished pod's status holds the same counts.

## Private inputs

The CronJob requires a namespace-local Secret named `bookkeeper`. The opt-in
`credentials/` overlay synchronizes only the four entries below. Bookkeeper
reads each setting from a read-only mounted file.

| Field            | Required value                                                                         |
|------------------|----------------------------------------------------------------------------------------|
| `mail-user`      | The production JMAP mailbox login.                                                     |
| `mail-password`  | An app password scoped to the mailbox, with no administrator authority.                |
| `numina-api-key` | The destination company's key scoped to `documents:write`.                             |
| `since`          | The owner-approved first day of the production books, in `YYYY-MM-DD` at midnight UTC. |

Platform owns the OpenBao Kubernetes-auth roles and the tenant's DNS visibility
for Cilium. The production overlay uses the `bookkeeper-prod` role for
`apps/bookkeeper/prod`. Platform owns
[on-demand receipt checks in a separate test company](https://github.com/devantler-tech/platform/issues/6158).

## Activation

The owner approved one real mail as the trial, instead of waiting for the separate test
company. The collector can only upload files and set a hidden mail keyword. It can't book.

1. Platform synchronizes the four private inputs into the Secret, and Cilium sees the
   collector's DNS lookups.
2. The dated run reads the oldest mail since the first day of the books. Read its counts
   within about 16 hours, before the cluster removes the finished pod:

   ```sh
   kubectl -n business-site get pods -l app.kubernetes.io/name=bookkeeper \
     -o jsonpath='{range .items[*].status.containerStatuses[0].state.terminated}{.finishedAt}{" "}{.exitCode}{" "}{.message}{"\n"}{end}'
   ```

3. Turn on the daily run when the counts show one mail read and none failed: schedule
   `15 6 * * *` and `--limit=100`. If that mail was not an invoice, nothing was uploaded,
   and the first daily run is the first upload. Check its counts too.
4. Keep credentials and supplier details out of repository artifacts.

[Collector delivery](https://github.com/devantler-tech/platform/issues/6158) ·
[Production voucher delivery](https://github.com/devantler-tech/platform/issues/6160)
