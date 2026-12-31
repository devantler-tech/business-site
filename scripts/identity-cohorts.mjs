import assert from "node:assert/strict";
import { closeSync, constants, fstatSync, openSync, readSync } from "node:fs";
import { pathToFileURL } from "node:url";

const workFamily = /^TestWork(Approval|Eligibility|Funding|QueueRevision)/;
const workReviewsFamily = /^TestWorkReview/;
const leasesFamily = /^TestWorkLease/;
const leaseClaimsFamily = /^TestWorkLease(Calls|Claim|Delivery|Storage)/;
const suggestionsFamily = /^TestSuggestion/;
const suggestionLeasesFamily = /^TestSuggestion(Lease|Retention)/;
const automaticSuggestionsFamily = /^TestAutomatic/;
const privateFamily = /^Test(HostedWebsite|Private|Sharing|Website)/;
const agreementsFamily = /^Test(Proposal|Consent|Acceptance|Invoice|Credit)/;
// Card changes to Pace run beside the short retention tests, so payments stay within their time.
const retentionFamily = /^Test(Retention|RestoredCustomerRemoval|CardPace)/;
const operatorInboxFamily = /^TestOperator(Acceptance|Detail|Inbox|Portal|Sees)/;
const operatorFamily = /^TestOperator/;
const contactMigrationFamily = /^Test(Contact|(Actual)?Migration)/;
const commerceFamily = /^Test(Addon|ClientOrder|EarlyStart|Order|NewOrder|HostedOrder|SoftwareOrder|StandaloneOrder|StandaloneSoftware|LaunchStandaloneSoftware|MissingDeliveryWindow|HostedPaceChange|Pace)/;
const paymentsFamily = /^Test(Card|Checkout|MonthlyBilling|Paid|Subscription)/;
// New tests are named as sentences ("A …", "The …"). They run here and don't slow the core tests down.
const statementsFamily = /^TestAn?[A-Z]/;
const projectsFamily = /^Test(The[A-Z]|Code|Offer|Progress)/;
const requestsAppointmentsFamily = /^Test(Appointment|CustomerAppointment|CustomerBooksAnAvailableIntroduction|CustomerRequest|Introduction|Request|ProjectRequest|Service)/;
const journeysFamily = /^Test(Customer|Company|InternalOrder|Portal|RootPortal|WorkspaceInvitation|ReturningCustomerReceivesWorkspaceInvitation|ReviewDispatch|VerifiedProjectHandoff)/;
const brokerFamily = /^Test(Browser|Broker|Machine|Maintenance|Member(IdentityLock|ship)|ProviderVerification|(Production|Staging)ProviderBrowser|SessionMigration|Status|Agent|Only|Sign|Workspace(Picker|Switch))/;
const projectLifecycleFamily = /^Test(Hosting|News|Nobody|StoppedProject|DeliveredProject|ProjectThatNeedsTheCustomer|ProjectFeedback|Workspace(StaysOpen|DeletionWaits)|CompletedProject|CompletingTheProject|ConfirmedHandoff|UncertainProjectEmail|Withdrawal|WithdrawnOrder|Withdrawing|RefundingWithdrawnPace|StripeEnd|Ending|EndForm|Earlier(Hosting|Order)End|OpeningHoursEndWithTheHosting|OtherLanguagesPutEveryPost)/;
const testName = /^(Test|Example|Fuzz)\S*$/;

