# Assess a new service

Start with the kinds of work people have asked for. Use the monthly counts from the portal to
pick a candidate and describe the smallest result a buyer could accept. Keep the assessment in
its own issue under [the service expansion plan](https://github.com/devantler-tech/business-site/issues/1882).

## Fill in the checklist

| Check | Evidence to record | Who decides |
| --- | --- | --- |
| Starting point | Link a maintained template and show that its tests pass on a clean start. Name any part the project must add. | The engineer chooses the starter and shows how to verify it. |
| Automated checks | Name the build, tests and acceptance example that run in CI. Use made-up data to show an ordinary run and the failure cases that matter. | The engineer chooses the checks and provides their results. |
| Delivery and operation | Describe how the buyer receives the result and tries it. For hosting, name who handles updates, alerts and recovery. For handover, name who takes over operation and access. | The engineer checks that the delivery path works. The maintainer agrees what operation or handover the offer includes. |
| Price and terms | Estimate build and support effort, hosting and third-party charges for the agreed scope. Compare the estimate with the proposed price and record which terms apply to changes, support and ending the service. | The maintainer decides whether to offer the service, at what price and under which terms. |
| Privacy | List the data the service uses, its purpose, where it goes, who can access it and how long it is kept. Identify what the privacy notice and any applicable processing agreement need to describe. | The engineer maps the data flow. The maintainer approves the notice and agreement before the service is offered. |
| Finished example | Link a working example or a public project write-up that shows the result a buyer can expect. Use material cleared for publication. | The engineer checks the example. The maintainer approves what can be shown. |

Put estimates, calculations and customer details in the private business records. Record the
decision, its reason and links to any follow-up issues in the public assessment. If a check is
open, name the evidence needed to settle it before making a new offer.

## Worked example for integrations

The [integration offer](https://devantler.tech/integrations/) covers a defined connection or
automation between systems. For example, Bookkeeper sends supplier invoice attachments to Numina
as vouchers and retries interrupted transfers.

| Check | Integration evidence |
| --- | --- |
| Starting point | The [Go application starter](https://github.com/devantler-tech/application-template#what-you-get) supplies a tested HTTP service and CI. A scheduled connector still needs a repeatable job and replay example. [Application Template #424](https://github.com/devantler-tech/application-template/issues/424) tracks that gap. |
| Automated checks | [Bookkeeper’s CI](https://github.com/devantler-tech/bookkeeper/blob/main/.github/workflows/ci.yaml) runs the project checks. Its [voucher collector tests](https://github.com/devantler-tech/bookkeeper/blob/main/internal/vouchers/collect_test.go) provide a reference for testing a connector with fixtures. |
| Delivery and operation | Bookkeeper’s [installation and operating guide](https://github.com/devantler-tech/bookkeeper#install-with-helm) documents the daily Helm job, how to spot failures and how retries work. For a new connector, choose the delivery path and agree who will operate it in the proposal. |
| Price and terms | The [integration offer](https://devantler.tech/integrations/) defines the starting scope. Use the [published terms](https://devantler.tech/terms/) and the written proposal to agree the actual scope, price, third-party charges and any hosting. The maintainer keeps the cost calculation in the private business records. |
| Privacy | Start with the [published privacy notice](https://devantler.tech/privacy/) for the enquiry and order. The Bookkeeper example reads supplier mail and sends eligible attachments to Numina. For each proposal, record the actual systems, data and retention, then compare them with the notice and any processing agreement. |
| Finished example | Show buyers the [public Bookkeeper case](https://devantler.tech/projects/#bookkeeper-integration) and link to its [source repository](https://github.com/devantler-tech/bookkeeper). |
