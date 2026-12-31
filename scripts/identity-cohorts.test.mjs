import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import fs from "node:fs";
import { syncBuiltinESMExports } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { load } from "js-yaml";
import { checkCohorts, readEvidence, failureDiagnostic, selectFamilies } from "./identity-cohorts.mjs";

const workflow = load(readFileSync(".github/workflows/ci.yaml", "utf8"));
test("operator validation gets its own database runner and checks its complete inventory", () => {
  const flows = workflow.jobs["test-portal-flows"];
  assert.ok(flows.strategy.matrix.cohort.includes("operator"));
  const operator = flows.steps.filter((step) => step.if === "matrix.cohort == 'operator'");
  assert.deepEqual(operator.map((step) => step.name), [
    "Test operator flows",
    "Test operator requests and offers",
    'Test the flows whose names start with "A" or "The"',
    'Verify every operator, "A" and "The" test ran exactly once',
  ]);
  assert.equal(operator[3].run, "node ../scripts/identity-cohorts.mjs operator operator-inbox statements");
});
const commands = [
  "node --test scripts/identity-cohorts.test.mjs",
  "go test -race -cover ./... -list '^(Test|Example|Fuzz)' -count=1 -timeout=90s -json > test-inventory.jsonl",
  "go test -race -coverprofile=coverage-core.out -p=1 ./... -count=1 -timeout=90s -json -skip '^Test(Browser|Broker|Hosting|Machine|Maintenance|Member(IdentityLock|ship)|ProviderVerification|(Production|Staging)ProviderBrowser|SessionMigration|Status|Agent|News|Nobody|Only|Sign|Workspace(Picker|Switch)|Work(Approval|Review|Eligibility|Funding|Lease|QueueRevision)|Suggestion|Automatic|Operator|Contact|(Actual)?Migration|Service|HostedWebsite|Private|Proposal|Sharing|Website|Consent|Acceptance|Invoice|Credit|Retention|RestoredCustomerRemoval|Addon|Appointment|Card|Checkout|ClientOrder|Customer|Company|InternalOrder|Portal|RootPortal|WorkspaceInvitation|ReturningCustomerReceivesWorkspaceInvitation|ReviewDispatch|VerifiedProjectHandoff|EarlyStart|Introduction|MonthlyBilling|Order|Paid|Request|Subscription|ProjectRequest|NewOrder|HostedOrder|SoftwareOrder|StandaloneOrder|StandaloneSoftware|LaunchStandaloneSoftware|MissingDeliveryWindow|HostedPaceChange|Pace|An?[A-Z]|The[A-Z]|Code|Offer|Progress|StoppedProject|DeliveredProject|ProjectThatNeedsTheCustomer|ProjectFeedback|Workspace(StaysOpen|DeletionWaits)|CompletedProject|CompletingTheProject|ConfirmedHandoff|UncertainProjectEmail|Withdrawal|WithdrawnOrder|Withdrawing|RefundingWithdrawnPace|StripeEnd|Ending|EndForm|Earlier(Hosting|Order)End|OpeningHoursEndWithTheHosting|OtherLanguagesPutEveryPost)' | tee test-core.jsonl",
  "go test -race -coverprofile=coverage-work.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestWork(Approval|Eligibility|Funding|QueueRevision)' | tee test-work.jsonl",
  "go test -race -coverprofile=coverage-private.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(HostedWebsite|Private|Sharing|Website)' | tee test-private.jsonl",
  "node ../scripts/identity-cohorts.mjs core",
  "node ../scripts/identity-cohorts.mjs commerce leases",
  "go test -race -coverprofile=coverage-operator.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestOperator' -skip '^TestOperator(Acceptance|Detail|Inbox|Portal|Sees)' | tee test-operator.jsonl",
  "go test -race -coverprofile=coverage-commerce.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Addon|ClientOrder|EarlyStart|Order|NewOrder|HostedOrder|SoftwareOrder|StandaloneOrder|StandaloneSoftware|LaunchStandaloneSoftware|MissingDeliveryWindow|HostedPaceChange|Pace)' | tee test-commerce.jsonl",
  "go test -race -coverprofile=coverage-projects.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Code|Offer|Progress)' | tee test-projects.jsonl",
  "go test -race -coverprofile=coverage-journeys.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Customer|Company|InternalOrder|Portal|RootPortal|WorkspaceInvitation|ReturningCustomerReceivesWorkspaceInvitation|ReviewDispatch|VerifiedProjectHandoff)' -skip '^TestCustomer(Appointment|BooksAnAvailableIntroduction|Request)' | tee test-journeys.jsonl",
  "node ../scripts/identity-cohorts.mjs requests-appointments projects journeys",
  "go test -race -coverprofile=coverage-broker.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Browser|Broker|Machine|Maintenance|Member(IdentityLock|ship)|ProviderVerification|(Production|Staging)ProviderBrowser|SessionMigration|Status|Agent|Only|Sign|Workspace(Picker|Switch))' | tee test-broker.jsonl",
  "node ../scripts/identity-cohorts.mjs operator operator-inbox statements",
  "go test -race -coverprofile=coverage-contact-migration.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Contact|(Actual)?Migration)' | tee test-contact-migration.jsonl",
  "go test -race -coverprofile=coverage-retention.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Retention|RestoredCustomerRemoval|CardPace)' | tee test-retention.jsonl",
  "go test -race -coverprofile=coverage-agreements.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Proposal|Consent|Acceptance|Invoice|Credit)' | tee test-agreements.jsonl",
  "go test -race -coverprofile=coverage-requests-appointments.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Appointment|CustomerAppointment|CustomerBooksAnAvailableIntroduction|CustomerRequest|Introduction|Request|ProjectRequest|Service)' | tee test-requests-appointments.jsonl",
  "go test -race -coverprofile=coverage-leases.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestWorkLease' -skip '^TestWorkLease(Calls|Claim|Delivery|Storage)' | tee test-leases.jsonl",
  "go test -race -coverprofile=coverage-payments.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Card|Checkout|MonthlyBilling|Paid|Subscription)' -skip '^TestCardPace' | tee test-payments.jsonl",
  "node ../scripts/identity-cohorts.mjs retention contact-migration broker",
  "go test -race -coverprofile=coverage-operator-inbox.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestOperator(Acceptance|Detail|Inbox|Portal|Sees)' | tee test-operator-inbox.jsonl",
  "go test -race -coverprofile=coverage-work-reviews.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestWorkReview' | tee test-work-reviews.jsonl",
  "go test -race -coverprofile=coverage-statements.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(An?|The)[A-Z]' | tee test-statements.jsonl",
  "go test -race -coverprofile=coverage-project-lifecycle.out -p=1 ./... -count=1 -timeout=90s -json -run '^Test(Hosting|News|Nobody|StoppedProject|DeliveredProject|ProjectThatNeedsTheCustomer|ProjectFeedback|Workspace(StaysOpen|DeletionWaits)|CompletedProject|CompletingTheProject|ConfirmedHandoff|UncertainProjectEmail|Withdrawal|WithdrawnOrder|Withdrawing|RefundingWithdrawnPace|StripeEnd|Ending|EndForm|Earlier(Hosting|Order)End|OpeningHoursEndWithTheHosting|OtherLanguagesPutEveryPost)' | tee test-project-lifecycle.jsonl",
  "node ../scripts/identity-cohorts.mjs private agreements payments",
  "node ../scripts/identity-cohorts.mjs work work-reviews lease-claims project-lifecycle",
  "go test -race -coverprofile=coverage-lease-claims.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestWorkLease(Calls|Claim|Delivery|Storage)' | tee test-lease-claims.jsonl",
  "go test -race -coverprofile=coverage-suggestions.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestSuggestion' -skip '^TestSuggestion(Lease|Retention)' | tee test-suggestions.jsonl",
  "go test -race -coverprofile=coverage-suggestion-leases.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestSuggestion(Lease|Retention)' | tee test-suggestion-leases.jsonl",
  "node ../scripts/identity-cohorts.mjs suggestions suggestion-leases automatic-suggestions",
  "go test -race -coverprofile=coverage-automatic-suggestions.out -p=1 ./... -count=1 -timeout=90s -json -run '^TestAutomatic' | tee test-automatic-suggestions.jsonl",
];
// The observer's self-test needs npm; actual database evidence does not. Each
// database job verifies its own cohorts against the complete compiled inventory.
const jobNames = ["test-portal-quality", "test-portal-identity", "test-portal-flows"];
const placements = [
  [0, 0], [1, 1], [1, 2], [1, 5], [2, 1],
  [2, 8, "flows"], [2, 18, "flows"], [2, 6, "flows"],
  [2, 15, "billing"], [2, 12, "billing"], [2, 14, "billing"], [2, 20, "billing"],
  [2, 7, "operator"], [2, 21, "operator"], [2, 23, "operator"], [2, 13, "operator"],
  [2, 17, "journeys"], [2, 9, "journeys"], [2, 10, "journeys"], [2, 11, "journeys"],
  [2, 4, "access"], [2, 16, "access"], [2, 19, "access"], [2, 25, "access"],
  [2, 3, "orders"], [2, 22, "orders"], [2, 27, "orders"], [2, 24, "orders"], [2, 26, "orders"],
  [2, 28, "suggestions"], [2, 29, "suggestions"], [2, 31, "suggestions"], [2, 30, "suggestions"],
].map(([job, command, cohort]) => ({
  name: jobNames[job],
  command: commands[command],
  condition: cohort === undefined ? undefined : "matrix.cohort == '" + cohort + "'",
}));