/** Read complete go test JSON, retaining package completion and top-level test events. */
function parse(text, listing = false) {
  assert.ok(text.length > 0 && text.length <= 16 * 1024 * 1024, "bounded nonempty test output required");
  const packages = new Map();
  for (const line of text.trimEnd().split("\n")) {
    const e = JSON.parse(line);
    assert.ok(
      e && typeof e.Package === "string" && e.Package.length > 0 && typeof e.Action === "string",
      "invalid test event",
    );
    assert.ok(!["fail", "build-fail"].includes(e.Action), "a failed package/test is not evidence");
    if (!packages.has(e.Package))
      packages.set(e.Package, { started: 0, finished: 0, skipped: false, tests: new Map() });
    const p = packages.get(e.Package);
    if (listing && e.Action === "output" && typeof e.Output === "string") {
      const name = e.Output.trimEnd();
      if (testName.test(name)) {
        assert.ok(!name.includes("/") && !p.tests.has(name), "duplicate or nested inventory name");
        p.tests.set(name, { run: 0, pass: 0 });
      }
    }
    if (e.Test !== undefined) {
      assert.equal(listing, false, "listing unexpectedly executed a test");
      assert.ok(typeof e.Test === "string" && testName.test(e.Test), "invalid executed test name");
      assert.notEqual(e.Action, "skip", "a skipped test is not examined input");
      if (e.Test.includes("/")) continue; // Parent execution includes all its subtests.
      if (!p.tests.has(e.Test)) p.tests.set(e.Test, { run: 0, pass: 0 });
      if (e.Action === "run" || e.Action === "pass") p.tests.get(e.Test)[e.Action]++;
    } else if (e.Action === "start") p.started++;
    else if (e.Action === "pass" || e.Action === "skip") {
      p.finished++;
      p.skipped = e.Action === "skip";
    }
  }
  assert.ok(packages.size > 0, "complete package inventory required");
  for (const p of packages.values()) {
    assert.equal(p.started, 1, "package must start once");
    assert.equal(p.finished, 1, "package must finish once");
    if (p.skipped) assert.equal(p.tests.size, 0, "only packages without tests may be skipped");
  }
  return packages;
}

const families = ["core", "commerce", "payments", "projects", "statements", "requests-appointments", "work", "work-reviews", "leases", "lease-claims", "suggestions", "suggestion-leases", "automatic-suggestions", "private", "agreements", "retention", "operator", "operator-inbox", "contact-migration", "journeys", "broker", "project-lifecycle"];

/** Resolve requested families; no request means the complete suite, anything unknown or repeated is refused. */
export function selectFamilies(requested) {
  const selected = requested.length === 0 ? families : requested;
  assert.ok(
    selected.every((family) => families.includes(family)) && new Set(selected).size === selected.length,
    "requested families must be known and distinct",
  );
  return families.filter((family) => selected.includes(family));
}

/** The one family that runs a test. Everything without a family of its own is core. */
function familyOf(test) {
  if (workFamily.test(test)) return "work";
  if (workReviewsFamily.test(test)) return "work-reviews";
  if (leaseClaimsFamily.test(test)) return "lease-claims";
  if (leasesFamily.test(test)) return "leases";
  if (suggestionLeasesFamily.test(test)) return "suggestion-leases";
  if (suggestionsFamily.test(test)) return "suggestions";
  if (automaticSuggestionsFamily.test(test)) return "automatic-suggestions";
  if (privateFamily.test(test)) return "private";
  if (agreementsFamily.test(test)) return "agreements";
  if (retentionFamily.test(test)) return "retention";
  if (operatorInboxFamily.test(test)) return "operator-inbox";
  if (operatorFamily.test(test)) return "operator";
  if (contactMigrationFamily.test(test)) return "contact-migration";
  if (commerceFamily.test(test)) return "commerce";
  if (paymentsFamily.test(test)) return "payments";
  if (projectsFamily.test(test)) return "projects";
  if (statementsFamily.test(test)) return "statements";
  if (requestsAppointmentsFamily.test(test)) return "requests-appointments";
  if (journeysFamily.test(test)) return "journeys";
  if (projectLifecycleFamily.test(test)) return "project-lifecycle";
  return brokerFamily.test(test) ? "broker" : "core";
}