/** Require every actual cohort command once, unconditionally and in execution order. */
function checkWorkflow(w) {
  const job = w.jobs["test-portal-identity"];
  const quality = w.jobs["test-portal-quality"];
  assert.ok(quality);
  const validation = "${{ !cancelled() && needs.queue.outputs.evidence == '' }}";
  assert.equal(quality.if, validation);
  assert.ok(quality["continue-on-error"] == null || quality["continue-on-error"] === false);
  assert.equal(w.jobs["test-combined-runtime"].needs, "queue");
  assert.equal(job.if, validation);
  assert.ok(job["continue-on-error"] == null || job["continue-on-error"] === false);
  const flows = w.jobs["test-portal-flows"];
  assert.equal(flows.if, validation);
  assert.deepEqual(flows.strategy, { "fail-fast": false, matrix: { cohort: ["flows", "billing", "operator", "journeys", "access", "orders", "suggestions"] } });
  assert.equal(flows.steps.find((s) => s.run?.startsWith("psql -h localhost"))?.if, undefined);
  assert.ok(flows["continue-on-error"] == null || flows["continue-on-error"] === false);
  const provision = (s) => s.run?.startsWith("psql -h localhost");
  assert.equal(flows.steps.filter(provision).length, 1, "the second database needs the same provisioned roles");
  assert.deepEqual(flows.steps.find(provision), job.steps.find(provision));
  const previous = {
    "test-portal-identity": job.steps.findIndex(provision),
    "test-portal-flows": flows.steps.findIndex(provision),
  };
  assert.ok(Object.values(previous).every((index) => index >= 0));
  for (const [i, { name, command, condition }] of placements.entries()) {
    const owner = w.jobs[name];
    const steps = owner.steps.filter((s) => s.run === command);
    assert.equal(steps.length, 1, `exactly one required invocation: ${command}`);
    assert.equal(
      jobNames.flatMap((portal) => w.jobs[portal].steps).filter((s) => s.run === command).length,
      placements.filter((placement) => placement.command === command).length,
      `no other portal job may run: ${command}`,
    );
    const step = steps[0];
    const index = owner.steps.indexOf(step);
    if (i === 0) {
      const install = quality.steps.findIndex(s => s.run === "npm ci");
      assert.ok(install >= 0 && index > install);
    } else {
      assert.ok(index > previous[name]);
      previous[name] = index;
    }
    assert.equal(step.if, condition);
    assert.ok(step["continue-on-error"] == null || step["continue-on-error"] === false);
    assert.equal(step["working-directory"] ?? owner.defaults?.run?.["working-directory"], i === 0 ? "." : "server");
    if (command.includes("| tee ")) assert.equal(step.shell, "bash", "tee must preserve go failure through pipefail");
  }
}

test("all complete ordinary cohorts and their inventory/result checks are mandatory", () => checkWorkflow(workflow));
for (const [i, { name, command }] of placements.entries()) {
  const next = jobNames[(jobNames.indexOf(name) + 1) % jobNames.length];
  for (const [fault, mutate] of [
    [
      "omitted",
      (w, step) => {
        const job = w.jobs[name];
        job.steps = job.steps.filter((s) => s !== step);
      },
    ],
    [
      "duplicated",
      (w, step) => {
        w.jobs[name].steps.push(structuredClone(step));
      },
    ],
    [
      "duplicated in the other portal job",
      (w, step) => {
        const other = w.jobs[next];
        other.steps.push(structuredClone(step));
      },
    ],
    [
      "moved to the other portal job",
      (w, step) => {
        const owner = w.jobs[name];
        owner.steps = owner.steps.filter((s) => s !== step);
        const other = w.jobs[next];
        other.steps.push(step);
      },
    ],
    [
      "conditional",
      (_w, step) => {
        step.if = "false";
      },
    ],
    [
      "error tolerant",
      (_w, step) => {
        step["continue-on-error"] = true;
      },
    ],
    [
      "altered command",
      (_w, step) => {
        step.run += " || true";
      },
    ],
  ])
    test(`workflow refuses ${fault} cohort boundary ${i}`, () => {
      const changed = structuredClone(workflow);
      const step = changed.jobs[name].steps.find((s) => s.run === command);
      assert.ok(step);
      mutate(changed, step);
      assert.throws(() => checkWorkflow(changed));
    });
}
for (const [name, from, to] of [
  ["narrow package set", "./...", "./internal/identity"],
  ["missing race detector", "-race ", ""],
  ["parallel packages", "-p=1", "-p=2"],
  ["cached tests", "-count=1", "-count=2"],
  ["larger deadline", "-timeout=90s", "-timeout=120s"],
  ["wrong family selector", "^TestWork(Approval|Eligibility|Funding|QueueRevision)", "^TestWorkApproval"],
])
  test(`workflow refuses ${name}`, () => {
    const changed = structuredClone(workflow);
    changed.jobs["test-portal-flows"].steps.find((s) => s.run === commands[3]).run = commands[3].replace(from, to);
    assert.throws(() => checkWorkflow(changed));
  });