/** Verify the selected real executions against the complete current compiled module inventory. */
export function checkCohorts(outputs, coverage, selected = families) {
  assert.deepEqual(selectFamilies(selected), [...selected], "requested families must be known and distinct");
  assert.equal(outputs.length, selected.length + 1);
  assert.equal(coverage.length, selected.length, "retain every distinct coverage profile");
  for (const profile of coverage) {
    assert.match(
      profile,
      /^mode: atomic\n(?:[^\n]+:\d+\.\d+,\d+\.\d+ \d+ \d+\n)+$/,
      "complete race/atomic coverage profile required",
    );
  }
  const inventory = parse(outputs[0], true);
  const results = outputs.slice(1).map((output) => parse(output));
  const counts = Object.fromEntries(families.map((family) => [family, 0]));
  for (const [index, result] of results.entries()) {
    const cohort = selected[index];
    assert.deepEqual([...result.keys()].sort(), [...inventory.keys()].sort(), "every module package must be examined");
    for (const [name, p] of inventory) {
      const actual = result.get(name);
      const expected = [...p.tests.keys()].filter((test) => {
        const family = familyOf(test);
        return family === cohort;
      });
      assert.deepEqual(
        [...actual.tests.keys()].sort(),
        expected.sort(),
        "test cohort must exactly match compiled inventory",
      );
      if (actual.skipped) assert.ok(p.skipped, "a package with compiled tests cannot be skipped");
      for (const state of actual.tests.values())
        assert.deepEqual(state, { run: 1, pass: 1 }, "each selected test must run and pass exactly once");
      counts[cohort] += expected.length;
    }
  }
  assert.ok(
    selected.every((family) => counts[family] > 0),
    "every selected ordinary family must be nonempty",
  );
  return {
    packages: inventory.size,
    tests: selected.reduce((total, family) => total + counts[family], 0),
    ...counts,
  };
}

/** Read bounded regular-file evidence for the command-line verifier. */
export function readEvidence(path) {
  const limit = 16 * 1024 * 1024;
  assert.ok(
    Number.isInteger(constants.O_NOFOLLOW) && Number.isInteger(constants.O_NONBLOCK),
    "safe evidence-open flags required",
  );
  // Open first without following a final symlink or waiting on a FIFO. Check and
  // read this same descriptor; a later pathname replacement cannot change it.
  const fd = openSync(path, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK);
  try {
    const info = fstatSync(fd);
    assert.ok(info.isFile() && info.size > 0 && info.size <= limit, "bounded regular test evidence required");
    const bytes = Buffer.alloc(limit + 1);
    let used = 0;
    while (used < bytes.length) {
      const count = readSync(fd, bytes, used, bytes.length - used, null);
      if (count === 0) break;
      used += count;
    }
    assert.ok(used > 0 && used <= limit, "test evidence exceeded its byte bound");
    return new TextDecoder("utf-8", { fatal: true }).decode(bytes.subarray(0, used));
  } finally {
    closeSync(fd);
  }
}

/** Produce a public failure diagnostic without reflecting evidence or file paths. */
export function failureDiagnostic(error) {
  // Node appends input diffs even to explicitly supplied AssertionError messages.
  // Admit only a closed fixed first line; never print the complete message.
  const candidate = error instanceof assert.AssertionError ? error.message.split("\n", 1)[0] : undefined;
  const reason = [
    "bounded nonempty test output required",
    "invalid test event",
    "a failed package/test is not evidence",
    "duplicate or nested inventory name",
    "listing unexpectedly executed a test",
    "invalid executed test name",
    "a skipped test is not examined input",
    "complete package inventory required",
    "package must start once",
    "package must finish once",
    "only packages without tests may be skipped",
    "requested families must be known and distinct",
    "retain every distinct coverage profile",
    "complete race/atomic coverage profile required",
    "every module package must be examined",
    "test cohort must exactly match compiled inventory",
    "a package with compiled tests cannot be skipped",
    "each selected test must run and pass exactly once",
    "every selected ordinary family must be nonempty",
    "safe evidence-open flags required",
    "bounded regular test evidence required",
    "test evidence exceeded its byte bound",
  ].find((fixed) => fixed === candidate);
  const prefix = "Ordinary Go cohort evidence is incomplete or failed";
  return reason ? `${prefix}: ${reason}` : `${prefix}.`;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  try {
    const selected = selectFamilies(process.argv.slice(2));
    const result = checkCohorts(
      ["inventory", ...selected].map((family) => readEvidence(`test-${family}.jsonl`)),
      selected.map((family) => readEvidence(`coverage-${family}.out`)),
      selected,
    );
    console.log(
      `Ordinary Go cohorts verified: ${result.tests} tests in ${result.packages} packages; ${selected.map((family) => `${family}=${result[family]}`).join(", ")}; separate atomic coverage profiles retained.`,
    );
  } catch (error) {
    console.error(failureDiagnostic(error));
    process.exitCode = 1;
  }
}