for (const [name, mutate] of [
  ["a matrix missing the flows runner", (w) => { w.jobs["test-portal-flows"].strategy.matrix.cohort = ["billing", "operator", "journeys", "access", "orders", "suggestions"]; }],
  ["a matrix missing the billing runner", (w) => { w.jobs["test-portal-flows"].strategy.matrix.cohort = ["flows", "operator", "journeys", "access", "orders", "suggestions"]; }],
  ["a matrix missing the operator runner", (w) => { w.jobs["test-portal-flows"].strategy.matrix.cohort = ["flows", "billing", "journeys", "access", "orders", "suggestions"]; }],
  ["a matrix missing the journeys runner", (w) => { w.jobs["test-portal-flows"].strategy.matrix.cohort = ["flows", "billing", "operator", "access", "orders", "suggestions"]; }],
  ["a matrix missing the access runner", (w) => { w.jobs["test-portal-flows"].strategy.matrix.cohort = ["flows", "billing", "operator", "journeys", "orders", "suggestions"]; }],
  ["a matrix missing the orders runner", (w) => { w.jobs["test-portal-flows"].strategy.matrix.cohort = ["flows", "billing", "operator", "journeys", "access", "suggestions"]; }],
  ["a matrix missing the suggestions runner", (w) => { w.jobs["test-portal-flows"].strategy.matrix.cohort = ["flows", "billing", "operator", "journeys", "access", "orders"]; }],
  ["a conditional second database job", (w) => { w.jobs["test-portal-flows"].if = "false"; }],
  ["an error-tolerant second database job", (w) => { w.jobs["test-portal-flows"]["continue-on-error"] = true; }],
  ["an unprovisioned second database", (w) => { w.jobs["test-portal-flows"].steps = w.jobs["test-portal-flows"].steps.filter((s) => !s.run?.startsWith("psql")); }],
  ["a second database provisioned conditionally", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run?.startsWith("psql")).if = "false"; }],
  ["a verifier that drops the private cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[25]).run = "node ../scripts/identity-cohorts.mjs agreements payments"; }],
  ["a verifier that drops the agreements cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[25]).run = "node ../scripts/identity-cohorts.mjs private payments"; }],
  ["a verifier that drops the retention cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[20]).run = "node ../scripts/identity-cohorts.mjs contact-migration broker"; }],
  ["a verifier that drops the work cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[26]).run = "node ../scripts/identity-cohorts.mjs work-reviews lease-claims project-lifecycle"; }],
  ["a verifier that drops the work reviews cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[26]).run = "node ../scripts/identity-cohorts.mjs work lease-claims project-lifecycle"; }],
  ["a verifier that drops the leases cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[6]).run = "node ../scripts/identity-cohorts.mjs commerce"; }],
  ["a verifier that drops the lease claims cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[26]).run = "node ../scripts/identity-cohorts.mjs work work-reviews project-lifecycle"; }],
  ["operator tests moved back to the shared runner", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[7]).if = "matrix.cohort == 'flows'"; }],
  ["a verifier that drops the contact and migration cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[20]).run = "node ../scripts/identity-cohorts.mjs retention broker"; }],
  ["a verifier that drops the journeys cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[11]).run = "node ../scripts/identity-cohorts.mjs requests-appointments projects"; }],
  ["a verifier that drops the commerce cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[6]).run = "node ../scripts/identity-cohorts.mjs leases"; }],
  ["a verifier that drops the payments cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[25]).run = "node ../scripts/identity-cohorts.mjs private agreements"; }],
  ["a verifier that drops the projects cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[11]).run = "node ../scripts/identity-cohorts.mjs requests-appointments journeys"; }],
  ["a verifier that drops the statements cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[13]).run = "node ../scripts/identity-cohorts.mjs operator operator-inbox"; }],
  ["a verifier that drops the requests and appointments cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[11]).run = "node ../scripts/identity-cohorts.mjs projects journeys"; }],
  ["a verifier that drops the broker cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[20]).run = "node ../scripts/identity-cohorts.mjs retention contact-migration"; }],
  ["a verifier that drops the suggestions cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[30]).run = "node ../scripts/identity-cohorts.mjs suggestion-leases automatic-suggestions"; }],
  ["a verifier that drops the suggestion leases cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[30]).run = "node ../scripts/identity-cohorts.mjs suggestions automatic-suggestions"; }],
  ["a verifier that drops the automatic suggestions cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[30]).run = "node ../scripts/identity-cohorts.mjs suggestions suggestion-leases"; }],
  ["a verifier that drops the project lifecycle cohort", (w) => { w.jobs["test-portal-flows"].steps.find((s) => s.run === commands[26]).run = "node ../scripts/identity-cohorts.mjs work work-reviews lease-claims"; }],
])
  test(`workflow refuses ${name}`, () => {
    const changed = structuredClone(workflow);
    mutate(changed);
    assert.throws(() => checkWorkflow(changed));
  });
test("workflow refuses a pipeline without explicit bash pipefail", () => {
  const changed = structuredClone(workflow);
  delete changed.jobs["test-portal-identity"].steps.find((s) => s.run === commands[2]).shell;
  assert.throws(() => checkWorkflow(changed));
});

const pkg = "example.test/identity";
const privateNames = ["TestPrivateReader", "TestSharingRead", "TestWebsiteMaterialsPhotoJourney", "TestHostedWebsiteFailuresAndRecovery"];
const agreementNames = [
  "TestProposalMutation",
  "TestConsentReceipt",
  "TestAcceptance",
  "TestInvoiceRead",
  "TestCreditRead",
];
const statementNames = ["TestAPortalSaysWhatItNeeds", "TestTheCustomerSeesTheirCode"];
const projectNames = ["TestProgressIsShared", "TestCodeIsCollected", "TestOfferRead"];
const retentionNames = ["TestRetentionKeepsEvidenceOtherClientsNeed", "TestRestoredCustomerRemovalProtectsOperators"];
const operatorNames = ["TestOperatorDirectory"];
const operatorInboxNames = ["TestOperatorInbox"];
const contactMigrationNames = ["TestContactRead", "TestMigrationGrants", "TestActualMigration"];
const journeyNames = ["TestCustomerHomeShowsTheCurrentProjectProgress"];
const brokerNames = ["TestBrowserSession"];
const projectLifecycleNames = [
  "TestWorkspaceStaysOpenUntilTheCodeIsCollected",
  "TestStoppedProjectEmailsTheCustomerOnce",
  "TestHostingEndClosesOnlyFeaturesThatNeverHadATurn",
  "TestNobodyIsToldAboutAPostTheWebsiteCannotHave",
];
const commerceNames = ["TestAddonsOrderAndInvoice", "TestPaceRequestKeepsItsProjectOnRetry", "TestOrderRetry"];
const paymentNames = ["TestPaidAppointmentOrder", "TestCardPaymentOptionsMatchTheReceiptAndConfirmation"];
const requestsAndAppointmentsNames = ["TestCustomerRequestList", "TestServiceDecision"];
const workNames = [
  "TestWorkApproval",
  "TestWorkEligibilityOriginalOrderAndBoundedCursor",
  "TestWorkFundingUsesDatabaseTimeForWithdrawalDeadline",
  "TestWorkQueueRevisionTracksCommittedChanges",
];
const workReviewNames = ["TestWorkReview"];
const leaseNames = ["TestWorkLeaseRenewalKeepsTheTurn"];
const leaseClaimNames = [
  "TestWorkLeaseCallsWorkOnOneConnection",
  "TestWorkLeaseClaimEndsWithItsConnection",
  "TestWorkLeaseDeliveryClassControls",
  "TestWorkLeaseStorageReassignsAnExpiredWindow",
];
const suggestionNames = ["TestSuggestionApprovalChoices"];
const suggestionLeaseNames = ["TestSuggestionLeaseClaimPause", "TestSuggestionRetentionArchive"];
const automaticSuggestionNames = ["TestAutomaticLeaseUndo"];
const names = ["TestRuntime", "TestWorkspaceMembership", "ExampleBroker", "FuzzBroker", ...commerceNames, ...paymentNames, ...projectNames, ...statementNames, ...requestsAndAppointmentsNames, ...workNames, ...workReviewNames, ...leaseNames, ...leaseClaimNames, ...suggestionNames, ...suggestionLeaseNames, ...automaticSuggestionNames, ...privateNames, ...agreementNames, ...retentionNames, ...operatorNames, ...operatorInboxNames, ...contactMigrationNames, ...journeyNames, ...brokerNames, ...projectLifecycleNames];
const ordinary = names.filter((n) => !n.includes("/"));
const event = (Action, extra = {}) => ({ Action, Package: pkg, ...extra });
const inventory = [event("start"), ...ordinary.map((n) => event("output", { Output: `${n}\n` })), event("pass")];
/** Construct complete synthetic top-level execution events for one selected family. */
function execution(selected) {
  return [
    event("start"),
    ...selected.flatMap((n) => [event("run", { Test: n }), event("pass", { Test: n })]),
    event("pass"),
  ];
}
const core = execution(["TestRuntime", "TestWorkspaceMembership", "ExampleBroker", "FuzzBroker"]);
const commerce = execution(commerceNames);
const payments = execution(paymentNames);
const projects = execution(projectNames);
const statements = execution(statementNames);
const requestsAndAppointments = execution(requestsAndAppointmentsNames);
const work = execution(workNames);
const workReviews = execution(workReviewNames);
const leases = execution(leaseNames);
const leaseClaims = execution(leaseClaimNames);
const suggestions = execution(suggestionNames);
const suggestionLeases = execution(suggestionLeaseNames);
const automaticSuggestions = execution(automaticSuggestionNames);
const privateFlows = execution(privateNames);
const agreements = execution(agreementNames);
const retention = execution(retentionNames);
const operatorFlows = execution(operatorNames);
const operatorInbox = execution(operatorInboxNames);
const contactMigration = execution(contactMigrationNames);
const journeys = execution(journeyNames);
const broker = execution(brokerNames);
const projectLifecycle = execution(projectLifecycleNames);
const coverage = "mode: atomic\nexample.test/identity/broker.go:1.1,2.2 1 1\n";
/** Serialize independent inventory, execution and coverage fixtures for the real verifier. */
const fullCoverage = Array(22).fill(coverage);

function check(i = inventory, c = core, w = work, profiles = fullCoverage, p = privateFlows, o = operatorFlows, co = commerce, j = journeys, b = broker, cm = contactMigration, r = retention, a = agreements, ra = requestsAndAppointments, le = leases, pay = payments, oi = operatorInbox, proj = projects, st = statements, life = projectLifecycle, wr = workReviews, lc = leaseClaims, su = suggestions, sl = suggestionLeases, au = automaticSuggestions) {
  return checkCohorts(
    [i, c, co, pay, proj, st, ra, w, wr, le, lc, su, sl, au, p, a, r, o, oi, cm, j, b, life].map(jsonLines),
    profiles,
  );
}
test("actual compiled inventory includes examples and fuzz seeds exactly once across complementary cohorts", () => {
  assert.deepEqual(check(), { packages: 1, tests: 52, core: 4, commerce: 3, payments: 2, projects: 3, statements: 2, "requests-appointments": 2, work: 4, "work-reviews": 1, leases: 1, "lease-claims": 4, suggestions: 1, "suggestion-leases": 2, "automatic-suggestions": 1, private: 4, agreements: 5, retention: 2, operator: 1, "operator-inbox": 1, "contact-migration": 3, journeys: 1, broker: 1, "project-lifecycle": 4 });
});
test("all subtests stay within their selected parent and packages without test files remain explicit", () => {
  const empty = ["start", "skip"].map((Action) => ({ Action, Package: "example.test/no-tests" }));
  const nested = [event("run", { Test: "TestRuntime/subcase" }), event("pass", { Test: "TestRuntime/subcase" })];
  assert.deepEqual(
    check(
      [...inventory, ...empty],
      [...core.slice(0, -1), ...nested, event("pass"), ...empty],
      [...work, ...empty],
      undefined,
      [...privateFlows, ...empty],
      [...operatorFlows, ...empty],
      [...commerce, ...empty],
      [...journeys, ...empty],
      [...broker, ...empty],
      [...contactMigration, ...empty],
      [...retention, ...empty],
      [...agreements, ...empty],
      [...requestsAndAppointments, ...empty],
      [...leases, ...empty],
      [...payments, ...empty],
      [...operatorInbox, ...empty],
      [...projects, ...empty],
      [...statements, ...empty],
      [...projectLifecycle, ...empty],
      [...workReviews, ...empty],
      [...leaseClaims, ...empty],
      [...suggestions, ...empty],
      [...suggestionLeases, ...empty],
      [...automaticSuggestions, ...empty],
    ),
    { packages: 2, tests: 52, core: 4, commerce: 3, payments: 2, projects: 3, statements: 2, "requests-appointments": 2, work: 4, "work-reviews": 1, leases: 1, "lease-claims": 4, suggestions: 1, "suggestion-leases": 2, "automatic-suggestions": 1, private: 4, agreements: 5, retention: 2, operator: 1, "operator-inbox": 1, "contact-migration": 3, journeys: 1, broker: 1, "project-lifecycle": 4 },
  );
});
/** Verify a subset of families, each with one coverage profile, against the complete inventory. */
function checkSubset(selected, results, inventoryEvents = inventory) {
  return checkCohorts([inventoryEvents, ...results].map(jsonLines), results.map(() => coverage), selected);
}
test("customer and company journeys have a separate budget from requests and appointments", () => {
  const journeys = [
    "TestCustomerHomeShowsTheCurrentProjectProgress",
    "TestCompanyMonthlyCheckoutRecordsOnlyPaidSandboxCycles",
    "TestInternalOrderWithBillingDisabled",
  ];
  const requests = ["TestCustomerAppointmentConflict", "TestCustomerBooksAnAvailableIntroduction", "TestCustomerRequestList"];
  const names = ["TestRuntime", ...journeys, ...requests];
  const listed = [event("start"), ...names.map((name) => event("output", { Output: name + "\n" })), event("pass")];
  const result = checkSubset(["core", "requests-appointments", "journeys"], [execution(["TestRuntime"]), execution(requests), execution(journeys)], listed);
  assert.equal(result.tests, names.length);
  assert.equal(result.journeys, journeys.length);
  assert.throws(() => checkSubset(["journeys"], [execution([...journeys, requests[0]])], listed), "appointment tests cannot run twice");
});
test("requests, record retention and message delivery stay in their respective groups", () => {
  const orders = ["TestPaceRequestKeepsItsProjectOnRetry"];
  const requests = ["TestProjectRequestClientIsolationAndEscaping"];
  const delivery = ["TestWorkspaceInvitationHoldsUnconfirmedMail", "TestReviewDispatchRespectsOptOutAfterListingCandidates"];
  const listed = [
    event("start"),
    ...[...orders, ...requests, ...retentionNames, ...delivery].map((name) => event("output", { Output: name + "\n" })),
    event("pass"),
  ];
  const result = checkSubset(["commerce", "requests-appointments", "retention", "journeys"], [execution(orders), execution(requests), retention, execution(delivery)], listed);
  assert.equal(result.tests, 6);
  assert.equal(result["requests-appointments"], 1);
  assert.throws(() => checkSubset(["commerce"], [execution([...orders, ...requests])], listed));
});
test("the broker, browser sessions, membership boundaries and status have a separate budget", () => {
  const broker = [
    "TestBrowserSignInGoesStraightToTheBroker",
    "TestMachineAPIWriteGrantsAreExactAndCannotMoveMoneyOrDelete",
    "TestMaintenanceWindowIsShown",
    "TestMembershipCompletionRechecksExpiry",
    "TestProductionProviderBrowserSessionAndRevocation",
    "TestStatusPageReportsADatabaseItCannotReach",
  ];
  const delivery = "TestWorkspaceInvitationHoldsUnconfirmedMail";
  const listed = [
    event("start"),
    ...[...broker, delivery].map((name) => event("output", { Output: name + "\n" })),
    event("pass"),
  ];
  assert.equal(checkSubset(["journeys", "broker"], [execution([delivery]), execution(broker)], listed).tests, 7);
  assert.throws(() => checkSubset(["broker"], [execution([...broker, delivery])], listed));
});
test("the work, lease and suggestion commands agree with the verifier on current and new names", () => {
  const groups = ["work", "work-reviews", "leases", "lease-claims", "suggestions", "suggestion-leases", "automatic-suggestions"];
  const selected = [
    workNames,
    [...workReviewNames, "TestWorkReviewNewCase"],
    [...leaseNames, "TestWorkLease", "TestWorkLeaseNewCase", "TestWorkLeaseCall"],
    [...leaseClaimNames, "TestWorkLeaseClaimNewCase"],
    [...suggestionNames, "TestSuggestionNewCase"],
    [...suggestionLeaseNames, "TestSuggestionLeaseNewCase"],
    [...automaticSuggestionNames, "TestAutomaticNewCase"],
  ];
  const all = selected.flat();
  const listed = [event("start"), ...all.map((Output) => event("output", { Output })), event("pass")];
  const results = groups.map((group, i) => {
    const step = workflow.jobs["test-portal-flows"].steps.find((s) => s.run?.includes("coverage-" + group + ".out"));
    const run = new RegExp(step.run.match(/-run '([^']+)'/)[1]);
    const skip = step.run.match(/-skip '([^']+)'/);
    const actual = all.filter((name) => run.test(name) && !(skip && new RegExp(skip[1]).test(name)));
    assert.deepEqual(actual, selected[i]);
    return execution(actual);
  });
  assert.equal(checkSubset(groups, results, listed).tests, all.length);
});
test("the operator commands select every operator test once, including new ones", () => {
  const future = "TestOperatorFuturePage";
  const views = [...operatorNames, ...operatorInboxNames, future];
  const listed = [event("start"), ...views.map((Output) => event("output", { Output })), event("pass")];
  const groups = ["operator", "operator-inbox"];
  const results = groups.map((group) => {
    const step = workflow.jobs["test-portal-flows"].steps.find((s) => s.run?.includes("coverage-" + group + ".out"));
    const run = new RegExp(step.run.match(/-run '([^']+)'/)[1]);
    const skip = step.run.match(/-skip '([^']+)'/);
    return execution(views.filter((name) => run.test(name) && !(skip && new RegExp(skip[1]).test(name))));
  });
  assert.deepEqual(results, [execution([...operatorNames, future]), operatorInbox]);
  assert.equal(checkSubset(groups, results, listed).tests, views.length);
});
test("each job verifies its own cohorts against the complete inventory", () => {
  assert.deepEqual(checkSubset(["core"], [core]), {
    packages: 1, tests: 4, core: 4, commerce: 0, payments: 0, projects: 0, statements: 0, "requests-appointments": 0, work: 0, "work-reviews": 0, leases: 0, "lease-claims": 0, suggestions: 0, "suggestion-leases": 0, "automatic-suggestions": 0, private: 0, agreements: 0, retention: 0, operator: 0, "operator-inbox": 0, "contact-migration": 0, journeys: 0, broker: 0, "project-lifecycle": 0,
  });
  assert.deepEqual(checkSubset(["commerce", "leases"], [commerce, leases]), {
    packages: 1, tests: 4, core: 0, commerce: 3, payments: 0, projects: 0, statements: 0, "requests-appointments": 0, work: 0, "work-reviews": 0, leases: 1, "lease-claims": 0, suggestions: 0, "suggestion-leases": 0, "automatic-suggestions": 0, private: 0, agreements: 0, retention: 0, operator: 0, "operator-inbox": 0, "contact-migration": 0, journeys: 0, broker: 0, "project-lifecycle": 0,
  });
  assert.deepEqual(checkSubset(["retention", "contact-migration", "broker"], [retention, contactMigration, broker]), {
    packages: 1, tests: 6, core: 0, commerce: 0, payments: 0, projects: 0, statements: 0, "requests-appointments": 0, work: 0, "work-reviews": 0, leases: 0, "lease-claims": 0, suggestions: 0, "suggestion-leases": 0, "automatic-suggestions": 0, private: 0, agreements: 0, retention: 2, operator: 0, "operator-inbox": 0, "contact-migration": 3, journeys: 0, broker: 1, "project-lifecycle": 0,
  });
  assert.deepEqual(checkSubset(["statements", "operator", "operator-inbox"], [statements, operatorFlows, operatorInbox]), {
    packages: 1, tests: 4, core: 0, commerce: 0, payments: 0, projects: 0, statements: 2, "requests-appointments": 0, work: 0, "work-reviews": 0, leases: 0, "lease-claims": 0, suggestions: 0, "suggestion-leases": 0, "automatic-suggestions": 0, private: 0, agreements: 0, retention: 0, operator: 1, "operator-inbox": 1, "contact-migration": 0, journeys: 0, broker: 0, "project-lifecycle": 0,
  });
  assert.deepEqual(checkSubset(["projects", "requests-appointments", "journeys"], [projects, requestsAndAppointments, journeys]), {
    packages: 1, tests: 6, core: 0, commerce: 0, payments: 0, projects: 3, statements: 0, "requests-appointments": 2, work: 0, "work-reviews": 0, leases: 0, "lease-claims": 0, suggestions: 0, "suggestion-leases": 0, "automatic-suggestions": 0, private: 0, agreements: 0, retention: 0, operator: 0, "operator-inbox": 0, "contact-migration": 0, journeys: 1, broker: 0, "project-lifecycle": 0,
  });
  assert.deepEqual(checkSubset(["payments", "private", "agreements"], [payments, privateFlows, agreements]), {
    packages: 1, tests: 11, core: 0, commerce: 0, payments: 2, projects: 0, statements: 0, "requests-appointments": 0, work: 0, "work-reviews": 0, leases: 0, "lease-claims": 0, suggestions: 0, "suggestion-leases": 0, "automatic-suggestions": 0, private: 4, agreements: 5, retention: 0, operator: 0, "operator-inbox": 0, "contact-migration": 0, journeys: 0, broker: 0, "project-lifecycle": 0,
  });
  assert.deepEqual(checkSubset(["work", "work-reviews", "lease-claims", "project-lifecycle"], [work, workReviews, leaseClaims, projectLifecycle]), {
    packages: 1, tests: 13, core: 0, commerce: 0, payments: 0, projects: 0, statements: 0, "requests-appointments": 0, work: 4, "work-reviews": 1, leases: 0, "lease-claims": 4, suggestions: 0, "suggestion-leases": 0, "automatic-suggestions": 0, private: 0, agreements: 0, retention: 0, operator: 0, "operator-inbox": 0, "contact-migration": 0, journeys: 0, broker: 0, "project-lifecycle": 4,
  });
  assert.deepEqual(checkSubset(["suggestions", "suggestion-leases", "automatic-suggestions"], [suggestions, suggestionLeases, automaticSuggestions]).tests, 4);
  assert.deepEqual(selectFamilies([]), ["core", "commerce", "payments", "projects", "statements", "requests-appointments", "work", "work-reviews", "leases", "lease-claims", "suggestions", "suggestion-leases", "automatic-suggestions", "private", "agreements", "retention", "operator", "operator-inbox", "contact-migration", "journeys", "broker", "project-lifecycle"]);
  assert.deepEqual(selectFamilies(["operator", "retention", "agreements", "private", "work"]), ["work", "private", "agreements", "retention", "operator"]);
});
for (const [fault, change] of [
  ["no family", () => checkSubset([], [])],
  ["an unknown family", () => checkSubset(["other"], [core])],
  ["a repeated family", () => checkSubset(["core", "core"], [core, core])],
  ["reordered families", () => checkSubset(["private", "work"], [privateFlows, work])],
  ["unknown CLI family", () => selectFamilies(["core", "other"])],
  ["repeated CLI family", () => selectFamilies(["work", "work"])],
  ["fewer results than families", () => checkSubset(["work", "private"], [work])],
  ["another family's results", () => checkSubset(["core"], [work])],
  ["a family missing a test", () => checkSubset(["work", "private"], [work, execution(privateNames.slice(1))])],
  ["an agreement test repeated in private flows", () => checkSubset(["private", "agreements"], [execution([...privateNames, agreementNames[0]]), agreements])],
  ["a retention test missing from its cohort", () => checkSubset(["retention"], [execution(retentionNames.slice(1))])],
  ["a retention test repeated in private flows", () => checkSubset(["private", "retention"], [execution([...privateNames, retentionNames[0]]), retention])],
  ["lease evidence omitted", () => checkSubset(["work", "leases"], [work, execution([])])],
  ["a lease test repeated in the work group", () => checkSubset(["work", "leases"], [execution([...workNames, leaseNames[0]]), leases])],
  ["a lease claim repeated in the work group", () => checkSubset(["work", "lease-claims"], [execution([...workNames, leaseClaimNames[3]]), leaseClaims])],
  ["work review evidence omitted", () => checkSubset(["work-reviews"], [execution([])])],
  ["a review repeated in work", () => checkSubset(["work"], [execution([...workNames, ...workReviewNames])])],
  ["an approval repeated in reviews", () => checkSubset(["work-reviews"], [execution([...workReviewNames, workNames[0]])])],
  ["a missing lease claim", () => checkSubset(["lease-claims"], [execution(leaseClaimNames.slice(1))])],
  ["a claim repeated in leases", () => checkSubset(["leases"], [execution([...leaseNames, leaseClaimNames[1]])])],
  ["a lease repeated in claims", () => checkSubset(["lease-claims"], [execution([...leaseClaimNames, ...leaseNames])])],
  ["missing review coverage", () => checkCohorts([inventory, work, workReviews].map(jsonLines), [coverage], ["work", "work-reviews"])],
  ["missing lease claim coverage", () => checkCohorts([inventory, leases, leaseClaims].map(jsonLines), [coverage], ["leases", "lease-claims"])],
  ["a commerce test in core", () => checkSubset(["core", "commerce"], [execution(["TestBroker", "TestWorkspaceMembership", "ExampleBroker", "FuzzBroker", commerceNames[0]]), commerce])],
  ["contact and migration tests mixed with operator tests", () => checkSubset(["operator", "contact-migration"], [execution([...operatorNames, ...contactMigrationNames]), contactMigration])],
  ["contact and migration evidence omitted", () => checkSubset(["operator", "contact-migration"], [operatorFlows, execution([])])],
  ["operator request evidence omitted", () => checkSubset(["operator", "operator-inbox"], [operatorFlows, execution([])])],
  ["an operator request test repeated with the other operator tests", () => checkSubset(["operator", "operator-inbox"], [execution([...operatorNames, operatorInboxNames[0]]), operatorInbox])],
  ["an operator test repeated with requests", () => checkSubset(["operator-inbox"], [execution([...operatorInboxNames, ...operatorNames])])],
  ["operator evidence omitted", () => checkSubset(["operator"], [execution([])])],
  ["a project test omitted", () => checkSubset(["projects"], [execution(projectNames.slice(1))])],
  ["a payment test omitted", () => checkSubset(["payments"], [execution(paymentNames.slice(1))])],
  ["a repeated payment test", () => checkSubset(["payments"], [execution([...paymentNames, paymentNames[0]])])],
  ["a payment test repeated with private flows", () => checkSubset(["private"], [execution([...privateNames, paymentNames[0]])])],
  ["a project test repeated with journeys", () => checkSubset(["journeys"], [execution([...journeyNames, projectNames[0]])])],
  ["missing journey coverage", () => checkCohorts([inventory, projects, journeys].map(jsonLines), [coverage], ["projects", "journeys"])],
  ["journey evidence omitted", () => checkSubset(["projects", "journeys"], [projects, execution([])])],
  ["broker evidence omitted", () => checkSubset(["core", "commerce", "broker"], [core, commerce, execution([])])],
  ["project lifecycle evidence omitted", () => checkSubset(["core", "broker", "project-lifecycle"], [core, broker, execution([])])],
  ["a project lifecycle test repeated with broker tests", () => checkSubset(["broker", "project-lifecycle"], [execution([...brokerNames, projectLifecycleNames[2]]), projectLifecycle])],
  ["a commerce test omitted", () => checkSubset(["core", "commerce"], [core, execution(commerceNames.slice(1))])],
  ["project evidence omitted", () => checkSubset(["payments", "projects"], [payments, execution([])])],
  ["statement evidence omitted", () => checkSubset(["projects", "statements"], [projects, execution([])])],
  ["a statement repeated with the projects", () => checkSubset(["projects", "statements"], [execution([...projectNames, statementNames[0]]), statements])],
  ["a project test repeated in core", () => checkSubset(["core", "projects"], [execution(["TestBroker", "TestWorkspaceMembership", "ExampleBroker", "FuzzBroker", projectNames[0]]), projects])],
  ["payment evidence omitted", () => checkSubset(["commerce", "payments"], [commerce, execution([])])],
  ["a payment test repeated with the orders", () => checkSubset(["commerce", "payments"], [execution([...commerceNames, paymentNames[0]]), payments])],
  ["requests and appointments evidence omitted", () => checkSubset(["commerce", "requests-appointments"], [commerce, execution([])])],
  ["a family running a foreign test", () => checkSubset(["core"], [execution([...ordinary])])],
  ["an empty selected family", () => checkSubset(["work"], [execution([])], [event("start"), event("output", { Output: "TestBroker\n" }), event("pass")])],
])
  test(`cohort selection refuses ${fault}`, () => assert.throws(change, assert.AssertionError));
for (const [fault, change] of [
  ["empty inventory", () => check([])],
  ["duplicate inventory", () => check([...inventory.slice(0, -1), inventory[1], event("pass")])],
  ["omitted cohort", () => check(inventory, core, [])],
  ["omitted private cohort", () => check(inventory, core, work, undefined, [])],
  ["omitted operator cohort", () => check(inventory, core, work, undefined, undefined, [])],
  ["operator test omitted", () => check(inventory, core, work, undefined, undefined, execution(operatorNames.slice(1)))],
  ["operator test run with the private ones", () => check(inventory, core, work, undefined, execution([...privateNames, operatorNames[0]]))],
  [
    "private test duplicated in core",
    () => check(inventory, execution(["TestBroker", "ExampleBroker", "FuzzBroker", "TestPrivateReader"])),
  ],
  ["private test omitted", () => check(inventory, core, work, undefined, execution(privateNames.slice(1)))],
  ["private cohort has foreign family", () => check(inventory, core, work, undefined, execution([...privateNames, "TestWorkApproval"]))],
  ["duplicated cohort", () => check(inventory, core, core)],
  ["omitted test", () => check(inventory, execution(ordinary.slice(0, 1)), work)],
  ["invented test", () => check(inventory, execution(["TestInvented"]), work)],
  ["wrong family", () => check(inventory, execution(ordinary), work)],
  ["duplicated test", () => check(inventory, core, execution(["TestWorkApproval", "TestWorkApproval"]))],
  [
    "test never started",
    () =>
      check(
        inventory,
        core.filter((e) => e.Action !== "run"),
        work,
      ),
  ],
  [
    "unfinished test",
    () =>
      check(
        inventory,
        core.filter((e) => !(e.Action === "pass" && e.Test)),
        work,
      ),
  ],
  [
    "failed test",
    () =>
      check(
        inventory,
        core.map((e) => (e.Test && e.Action === "pass" ? { ...e, Action: "fail" } : e)),
        work,
      ),
  ],
  [
    "skipped test",
    () =>
      check(
        inventory,
        core.map((e) => (e.Test && e.Action === "pass" ? { ...e, Action: "skip" } : e)),
        work,
      ),
  ],
  [
    "skipped subtest",
    () => check(inventory, [...core.slice(0, -1), event("skip", { Test: "TestBroker/subcase" }), event("pass")], work),
  ],
  ["failed package", () => check(inventory, [...core.slice(0, -1), event("fail")], work)],
  ["unfinished package", () => check(inventory, core.slice(0, -1), work)],
  [
    "foreign package",
    () =>
      check(
        inventory,
        core.map((e) => ({ ...e, Package: "foreign" })),
        work,
      ),
  ],
  ["one coverage profile", () => check(inventory, core, work, [coverage])],
  ["missing operator coverage", () => check(inventory, core, work, fullCoverage.slice(1))],
  ["wrong coverage mode", () => check(inventory, core, work, [coverage.replace("atomic", "set"), ...fullCoverage.slice(1)])],
  ["empty coverage", () => check(inventory, core, work, ["mode: atomic\n", ...fullCoverage.slice(1)])],
  ["invalid operator coverage", () => check(inventory, core, work, [...fullCoverage.slice(1), "mode: atomic\n"])],
])
  test(`result validation refuses ${fault}`, () => assert.throws(change));
/** Serialize one independent Go event stream, including its final line terminator. */
function jsonLines(events) {
  return events.map((e) => JSON.stringify(e)).join("\n") + "\n";
}

/** Assert malformed evidence refusal without changing the other inputs. */
function assertMalformed(text) {
  assert.throws(() =>
    checkCohorts(
      [jsonLines(inventory), text, jsonLines(commerce), jsonLines(payments), jsonLines(projects), jsonLines(statements), jsonLines(requestsAndAppointments), jsonLines(work), jsonLines(workReviews), jsonLines(leases), jsonLines(leaseClaims), jsonLines(suggestions), jsonLines(suggestionLeases), jsonLines(automaticSuggestions), jsonLines(privateFlows), jsonLines(agreements), jsonLines(retention), jsonLines(operatorFlows), jsonLines(operatorInbox), jsonLines(contactMigration), jsonLines(journeys), jsonLines(broker), jsonLines(projectLifecycle)],
      fullCoverage,
    ),
  );
}

test("malformed or truncated test output is not evidence", () => {
  for (const text of ["{", "{}\n", core.map((e) => JSON.stringify(e)).join("\n") + "\n{"]) {
    assertMalformed(text);
  }
});
test("malformed-input refusal control fails if the suspect stream is actually valid", () => {
  assert.throws(() => assertMalformed(jsonLines(core)), assert.AssertionError);
});

test("public diagnostics identify a fixed reason but never include assertion input diffs", () => {
  const reason = "test cohort must exactly match compiled inventory";
  const error = new assert.AssertionError({
    actual: ["FICTIONAL_PRIVATE_SENTINEL"],
    expected: [],
    operator: "deepStrictEqual",
    message: reason,
  });
  assert.match(error.message, /FICTIONAL_PRIVATE_SENTINEL/);
  assert.equal(failureDiagnostic(error), "Ordinary Go cohort evidence is incomplete or failed: " + reason);
});
test("parser, OS and unknown/generated assertion diagnostics remain generic", () => {
  const generic = "Ordinary Go cohort evidence is incomplete or failed.";
  for (const error of [
    new SyntaxError("FICTIONAL_PRIVATE_SENTINEL"),
    new Error("FICTIONAL_PRIVATE_SENTINEL"),
    new assert.AssertionError({ actual: "FICTIONAL_PRIVATE_SENTINEL", expected: "other", operator: "strictEqual" }),
    new assert.AssertionError({ message: "FICTIONAL_PRIVATE_SENTINEL" }),
  ])
    assert.equal(failureDiagnostic(error), generic);
});

test("actual CLI diagnostics identify refusals without echoing evidence or private paths", (t) => {
  const dir = join(evidenceFile(t), "..");
  for (const [name, contents] of Object.entries({
    "test-inventory.jsonl": jsonLines(inventory),
    "test-core.jsonl": jsonLines(core),
    "test-commerce.jsonl": jsonLines(commerce),
    "test-payments.jsonl": jsonLines(payments),
    "test-projects.jsonl": jsonLines(projects),
    "test-statements.jsonl": jsonLines(statements),
    "test-requests-appointments.jsonl": jsonLines(requestsAndAppointments),
    "test-work.jsonl": jsonLines(work),
    "test-work-reviews.jsonl": jsonLines(workReviews),
    "test-leases.jsonl": jsonLines(leases),
    "test-lease-claims.jsonl": jsonLines(leaseClaims),
    "test-suggestions.jsonl": jsonLines(suggestions),
    "test-suggestion-leases.jsonl": jsonLines(suggestionLeases),
    "test-automatic-suggestions.jsonl": jsonLines(automaticSuggestions),
    "test-private.jsonl": jsonLines(privateFlows),
    "test-agreements.jsonl": jsonLines(agreements),
    "test-retention.jsonl": jsonLines(retention),
    "test-operator.jsonl": jsonLines(operatorFlows),
    "test-operator-inbox.jsonl": jsonLines(operatorInbox),
    "test-contact-migration.jsonl": jsonLines(contactMigration),
    "test-journeys.jsonl": jsonLines(journeys),
    "test-broker.jsonl": jsonLines(broker),
    "test-project-lifecycle.jsonl": jsonLines(projectLifecycle),
    "coverage-core.out": coverage,
    "coverage-commerce.out": coverage,
    "coverage-payments.out": coverage,
    "coverage-projects.out": coverage,
    "coverage-statements.out": coverage,
    "coverage-requests-appointments.out": coverage,
    "coverage-work.out": coverage,
    "coverage-work-reviews.out": coverage,
    "coverage-leases.out": coverage,
    "coverage-lease-claims.out": coverage,
    "coverage-suggestions.out": coverage,
    "coverage-suggestion-leases.out": coverage,
    "coverage-automatic-suggestions.out": coverage,
    "coverage-private.out": coverage,
    "coverage-agreements.out": coverage,
    "coverage-retention.out": coverage,
    "coverage-operator.out": coverage,
    "coverage-operator-inbox.out": coverage,
    "coverage-contact-migration.out": coverage,
    "coverage-journeys.out": coverage,
    "coverage-broker.out": coverage,
    "coverage-project-lifecycle.out": coverage,
  }))
    fs.writeFileSync(join(dir, name), contents);
  /** Execute the real CLI in an owned private fixture directory. */
  const run = (...families) => {
    const script = fileURLToPath(new URL("./identity-cohorts.mjs", import.meta.url));
    const result = spawnSync(process.execPath, [script, ...families], {
      cwd: dir,
      encoding: "utf8",
      timeout: 3000,
    });
    assert.ifError(result.error);
    return result;
  };
  assert.equal(run().status, 0, "all unrelated inputs must be valid first");
  assert.match(run("core").stdout, /: 4 tests in 1 packages; core=4;/);
  assert.match(run("commerce", "leases").stdout, /: 4 tests in 1 packages; commerce=3, leases=1;/);
  assert.match(run("retention", "contact-migration", "broker").stdout, /: 6 tests in 1 packages; retention=2, contact-migration=3, broker=1;/);
  assert.match(run("operator", "operator-inbox", "statements").stdout, /: 4 tests in 1 packages; statements=2, operator=1, operator-inbox=1;/);
  assert.match(run("requests-appointments", "projects", "journeys").stdout, /: 6 tests in 1 packages; projects=3, requests-appointments=2, journeys=1;/);
  assert.match(run("private", "agreements", "payments").stdout, /: 11 tests in 1 packages; payments=2, private=4, agreements=5;/);
  assert.match(run("work", "work-reviews", "lease-claims", "project-lifecycle").stdout, /: 13 tests in 1 packages; work=4, work-reviews=1, lease-claims=4, project-lifecycle=4;/);
  assert.match(run("suggestions", "suggestion-leases", "automatic-suggestions").stdout, /: 4 tests in 1 packages; suggestions=1, suggestion-leases=2, automatic-suggestions=1;/);
  const unknown = run("FICTIONAL_PRIVATE_SENTINEL");
  assert.equal(unknown.status, 1);
  assert.equal(
    unknown.stderr.trim(),
    "Ordinary Go cohort evidence is incomplete or failed: requested families must be known and distinct",
  );
  fs.writeFileSync(
    join(dir, "test-core.jsonl"),
    jsonLines(core.map((e) => ({ ...e, Package: "example.test/FICTIONAL_PRIVATE_SENTINEL" }))),
  );
  const assertion = run();
  assert.equal(assertion.status, 1);
  assert.equal(
    assertion.stderr.trim(),
    "Ordinary Go cohort evidence is incomplete or failed: every module package must be examined",
  );
  fs.writeFileSync(join(dir, "test-core.jsonl"), '{"FICTIONAL_PRIVATE_SENTINEL":');
  const syntax = run();
  assert.equal(syntax.status, 1);
  assert.equal(syntax.stderr.trim(), "Ordinary Go cohort evidence is incomplete or failed.");
  fs.unlinkSync(join(dir, "test-core.jsonl"));
  const missing = run();
  assert.equal(missing.status, 1);
  assert.equal(missing.stderr.trim(), "Ordinary Go cohort evidence is incomplete or failed.");
  for (const result of [assertion, syntax, missing]) {
    assert.doesNotMatch(result.stdout + result.stderr, /FICTIONAL_PRIVATE_SENTINEL/);
    assert.ok(!result.stderr.includes(dir));
  }
});

/** Own and clean one private temporary file tree for descriptor tests. */
function evidenceFile(t) {
  const dir = fs.mkdtempSync(join(tmpdir(), "identity-evidence-"));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const path = join(dir, "evidence");
  fs.writeFileSync(path, "original evidence");
  return path;
}

/** Inject a deterministic race after the actual metadata API, restoring both APIs afterward. */
function afterMetadata(change, run) {
  const originals = { statSync: fs.statSync, fstatSync: fs.fstatSync };
  const restore = () => {
    Object.assign(fs, originals);
    syncBuiltinESMExports();
  };
  for (const name of Object.keys(originals))
    fs[name] = (...args) => {
      const result = originals[name](...args);
      restore();
      change();
      return result;
    };
  syncBuiltinESMExports();
  try {
    run();
  } finally {
    restore();
  }
}

test("evidence reads the opened file, not a replacement swapped after metadata inspection", (t) => {
  const path = evidenceFile(t);
  afterMetadata(
    () => {
      fs.renameSync(path, path + ".original");
      fs.writeFileSync(path, "unchecked replacement");
    },
    () => assert.equal(readEvidence(path), "original evidence"),
  );
});
test("evidence refuses symlinks instead of checking and following their targets", (t) => {
  const path = evidenceFile(t);
  fs.symlinkSync(path, path + ".link");
  assert.throws(() => readEvidence(path + ".link"));
});
test("evidence enforces its byte bound even when a checked file grows before the read", (t) => {
  const path = evidenceFile(t);
  afterMetadata(
    () => fs.truncateSync(path, 16 * 1024 * 1024 + 1),
    () => assert.throws(() => readEvidence(path)),
  );
});
test("evidence admits an ordinary file and refuses empty, oversized and directory inputs", (t) => {
  const path = evidenceFile(t);
  assert.equal(readEvidence(path), "original evidence");
  fs.truncateSync(path, 0);
  assert.throws(() => readEvidence(path));
  fs.truncateSync(path, 16 * 1024 * 1024 + 1);
  assert.throws(() => readEvidence(path));
  assert.throws(() => readEvidence(join(path, "..")));
});

test("evidence refuses a FIFO without blocking on its open", (t) => {
  const path = evidenceFile(t) + ".fifo";
  const made = spawnSync("mkfifo", [path], { encoding: "utf8", timeout: 1500 });
  assert.ifError(made.error);
  assert.equal(made.status, 0);
  const result = spawnSync(
    process.execPath,
    [
      "--input-type=module",
      "-e",
      "const {readEvidence}=await import(process.argv[1]); try {readEvidence(process.argv[2]); process.exit(1);} catch {process.exit(0);}",
      new URL("./identity-cohorts.mjs", import.meta.url).href,
      path,
    ],
    { encoding: "utf8", timeout: 1500 },
  );
  assert.ifError(result.error);
  assert.equal(result.status, 0);
});

test("evidence rejects malformed UTF-8 rather than replacing invalid bytes", (t) => {
  const path = evidenceFile(t);
  fs.writeFileSync(path, Buffer.from([0xff]));
  assert.throws(() => readEvidence(path));
});
