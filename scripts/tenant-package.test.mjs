// Exercise the rendered application package, not the spelling of its source YAML.
import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { mkdtempSync, cpSync, writeFileSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import test from "node:test";
import * as yaml from "js-yaml";

const root = fileURLToPath(new URL("../", import.meta.url));
const checker = path.join(root, "scripts/check-tenant-package.mjs");
const render = (directory = path.join(root, "deploy")) =>
  execFileSync("kubectl", ["kustomize", directory], { encoding: "utf8", timeout: 15000 });
const check = (input) => spawnSync(process.execPath, [checker], { input, encoding: "utf8", timeout: 5000 });
function assertPackageRejected(documents) {
  const result = check(documents.map((document) => yaml.dump(document)).join("---\n"));
  assert.equal(result.status, 1, result.stdout);
  assert.equal(result.stdout, "");
  return result.stderr;
}

const tenantFixtureLabels = {
  "app.kubernetes.io/managed-by": "kro",
  "fixture.example/namespace-label": "from-graph",
};
function generatedWorkload() {
  const ownership = {
    "app.kubernetes.io/managed-by": "kro",
    "kro.run/instance-id": "00000000-0000-4000-8000-000000000042",
    "kro.run/instance-kind": "WebApp",
    "kro.run/instance-group": "kro.run",
    "kro.run/instance-version": "v1alpha1",
    "kro.run/instance-name": "business-site",
    "kro.run/instance-namespace": "business-site",
    "applyset.kubernetes.io/part-of": `applyset-${"a".repeat(43)}-v1`,
  };
  return [
    ["deployment", "Deployment", "apps/v1", {
      template: { spec: { containers: [{ securityContext: { runAsNonRoot: true } }] } },
    }],
    ["service", "Service", "v1", {}],
    ["httpRoute", "HTTPRoute", "gateway.networking.k8s.io/v1", { hostnames: ["business-site.example.test"] }],
  ].map(([node, kind, apiVersion, spec]) => ({
    kind, apiVersion, spec,
    metadata: { name: "business-site", namespace: "business-site", labels: { ...ownership, "kro.run/node-id": node } },
  }));
}
function admissionFixtures(input, labels = tenantFixtureLabels, objects = generatedWorkload()) {
  const directory = mkdtempSync(path.join(tmpdir(), "tenant-admission-input-"));
  try {
    const graph = path.join(directory, "tenant-graph.yaml");
    const children = path.join(directory, "children.json");
    writeFileSync(graph, yaml.dump({
      kind: "ResourceGraphDefinition",
      spec: { schema: { kind: "Tenant" }, resources: [{
        id: "tenantNamespace",
        template: { apiVersion: "v1", kind: "Namespace", metadata: { labels } },
      }] },
    }));
    writeFileSync(children, JSON.stringify(objects));
    return spawnSync(process.execPath, [path.join(root, "scripts/tenant-admission-fixtures.mjs"), graph, children],
      { input, encoding: "utf8", timeout: 5000 });
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
}

test("generated workload inventory is complete and ownership controls are explicit", () => {
  const source = render();
  const objects = generatedWorkload();
  const result = admissionFixtures(source, tenantFixtureLabels, objects);
  assert.equal(result.status, 0, result.stderr);
  const fixtures = result.stdout.trim().split("\n").map((line) => JSON.parse(line));
  assert.equal(fixtures.length, 82);
  assert.equal(new Set(fixtures.map(({ label }) => label)).size, fixtures.length);
  const generated = fixtures.filter(({ label }) => label.startsWith("generated-"));
  assert.equal(generated.length, 26);
  for (const object of objects) {
    const controls = generated.filter((fixture) => fixture.label.startsWith(`generated-ownership-${object.kind}-`));
    assert.deepEqual(controls.map(({ operation, expected }) => [operation, expected]),
      [["CREATE", "pass"], ["CREATE", "fail"], ["CREATE", "fail"], ["UPDATE", "pass"], ["UPDATE", "fail"], ["UPDATE", "fail"]]);
    assert.deepEqual(controls[0].object, object);
    assert.equal(controls[2].actor, "system:serviceaccount:business-site:business-site");
    assert.equal(controls[3].actor, "system:serviceaccount:kro-system:kro");
    assert.notEqual(controls[4].oldObject.metadata.labels["applyset.kubernetes.io/part-of"],
      object.metadata.labels["applyset.kubernetes.io/part-of"]);
    assert.equal(controls[5].oldObject.metadata.labels["kro.run/instance-id"], undefined);
  }
  for (const fault of [
    (children) => children.pop(),
    (children) => { children[1] = children[0]; },
    (children) => { children[1].metadata.labels["kro.run/instance-id"] = "00000000-0000-4000-8000-000000000043"; },
    (children) => { delete children[2].metadata.labels["applyset.kubernetes.io/part-of"]; },
  ]) {
    const candidate = structuredClone(objects);
    fault(candidate);
    const refused = admissionFixtures(source, tenantFixtureLabels, candidate);
    assert.equal(refused.status, 1);
    assert.equal(refused.stdout, "");
  }
});

test("the real Kustomize package renders deterministically and admits the public runtime", () => {
  let first;
  assert.doesNotThrow(() => { first = render(); }, "the source-owned package must exist and render");
  assert.equal(render(), first);
  assert.ok(yaml.loadAll(first).some((d) => d?.kind === "PodDisruptionBudget"), "each workload needs a drain-safe budget");
  const result = check(first);
  assert.equal(result.status, 0, result.stderr);
  assert.equal(result.stdout, "tenant package: public-only package accepted\n");
});

test("the artifact root renders the production overlay", () => {
  assert.equal(render(), render(path.join(root, "deploy/prod")));
});

function renderedAdmissionContext() {
  const source = render();
  const documents = yaml.loadAll(source);
  const result = admissionFixtures(source);
  assert.equal(result.status, 0, result.stderr);
  const fixtures = result.stdout.trim().split("\n").map((line) => JSON.parse(line));
  return { documents, fixtures };
}

test("admission uses each rendered workload and an isolated refusal control", () => {
  const { documents, fixtures: renderedFixtures } = renderedAdmissionContext();
  const fixtures = renderedFixtures.filter((fixture) => /^(WebApp|Job|CronJob)-/.test(fixture.label));
  assert.equal(fixtures.length, 28);
  assert.equal(new Set(fixtures.map((f) => f.label)).size, 28);
  const denyJob = (object) => { object.spec.template.spec.containers[0].securityContext.privileged = true; };
  for (const [kind, name, policy, deny] of [
    ["WebApp", "business-site", "restrict-tenant-webapps", (object) => { object.spec.name = "fictional-other-tenant"; }],
    ["Job", "business-site-portal-migration", "validate-pod-security", denyJob],
    ...["business-site-portal-retention", "business-site-weekly-numbers", "business-site-customer-retention", "business-site-project-code-check", "bookkeeper"].map((name) => ["CronJob", name, "validate-pod-security", (object) => {
      object.spec.jobTemplate.spec.template.spec.containers[0].securityContext.privileged = true;
    }]),
  ]) {
    const object = documents.find((doc) => doc?.kind === kind && doc.metadata.name === name);
    const negative = structuredClone(object);
    deny(negative);
    const oldObject = structuredClone(object);
    oldObject.metadata.annotations = { ...oldObject.metadata.annotations, "fixture.example/previous": "true" };
    for (const operation of ["CREATE", "UPDATE"]) {
      for (const [expected, target] of [["pass", object], ["fail", negative]]) {
        const label = `${kind}-${name}-${operation}-${expected}`;
        assert.deepEqual(fixtures.find((f) => f.label === label), {
          label,
          object: target,
          actor: "system:serviceaccount:business-site:business-site",
          operation,
          policy,
          expected,
          ...(operation === "UPDATE" ? { oldObject } : {}),
        });
      }
    }
  }
});

test("direct tenant resources carry their rendered objects and actual namespace policy context", () => {
  const { documents, fixtures: renderedFixtures } = renderedAdmissionContext();
  const fixtures = renderedFixtures.filter(({ label }) => !label.startsWith("generated-"));
  assert.equal(fixtures.length, 56);
  assert.equal(new Set(fixtures.map((fixture) => fixture.label)).size, fixtures.length);
  const namespace = { apiVersion: "v1", kind: "Namespace", metadata: {
    name: "business-site", labels: tenantFixtureLabels,
  } };
  for (const [kind, policy, count, field] of [
    ["HTTPRoute", "restrict-tenant-route-hostnames", 2, (object) => object.spec.hostnames],
    ["HTTPRoute", "restrict-webapp-child-ownership", 2, (object) => object.metadata.labels],
    ["SecretStore", "restrict-tenant-secret-stores", 1, (object) =>
      object.spec.provider.vault.auth.kubernetes.serviceAccountRef.namespace],
    ["CiliumNetworkPolicy", "restrict-tenant-network-policies", 2, (object) => object.spec.ingress],
  ]) {
    const targets = documents.filter((doc) => doc?.kind === kind);
    assert.equal(targets.length, count);
    for (const object of targets) {
      for (const operation of ["CREATE", "UPDATE"]) {
        const matches = fixtures.filter((f) => f.policy === policy && f.operation === operation &&
          f.object.kind === kind && f.object.metadata.name === object.metadata.name);
        const admitted = matches.find((f) => f.expected === "pass");
        const refused = matches.find((f) => f.expected === "fail");
        assert.equal(matches.length, 2);
        assert.deepEqual(admitted.object, object, policy);
        assert.notDeepEqual(field(refused.object), field(object), policy);
        for (const request of matches) {
          assert.deepEqual(request.namespaces, [namespace]);
          assert.equal(request.actor, "system:serviceaccount:business-site:business-site");
          if (operation === "UPDATE") assert.equal(request.oldObject.metadata.name, object.metadata.name);
        }
      }
    }
  }
});

test("direct admission refuses a graph without the tenant namespace selector", () => {
  const result = admissionFixtures(render(), { "app.kubernetes.io/managed-by": "fixture" });
  assert.equal(result.status, 1, result.stderr);
  assert.equal(result.stdout, "", "invalid namespace context must not emit admission requests");
  assert.match(result.stderr, /admission: invalid tenant namespace template/);
});

test("direct admission reads the namespace labels from the platform's expression", () => {
  const source = render();
  const fixed = Object.entries(tenantFixtureLabels).map(([key, value]) => `  '${key}': '${value}'`).join(",\n");
  const domain = "schema.spec.?hostedDomain.?domain.orValue('')";
  const expression = `\${{\n${fixed}\n}.merge(${domain} == '' ? {} : {'platform.devantler.tech/hosted-domain': ${domain}})}`;
  const result = admissionFixtures(source, expression);
  assert.equal(result.status, 0, result.stderr);
  assert.equal(result.stdout, admissionFixtures(source).stdout);
  for (const other of [expression.replace("'kro'", "'fixture'"), `\${${fixed}}`, "${schema.spec.labels}"]) {
    const refused = admissionFixtures(source, other);
    assert.equal(refused.status, 1, refused.stderr);
    assert.match(refused.stderr, /admission: invalid tenant namespace template/);
  }
});

test("admission refuses incomplete, ambiguous, or misdirected workload input", () => {
  const source = yaml.loadAll(render());
  const invalid = [
    source.filter((doc) => doc?.kind !== "Job"),
    [...source, source.find((doc) => doc?.kind === "CronJob")],
    source.filter((doc) => doc?.metadata?.name !== "business-site-portal"),
  ];
  for (const [kind, field, value] of [
    ["WebApp", "apiVersion", "different.example/v1"],
    ["Job", "name", "another-job"],
    ["CronJob", "namespace", "business-site-dev"],
  ]) {
    const docs = structuredClone(source);
    const object = docs.find((doc) => doc?.kind === kind);
    if (field === "apiVersion") object[field] = value;
    else object.metadata[field] = value;
    invalid.push(docs);
  }
  for (const docs of invalid) {
    const result = admissionFixtures(docs.map((doc) => yaml.dump(doc)).join("---\n"));
    assert.equal(result.status, 1, result.stderr);
    assert.equal(result.stdout, "", "invalid input must not emit a partial admission set");
    assert.match(result.stderr, /admission: (missing or duplicate|unexpected identity)/);
  }
});

test("Bookkeeper runs once for one mail and keeps its credentials outside the package", () => {
  const resources = yaml.loadAll(render());
  const cron = resources.find((d) => d.kind === "CronJob" && d.metadata.name === "bookkeeper");
  assert.equal(cron.metadata.namespace, "business-site");
  assert.equal(cron.spec.schedule, "15 6 3 1 *", "a date, so the trial runs once");
  assert.equal(cron.spec.suspend, false);
  const [collector] = cron.spec.jobTemplate.spec.template.spec.containers;
  assert.deepEqual(collector.args.filter((arg) => arg.startsWith("--limit")), ["--limit=1"]);
  assert.ok(collector.args.includes("--summary-file=/dev/termination-log"), "its counts are readable afterwards");
  assert.ok(!resources.some((d) => ["SecretStore", "Secret", "ExternalSecret"].includes(d.kind) &&
    d.metadata.name === "bookkeeper"), "Platform delivers the credentials, not this package");

  const inputs = yaml.loadAll(render(path.join(root, "deploy/bookkeeper/credentials")));
  assert.deepEqual(inputs.map((d) => d.kind).sort(), ["ExternalSecret", "SecretStore", "ServiceAccount"]);
  assert.ok(inputs.every((d) => d.metadata.namespace === "business-site"));
  const store = inputs.find((d) => d.kind === "SecretStore");
  assert.deepEqual(store.spec.provider.vault.auth.kubernetes, {
    mountPath: "kubernetes",
    role: "bookkeeper-prod",
    serviceAccountRef: { name: "bookkeeper-secret-reader" },
  });
  const sa = inputs.find((d) => d.kind === "ServiceAccount");
  assert.equal(sa.metadata.name, "bookkeeper-secret-reader");
  assert.equal(sa.automountServiceAccountToken, false);
  const secret = inputs.find((d) => d.kind === "ExternalSecret");
  assert.deepEqual(secret.spec.secretStoreRef, { name: "bookkeeper", kind: "SecretStore" });
  assert.deepEqual(secret.spec.target, { name: "bookkeeper", creationPolicy: "Owner" });
  assert.deepEqual(secret.spec.data, ["mail-user", "mail-password", "numina-api-key", "since"].map((key) => ({
    secretKey: key,
    remoteRef: { key: "apps/bookkeeper/prod", property: key },
  })));
});

test("the signed tenant package migrates only the portal with isolated inputs", () => {
  const documents = yaml.loadAll(render());
  const app = documents.find((document) => document.kind === "WebApp");
  const jobs = documents.filter((document) => document.kind === "Job");
  assert.deepEqual(jobs.map((job) => job.metadata.name), ["business-site-portal-migration"]);
  const [job] = jobs;
  const pod = job.spec.template.spec;
  assert.equal(job.metadata.namespace, "business-site");
  assert.equal(job.spec.template.metadata.labels["app.kubernetes.io/name"], "business-site-portal-migration");
  assert.equal(pod.automountServiceAccountToken, false);
  assert.equal(pod.containers[0].image, app.spec.image);
  assert.deepEqual(pod.containers[0].args, [
    "--migrate", "--migration-database-projection", "/run/portal-migration/database-url",
    "--runtime-role", "portal_web",
  ]);
  assert.deepEqual(pod.volumes.filter((volume) => volume.secret).map((volume) => volume.secret.secretName), [
    "business-site-portal-db-migration",
  ]);
  assert.ok(app.spec.secretProjections.every((projection) => projection.secretName !== "business-site-portal-db-migration"));
});

test("the rendered network policy allows only the billing APIs, Stripe's invoice files and the EU VAT number check on HTTPS", () => {
  const network = yaml.loadAll(render()).find((d) => d?.kind === "CiliumNetworkPolicy" && d.metadata.name === "business-site");
  // One named-destination rule keeps egress default deny for every other peer.
  assert.deepEqual(network.spec.egress, [{
    toFQDNs: [{ matchName: "api.numina.app" }, { matchName: "api.stripe.com" }, { matchName: "pay.stripe.com" }, { matchName: "files.stripe.com" }, { matchName: "invoice.stripe.com" }, { matchName: "invoicedata.stripe.com" }, { matchName: "stripe-upload-api.s3.us-west-1.amazonaws.com" }, { matchName: "ec.europa.eu" }],
    toPorts: [{ ports: [{ port: "443", protocol: "TCP" }] }],
  }]);
  assert.equal(network.spec.enableDefaultDeny, undefined);
});

test("the signed tenant package delegates runtime secret synchronization to Platform", () => {
  const docs = yaml.loadAll(render());
  assert.ok(!docs.some((d) => ["ExternalSecret", "Secret"].includes(d?.kind)));
});

test("the rendered package projects the platform's runtime Secret with portal settings", () => {
  const docs = yaml.loadAll(render());
  const store = docs.find((d) => d?.kind === "SecretStore");
  const app = docs.find((d) => d?.kind === "WebApp");
  // Platform composes business-site-runtime and uses this namespaced store for company inputs.
  assert.equal(store.metadata.namespace, "business-site");
  assert.equal(store.spec.provider.vault.auth.kubernetes.role, "business-site");
  assert.deepEqual(store.spec.provider.vault.auth.kubernetes.serviceAccountRef, { name: "business-site" });
  assert.deepEqual(app.spec.secretProjections, [{
    secretName: "business-site-runtime",
    items: [
      "disclosure", "portal-settings", "portal-client-secret", "portal-database-ca",
      "smtp-username", "smtp-password", "portal-zitadel-token", "portal-stalwart-booking",
      "portal-company-stripe-key", "portal-company-stripe-webhook-secret", "numina-api-key",
      "stripe-api-key", "stripe-webhook-secret", "portal-github-app",
    ].map((path) => ({ key: path === "disclosure" ? "company-disclosure" : path, path })),
  }]);
  // Each projected file the runtime reads is a path the projection actually supplies.
  for (const flag of ["--company-disclosure-projection", "--portal-settings-projection"]) {
    const file = app.spec.args[app.spec.args.indexOf(flag) + 1];
    assert.ok(app.spec.secretProjections[0].items.some((item) => `/run/webapp-inputs/${item.path}` === file), flag);
  }
  assert.equal(check(render()).status, 0);
});

test("the disruption budget admits two or three replicas", () => {
  for (const replicas of [2, 3]) {
    const docs = yaml.loadAll(render());
    docs.find((d) => d?.kind === "WebApp").spec.replicas = replicas;
    const result = check(docs.map((d) => yaml.dump(d)).join("---\n"));
    assert.equal(result.status, 0, result.stderr);
  }
});

test("the real admission command accepts the exact proposed staging destination", () => {
  const docs = yaml.loadAll(render());
  docs.find((d) => d?.kind === "WebApp").spec.host = "business-site.platform.devantler.tech";
  const result = check(docs.map((d) => yaml.dump(d)).join("---\n"));
  assert.equal(result.status, 0, result.stderr);
  assert.equal(result.stdout, "tenant package: public-only package accepted\n");
});

for (const host of [
  "business-site.example.invalid",
  "devantler.tech",
  "www.devantler.tech",
  "*.platform.devantler.tech",
  "business-site.*.devantler.tech",
  "business-site.platform.devantler.tech.attacker.invalid",
  "business-site.platform.devantler.tech.",
  "BUSINESS-SITE.platform.devantler.tech",
  "wedding.platform.devantler.tech",
  "business-site.platform.lan",
  "",
]) {
  test(`the real admission command refuses the unapproved hostname ${JSON.stringify(host)}`, () => {
    const docs = yaml.loadAll(render());
    docs.find((d) => d?.kind === "WebApp").spec.host = host;
    const stderr = assertPackageRejected(docs);
    assert.equal(stderr, "tenant package: rejected input; review the public-only package contract\n");
  });
}

// Each mutation names a distinct forbidden capability or runtime failure.
for (const [name, mutate] of [
  ["an extra Secret resource", (d) => d.push({ apiVersion: "v1", kind: "Secret", metadata: { name: "extra" } })],
  ["a foreign namespace", (d) => { d[0].metadata.namespace = "foreign"; }],
  ["a missing namespace", (d) => { delete d[0].metadata.namespace; }],
  ["a mutable image tag", (d) => { d[0].spec.image = "ghcr.io/devantler-tech/business-site:latest"; }],
  ["a foreign image", (d) => { d[0].spec.image = `ghcr.io/other/business-site@sha256:${"a".repeat(64)}`; }],
  ["an unverified same-repository image digest", (d) => { d[0].spec.image = `ghcr.io/devantler-tech/business-site@sha256:${"a".repeat(64)}`; }],
  ["a production hostname", (d) => { d[0].spec.host = "devantler.tech"; }],
  ["an unknown schema field", (d) => { d[0].spec.command = ["/bin/sh"]; }],
  ["portal activation input", (d) => { d[0].spec.env = [{ name: "PORTAL_IDENTITY", value: "true" }]; }],
  ["migration arguments", (d) => { d[0].spec.args = ["--migrate", "--migration-database-file", "/private/db"]; }],
  ["a broken public directory", (d) => { d[0].spec.args[1] = "/missing"; }],
  ["root execution", (d) => { d[0].spec.runAsUser = 0; }],
  ["a foreign primary group", (d) => { d[0].spec.runAsGroup = 65533; }],
  ["a writable root", (d) => { d[0].spec.readOnlyRootFilesystem = false; }],
  ["a wrong probe", (d) => { d[0].spec.probePath = "/portal/sign-in"; }],
  ["a wrong service port", (d) => { d[0].spec.port = 3000; }],
  ["unbounded memory", (d) => { d[0].spec.memoryLimit = "4Gi"; }],
  ["zero replicas", (d) => { d[0].spec.replicas = 0; }],
  ["one replica under a one-unavailable budget", (d) => { d[0].spec.replicas = 1; }],
  ["missing disclosure", (d) => { d[0].spec.secretProjections = []; }],
  ["an extra private key", (d) => { d[0].spec.secretProjections[0].items.push({ key: "db", path: "db" }); }],
  ["a traversal projection", (d) => { d[0].spec.secretProjections[0].items[0].path = "../disclosure"; }],
  ["an additional Secret projection", (d) => { d[0].spec.secretProjections.push({ secretName: "other", items: [] }); }],
  ["the retired disclosure-only Secret", (d) => { d[0].spec.secretProjections[0].secretName = "business-site-disclosure"; }],
  ["a foreign runtime Secret", (d) => { d[0].spec.secretProjections[0].secretName = "other-runtime"; }],
  ["a missing portal settings item", (d) => { d[0].spec.secretProjections[0].items.splice(1, 1); }],
  ["a missing portal client secret item", (d) => { d[0].spec.secretProjections[0].items.splice(2, 1); }],
  ["a missing database trust item", (d) => { d[0].spec.secretProjections[0].items.splice(3, 1); }],
  ["a missing Stalwart booking item", (d) => {
    const projection = d[0].spec.secretProjections[0];
    projection.items = projection.items.filter((item) => item.key !== "portal-stalwart-booking");
  }],
  ["a missing company Stripe API key item", (d) => {
    const projection = d[0].spec.secretProjections[0];
    projection.items = projection.items.filter((item) => item.key !== "portal-company-stripe-key");
  }],
  ["a company Stripe signing secret at a different path", (d) => {
    const items = d[0].spec.secretProjections[0].items;
    items.find((item) => item.key === "portal-company-stripe-webhook-secret").path = "stripe-webhook-secret";
  }],
  ["a missing Numina invoice key item", (d) => {
    const projection = d[0].spec.secretProjections[0];
    projection.items = projection.items.filter((item) => item.key !== "numina-api-key");
  }],
  ["a Numina invoice key at a different path", (d) => {
    const items = d[0].spec.secretProjections[0].items;
    items.find((item) => item.key === "numina-api-key").path = "numina-token";
  }],
  ["a missing live Stripe key item", (d) => {
    const projection = d[0].spec.secretProjections[0];
    projection.items = projection.items.filter((item) => item.key !== "stripe-api-key");
  }],
  ["the test signing secret in the live file", (d) => {
    const items = d[0].spec.secretProjections[0].items;
    items.find((item) => item.path === "stripe-webhook-secret").key = "portal-company-stripe-webhook-secret";
  }],
  ["a missing GitHub App item", (d) => {
    const projection = d[0].spec.secretProjections[0];
    projection.items = projection.items.filter((item) => item.key !== "portal-github-app");
  }],
  ["a GitHub App file at a different path", (d) => {
    const items = d[0].spec.secretProjections[0].items;
    items.find((item) => item.key === "portal-github-app").path = "github-app";
  }],
  ["a migration credential item", (d) => { d[0].spec.secretProjections[0].items.push({ key: "migration-database", path: "migration-database" }); }],
  ["a renamed settings path", (d) => { d[0].spec.secretProjections[0].items[1].path = "settings"; }],
  ["a settings key projected at another key's path", (d) => { d[0].spec.secretProjections[0].items[1].key = "portal-client-secret"; }],
  ["a missing settings argument", (d) => { d[0].spec.args.splice(d[0].spec.args.indexOf("--portal-settings-projection"), 2); }],
  ["settings outside the projection", (d) => { d[0].spec.args[d[0].spec.args.indexOf("--portal-settings-projection") + 1] = "/tmp/portal-settings"; }],
  ["a repeated settings argument", (d) => { d[0].spec.args.push("--portal-settings-projection", "/run/webapp-inputs/portal-settings"); }],
  ["an unapproved upstream logout endpoint", (d) => { d[0].spec.args[d[0].spec.args.indexOf("--portal-upstream-logout-url") + 1] = "https://foreign.example.invalid/end"; }],
  ["a different upstream logout client", (d) => { d[0].spec.args[d[0].spec.args.indexOf("--portal-upstream-logout-client-id") + 1] = "123"; }],
  ["a one-shot invitation argument", (d) => { d[0].spec.args.push("--portal-invite"); }],
  ["world ingress", (d) => { d[1].spec.ingress[0].fromEntities = ["world"]; }],
  ["extra egress", (d) => { d[1].spec.egress = [{ toEntities: ["world"] }]; }],
  ["an empty egress list without default-deny enforcement", (d) => { d[1].spec.egress = []; }],
  ["an omitted egress policy", (d) => { delete d[1].spec.egress; }],
  ["disabled egress default deny", (d) => { d[1].spec.enableDefaultDeny = { egress: false }; }],
  ["an all-pod selector", (d) => { d[1].spec.endpointSelector = {}; }],
  ["a missing disruption budget", (d) => { d.splice(2, 1); }],
  ["a foreign disruption-budget namespace", (d) => { d[2].metadata.namespace = "foreign"; }],
  ["an empty disruption-budget selector", (d) => { d[2].spec.selector = {}; }],
  ["a budget selecting another workload", (d) => { d[2].spec.selector.matchLabels["app.kubernetes.io/name"] = "other"; }],
  ["a drain-blocking budget", (d) => { d[2].spec.maxUnavailable = 0; }],
  ["a percentage budget", (d) => { d[2].spec.maxUnavailable = "50%"; }],
  ["a conflicting minimum-available budget", (d) => { d[2].spec.minAvailable = 1; }],
  ["a missing namespaced store", (d) => { d.splice(3, 1); }],
  ["a retired disclosure synchronization", (d) => { d.push({
    apiVersion: "external-secrets.io/v1",
    kind: "ExternalSecret",
    metadata: { name: "business-site-disclosure", namespace: "business-site" },
  }); }],
  ["a duplicate store", (d) => { d.push(structuredClone(d[3])); }],
  ["a foreign store namespace", (d) => { d[3].metadata.namespace = "foreign"; }],
  ["the shared infrastructure role", (d) => { d[3].spec.provider.vault.auth.kubernetes.role = "external-secrets"; }],
  ["a missing store service account", (d) => { delete d[3].spec.provider.vault.auth.kubernetes.serviceAccountRef; }],
  ["a foreign service account", (d) => { d[3].spec.provider.vault.auth.kubernetes.serviceAccountRef.name = "other"; }],
  ["a cross-namespace service account", (d) => { d[3].spec.provider.vault.auth.kubernetes.serviceAccountRef.namespace = "other"; }],
  ["token-based store authentication", (d) => { d[3].spec.provider.vault.auth = { tokenSecretRef: { name: "other", key: "token" } }; }],
  ["a foreign vault endpoint", (d) => { d[3].spec.provider.vault.server = "https://other.invalid"; }],
  ["a different vault mount", (d) => { d[3].spec.provider.vault.path = "other"; }],
  ["a different vault version", (d) => { d[3].spec.provider.vault.version = "v1"; }],
  ["a different authentication mount", (d) => { d[3].spec.provider.vault.auth.kubernetes.mountPath = "other"; }],
  ["public pages served on the portal host", (d) => { d[0].spec.args = d[0].spec.args.slice(0, 6); }],
  ["swapped public and portal hosts", (d) => { d[0].spec.args.splice(6, 4, "--public-host", "portal.devantler.tech", "--portal-host", "devantler.tech"); }],
  ["a missing portal route", (d) => { d.splice(4, 1); }],
  ["a missing public route", (d) => { d.splice(5, 1); }],
  ["a third route", (d) => { const extra = structuredClone(d[4]); extra.metadata.name = "business-site-extra"; d.push(extra); }],
  ["a route claiming another hostname", (d) => { d[5].spec.hostnames.push("evil.devantler.tech"); }],
  ["a portal route on the public listener", (d) => { d[4].spec.parentRefs[0].sectionName = "https-devantler-tech"; }],
  ["a route on the shared platform listener", (d) => { d[5].spec.parentRefs[0].sectionName = "https"; }],
  ["a route to another backend", (d) => { d[4].spec.rules[0].backendRefs[0].name = "other"; }],
  ["a route with a request filter", (d) => { d[5].spec.rules[0].filters = [{ type: "RequestRedirect", requestRedirect: { hostname: "evil.example" } }]; }],
  ["a route in another namespace", (d) => { d[4].metadata.namespace = "foreign"; }],
  ["a billing key projected into the WebApp", (d) => { d[0].spec.secretProjections = [{ secretName: "business-site-stripe", items: [{ key: "api-key", path: "stripe-api-key" }] }]; }],
  ["a third billing API", (d) => { d[1].spec.egress[0].toFQDNs.push({ matchName: "api.example.invalid" }); }],
  ["a billing API wildcard", (d) => { d[1].spec.egress[0].toFQDNs[1] = { matchPattern: "*.stripe.com" }; }],
  ["a catch-all name pattern", (d) => { d[1].spec.egress[0].toFQDNs = [{ matchPattern: "*" }]; }],
  ["plain-HTTP billing egress", (d) => { d[1].spec.egress[0].toPorts[0].ports[0].port = "80"; }],
  ["an extra billing port", (d) => { d[1].spec.egress[0].toPorts[0].ports.push({ port: "8443", protocol: "TCP" }); }],
  ["port-only billing egress", (d) => { delete d[1].spec.egress[0].toFQDNs; }],
  ["unrestricted billing ports", (d) => { delete d[1].spec.egress[0].toPorts; }],
  ["a second egress rule", (d) => { d[1].spec.egress.push(structuredClone(d[1].spec.egress[0])); }],
  ["the previous egress-free policy", (d) => { d[1].spec.egress = [{}]; }],
  ["a missing migration Job", (d) => { d.splice(6, 1); }],
  ["a second migration Job", (d) => { const extra = structuredClone(d[6]); extra.metadata.name = "business-site-extra"; d.push(extra); }],
  ["a migration Job outside the tenant", (d) => { d[6].metadata.namespace = "business-site-dev"; }],
  ["a migration Job on another image", (d) => { d[6].spec.template.spec.containers[0].image = `ghcr.io/devantler-tech/business-site@sha256:${"a".repeat(64)}`; }],
  ["a mutable migration image tag", (d) => { d[6].spec.template.spec.containers[0].image = "ghcr.io/devantler-tech/business-site:latest"; }],
  ["a migration Job that serves the web", (d) => { d[6].spec.template.spec.containers[0].args = structuredClone(d[0].spec.args); }],
  ["the strict file option, which cannot read a Secret projection", (d) => { d[6].spec.template.spec.containers[0].args[1] = "--migration-database-file"; }],
  ["a migration without the web role grant", (d) => { d[6].spec.template.spec.containers[0].args.splice(3, 2); }],
  ["a migration granting another role", (d) => { d[6].spec.template.spec.containers[0].args[4] = "portal_migrator"; }],
  ["a migration Job running as root", (d) => { d[6].spec.template.spec.securityContext.runAsUser = 0; }],
  ["a migration Job without its file group", (d) => { delete d[6].spec.template.spec.securityContext.fsGroup; }],
  ["a migration Job with a service-account token", (d) => { d[6].spec.template.spec.automountServiceAccountToken = true; }],
  ["a disk-backed migration temp directory", (d) => { delete d[6].spec.template.spec.volumes[1].emptyDir.medium; }],
  ["a writable migration root", (d) => { d[6].spec.template.spec.containers[0].securityContext.readOnlyRootFilesystem = false; }],
  ["a group-readable migration Secret mode", (d) => { d[6].spec.template.spec.volumes[0].secret.defaultMode = 0o440; }],
  ["the web runtime Secret in the migration Job", (d) => { d[6].spec.template.spec.volumes[0].secret.secretName = "business-site-runtime"; }],
  ["an extra migration Secret item", (d) => { d[6].spec.template.spec.volumes[0].secret.items.push({ key: "password", path: "password" }); }],
  ["migration input from the environment", (d) => { d[6].spec.template.spec.containers[0].envFrom = [{ secretRef: { name: "business-site-portal-db-migration" } }]; }],
  ["unbounded migration retries", (d) => { d[6].spec.backoffLimit = 10; }],
  ["no migration deadline", (d) => { delete d[6].spec.activeDeadlineSeconds; }],
  ["a migration Job Flux cannot recreate", (d) => { delete d[6].metadata.annotations; }],
  ["a migration pod labelled as the web workload", (d) => { d[6].spec.template.metadata.labels["app.kubernetes.io/name"] = "business-site"; }],
  ["a migration container that does not itself refuse root", (d) => { delete d[6].spec.template.spec.containers[0].securityContext.runAsNonRoot; }],
  ["a retention container that does not itself refuse root", (d) => { delete d[7].spec.jobTemplate.spec.template.spec.containers[0].securityContext.runAsNonRoot; }],
  ["a paused Bookkeeper trial", (d) => { d[9].spec.suspend = true; }],
  ["Bookkeeper using the shared web credentials", (d) => {
    d[9].spec.jobTemplate.spec.template.spec.volumes[0].secret.secretName = "business-site-runtime";
  }],
  ["Bookkeeper egress to a different mail host", (d) => {
    d[10].spec.egress[0].toFQDNs[0].matchName = "fixture.example.invalid";
  }],
  ["a missing retention CronJob", (d) => { d.splice(7, 1); }],
  ["a retention CronJob on another image", (d) => { d[7].spec.jobTemplate.spec.template.spec.containers[0].image = `ghcr.io/devantler-tech/business-site@sha256:${"a".repeat(64)}`; }],
  ["a retention CronJob that migrates", (d) => { d[7].spec.jobTemplate.spec.template.spec.containers[0].args = structuredClone(d[6].spec.template.spec.containers[0].args); }],
  ["the strict file option in the retention CronJob", (d) => { d[7].spec.jobTemplate.spec.template.spec.containers[0].args[1] = "--migration-database-file"; }],
  ["overlapping retention runs", (d) => { d[7].spec.concurrencyPolicy = "Allow"; }],
  ["a retention purge more than once a day", (d) => { d[7].spec.schedule = "*/5 * * * *"; }],
  ["retention retries", (d) => { d[7].spec.jobTemplate.spec.backoffLimit = 3; }],
  ["no retention deadline", (d) => { delete d[7].spec.jobTemplate.spec.activeDeadlineSeconds; }],
  ["a retention pod running as root", (d) => { d[7].spec.jobTemplate.spec.template.spec.securityContext.runAsUser = 0; }],
  ["a retention pod with a service-account token", (d) => { d[7].spec.jobTemplate.spec.template.spec.automountServiceAccountToken = true; }],
  ["the web runtime Secret in the retention CronJob", (d) => { d[7].spec.jobTemplate.spec.template.spec.volumes[0].secret.secretName = "business-site-runtime"; }],
  ["a retention pod labelled as the web workload", (d) => { d[7].spec.jobTemplate.spec.template.metadata.labels["app.kubernetes.io/name"] = "business-site"; }],
  ["a Bookkeeper trial that reads more than one mail", (d) => {
    const { args } = d.find((doc) => doc?.kind === "CronJob" && doc.metadata.name === "bookkeeper")
      .spec.jobTemplate.spec.template.spec.containers[0];
    args[args.indexOf("--limit=1")] = "--limit=100";
  }],
  ["a Bookkeeper trial that repeats every day", (d) => {
    d.find((doc) => doc?.kind === "CronJob" && doc.metadata.name === "bookkeeper").spec.schedule = "15 6 * * *";
  }],
  ["a missing weekly numbers CronJob", (d) => { d.splice(12, 1); }],
  ["a weekly numbers CronJob on another image", (d) => { d[12].spec.jobTemplate.spec.template.spec.containers[0].image = `ghcr.io/devantler-tech/business-site@sha256:${"a".repeat(64)}`; }],
  ["a weekly numbers CronJob that purges", (d) => { d[12].spec.jobTemplate.spec.template.spec.containers[0].args[0] = "--retention-purge"; }],
  ["weekly numbers more than once a day", (d) => { d[12].spec.schedule = "*/5 * * * *"; }],
  ["weekly numbers taken from the logs", (d) => { d[12].spec.jobTemplate.spec.template.spec.containers[0].terminationMessagePolicy = "FallbackToLogsOnError"; }],
  ["a weekly numbers pod with a service-account token", (d) => { d[12].spec.jobTemplate.spec.template.spec.automountServiceAccountToken = true; }],
  ["a missing project code check", (d) => { d.splice(8, 1); }],
  ["a project code check on another image", (d) => { d[8].spec.jobTemplate.spec.template.spec.containers[0].image = `ghcr.io/devantler-tech/business-site@sha256:${"a".repeat(64)}`; }],
  ["a project code check that can send mail", (d) => { d[8].spec.jobTemplate.spec.template.spec.volumes[0].projected.sources.push({ serviceAccountToken: { audience: "sts.amazonaws.com", expirationSeconds: 3600, path: "token" } }); }],
  ["a project code check with a cluster token", (d) => { d[8].spec.jobTemplate.spec.template.spec.automountServiceAccountToken = true; }],
  ["a project code check labelled as the web workload", (d) => { d[8].spec.jobTemplate.spec.template.metadata.labels["app.kubernetes.io/name"] = "business-site"; }],
]) {
  test(`the actual rendered package rejects ${name}`, () => {
    const rendered = yaml.loadAll(render());
    // Each target is selected by kind, independent of Kustomize's sort order.
    const named = (kind, name) => rendered.find((d) => d.kind === kind && d.metadata.name === name);
    const docs = ["WebApp", "CiliumNetworkPolicy", "PodDisruptionBudget"].map((kind) => named(kind, "business-site"));
    docs.push(named("SecretStore", "openbao"));
    for (const name of ["business-site-portal", "business-site-public"]) docs.push(named("HTTPRoute", name));
    docs.push(named("Job", "business-site-portal-migration"), named("CronJob", "business-site-portal-retention"),
      named("CronJob", "business-site-project-code-check"), named("CronJob", "bookkeeper"),
      named("CiliumNetworkPolicy", "bookkeeper"), named("CronJob", "business-site-customer-retention"),
      named("CronJob", "business-site-weekly-numbers"));
    assert.equal(check(docs.map((d) => yaml.dump(d)).join("---\n")).status, 0,
      "each refusal must start from a complete accepted package");
    mutate(docs);
    const stderr = assertPackageRejected(docs);
    assert.match(stderr, /^tenant package: rejected /);
  });
}

test("the sign-in deadline check cannot stop, switch identities or disclose logs", () => {
  const input = render();
  assert.equal(check(input).status, 0);
  const changes = [
    ["paused schedule", (cron) => { cron.suspend = true; }],
    ["wrong clock", (cron) => { cron.timeZone = "UTC"; }],
    ["overlap", (cron) => { cron.concurrencyPolicy = "Allow"; }],
    ["automatic retry", (cron) => { cron.jobTemplate.spec.backoffLimit = 1; }],
    ["unobservable failure", (cron) => { cron.failedJobsHistoryLimit = 0; }],
    ["premature cleanup", (cron) => { cron.jobTemplate.spec.ttlSecondsAfterFinished = 1; }],
    ["web identity", (_, pod) => { pod.serviceAccountName = "business-site"; }],
    ["cluster token", (_, pod) => { pod.automountServiceAccountToken = true; }],
    ["extra container", (_, pod) => { pod.containers.push({ name: "extra" }); }],
    ["web inputs", (_, pod) => { pod.volumes[0].secret.secretName = "business-site-runtime"; }],
    ["migration inputs", (_, pod) => { pod.volumes[0].secret.secretName = "business-site-portal-db-migration"; }],
    ["all input keys", (_, pod) => { delete pod.volumes[0].secret.items; }],
    ["extra input", (_, pod) => { pod.volumes[0].secret.items.push({ key: "extra", path: "extra" }); }],
    ["missing input", (_, pod) => { pod.volumes[0].secret.optional = true; }],
    ["unrelated image", (_, pod, container) => { container.image = "fixture.invalid/other:latest"; }],
    ["command override", (_, pod, container) => { container.command = ["other"]; }],
    ["purge", (_, pod, container) => { container.args = ["--retention-purge"]; }],
    ["serving projection", (_, pod, container) => { container.args[1] = "/run/webapp-inputs/portal-settings"; }],
    ["environment inputs", (_, pod, container) => { container.envFrom = [{ secretRef: { name: "other" } }]; }],
    ["log fallback", (_, pod, container) => { container.terminationMessagePolicy = "FallbackToLogsOnError"; }],
  ];
  for (const [name, change] of changes) {
    const docs = yaml.loadAll(input);
    const cron = docs.find((doc) => doc.metadata.name === "business-site-customer-retention").spec;
    const pod = cron.jobTemplate.spec.template.spec;
    change(cron, pod, pod.containers[0]);
    const result = check(docs.map((doc) => yaml.dump(doc)).join("---\n"));
    assert.equal(result.status, 1, name);
    assert.match(result.stderr, /^tenant package: rejected /, name);
  }
});

test("every package pod passes the cluster's pod-security admission rule", () => {
  // Mirrors the platform's Kyverno validate-pod-security policy, which refused
  // v3.9.0's Job for setting runAsNonRoot only at pod level: each container must
  // itself refuse root and privilege escalation and drop ALL capabilities, and
  // the pod must use the RuntimeDefault or Localhost seccomp profile.
  const docs = yaml.loadAll(render());
  const pods = [
    ...docs.filter((d) => d?.kind === "Job").map((d) => d.spec.template.spec),
    ...docs.filter((d) => d?.kind === "CronJob").map((d) => d.spec.jobTemplate.spec.template.spec),
  ];
  assert.equal(pods.length, 6, "the portal migration Job and all five CronJobs");
  for (const pod of pods) {
    assert.ok(["RuntimeDefault", "Localhost"].includes(pod.securityContext?.seccompProfile?.type));
    for (const c of [...(pod.initContainers ?? []), ...pod.containers]) {
      const s = c.securityContext ?? {};
      assert.equal(s.allowPrivilegeEscalation, false, `${c.name} allowPrivilegeEscalation`);
      assert.notEqual(s.privileged, true, `${c.name} privileged`);
      assert.equal(s.runAsNonRoot, true, `${c.name} runAsNonRoot`);
      assert.deepEqual(s.capabilities?.drop, ["ALL"], `${c.name} capabilities`);
    }
  }
});

test("the portal migration and all daily jobs run the image the publisher pins in the WebApp", () => {
  const fixture = mkdtempSync(path.join(tmpdir(), "tenant-package-"));
  try {
    cpSync(path.join(root, "deploy"), fixture, { recursive: true });
    const pinned = `ghcr.io/devantler-tech/business-site@sha256:${"b".repeat(64)}`;
    const appManifest = path.join(fixture, "base/webapp.yaml");
    const app = yaml.load(readFileSync(appManifest, "utf8"));
    for (const file of ["cronjob-customer-retention.yaml", "cronjob-weekly-numbers.yaml", "cronjob-project-code-check.yaml"]) {
      const source = yaml.load(readFileSync(path.join(fixture, "prod", file), "utf8"));
      assert.equal(source.spec.jobTemplate.spec.template.spec.containers[0].image, app.spec.image, file);
    }
    assert.notEqual(app.spec.image, pinned);
    app.spec.image = pinned;
    writeFileSync(appManifest, yaml.dump(app));
    const rendered = yaml.loadAll(render(fixture));
    const jobs = rendered.filter((d) => d?.kind === "Job");
    assert.deepEqual(jobs.map((job) => job.spec.template.spec.containers[0].image), [pinned]);
    const cronJobs = new Map(rendered.filter((d) => d?.kind === "CronJob").map((d) =>
      [d.metadata.name, d.spec.jobTemplate.spec.template.spec.containers[0].image]));
    assert.equal(cronJobs.get("business-site-portal-retention"), pinned);
    assert.equal(cronJobs.get("business-site-weekly-numbers"), pinned);
    assert.equal(cronJobs.get("business-site-customer-retention"), pinned);
    assert.equal(cronJobs.get("business-site-project-code-check"), pinned);
    assert.match(cronJobs.get("bookkeeper"), /^ghcr\.io\/devantler-tech\/bookkeeper@sha256:[a-f0-9]{64}$/);
    const cronSource = yaml.load(readFileSync(path.join(root, "deploy/prod/cronjob-portal-retention.yaml"), "utf8"));
    assert.equal(cronSource.spec.jobTemplate.spec.template.spec.containers[0].image, undefined, "the source CronJob names no image of its own");
    const source = yaml.load(readFileSync(path.join(root, "deploy/prod/job-portal-migration.yaml"), "utf8"));
    assert.equal(source.spec.template.spec.containers[0].image, undefined, "the source Job names no image of its own");
  } finally {
    rmSync(fixture, { recursive: true });
  }
});

test("a local Kustomize overlay cannot smuggle an unsupported resource into validation", () => {
  const fixture = mkdtempSync(path.join(tmpdir(), "tenant-package-"));
  try {
    cpSync(path.join(root, "deploy"), fixture, { recursive: true });
    writeFileSync(path.join(fixture, "extra.yaml"), "apiVersion: v1\nkind: Secret\nmetadata:\n  name: extra\n");
    const config = yaml.load(readFileSync(path.join(root, "deploy/kustomization.yaml"), "utf8"));
    config.resources.push("extra.yaml");
    writeFileSync(path.join(fixture, "kustomization.yaml"), yaml.dump(config));
    assert.equal(check(render(fixture)).status, 1);
  } finally {
    rmSync(fixture, { recursive: true });
  }
});

for (const input of ["", "null\n", "apiVersion: v1\napiVersion: v2\n", "---\n", "a".repeat(262145)]) {
  test(`incomplete/ambiguous input is refused (${input.length} bytes)`, () => {
    const result = check(input);
    assert.equal(result.status, 1);
    assert.equal(result.stdout, "");
    assert.match(result.stderr, /^tenant package: rejected /);
  });
}

/** The real CI execution must gate publication whenever queue evidence is absent. */
function assertCI(workflow) {
  for (const [name, command] of [
    ["test-combined-runtime", "node --test scripts/tenant-package.test.mjs"],
    ["test-production-runtime", "node scripts/tenant-runtime-smoke.test.mjs business-site:production-test"],
  ]) {
    const job = workflow.jobs[name];
    assert.equal(job.needs, "queue");
    assert.equal(job.if, "${{ !cancelled() && needs.queue.outputs.evidence == '' }}");
    const steps = job.steps.filter((step) => step.run === command);
    assert.equal(steps.length, 1);
    assert.equal(steps[0].if, undefined);
    assert.ok(steps[0]["continue-on-error"] == null || steps[0]["continue-on-error"] === false);
    assert.equal(steps[0]["working-directory"], ".");
  }
  const publisher = workflow.jobs["publish-container"];
  for (const name of ["test-combined-runtime", "test-production-runtime"]) {
    assert.ok(publisher.needs.includes(name));
    assert.ok(publisher.if.includes(`needs.${name}.result == 'success'`));
    assert.ok(publisher.if.includes(`needs.${name}.result == 'skipped'`));
    assert.ok(workflow.jobs.status.needs.includes(name));
  }
  assert.equal(workflow.jobs.status.if, "always()");
}

test("actual tenant package and image checks cannot silently become optional in CI", () => {
  const workflow = yaml.load(readFileSync(path.join(root, ".github/workflows/ci.yaml"), "utf8"));
  assertCI(workflow);
  for (const field of ["if", "continue-on-error", "working-directory"]) {
    const changed = structuredClone(workflow);
    const step = changed.jobs["test-production-runtime"].steps.find((s) => s.run?.startsWith("node scripts/tenant-runtime-smoke"));
    step[field] = field === "working-directory" ? "server" : true;
    assert.throws(() => assertCI(changed));
  }
  const missing = structuredClone(workflow);
  missing.jobs["test-production-runtime"].steps = missing.jobs["test-production-runtime"].steps.filter((s) => !s.run?.includes("tenant-runtime-smoke"));
  assert.throws(() => assertCI(missing));
});

function assertAdmissionCI(workflow) {
  const job = workflow.jobs["test-tenant-admission"];
  assert.ok(job, "the native tenant admission job must exist");
  assert.equal(job.if, "${{ !cancelled() && needs.queue.outputs.evidence == '' }}");
  assert.equal(job.needs, "queue");
  assert.equal(job["continue-on-error"], undefined);
  assert.deepEqual(job.permissions, { contents: "read" });
  const source = job.steps.find((step) => step.with?.repository === "devantler-tech/platform");
  assert.match(source.uses, /^actions\/checkout@[0-9a-f]{40}$/);
  assert.match(source.with.ref, /^[0-9a-f]{40}$/);
  assert.equal(source.with["persist-credentials"], false);
  assert.equal(source.with.path, ".tenant-policy-source");
  assert.equal(source.with["sparse-checkout"], undefined);
  const goSetups = job.steps.filter((step) => step.uses?.startsWith("actions/setup-go@"));
  assert.equal(goSetups.length, 2);
  const [compilerGo, admissionGo] = goSetups;
  assert.equal(compilerGo.with["go-version-file"], ".tenant-policy-source/scripts/tests/webapp-compiler/go.mod");
  assert.notEqual(compilerGo.with.cache, false);
  assert.deepEqual(compilerGo.with["cache-dependency-path"]?.trim().split(/\s+/), [
    ".tenant-policy-source/scripts/tests/webapp-compiler/go.sum",
    ".tenant-policy-source/scripts/tests/tenant-webapp-admission/go.sum",
  ]);
  assert.equal(admissionGo.with["go-version-file"], ".tenant-policy-source/scripts/tests/tenant-webapp-admission/go.mod");
  assert.equal(admissionGo.with.cache, false, "only the first toolchain setup should restore the shared Go cache");
  const compile = job.steps.find((step) => step.id === "generated-workloads");
  const check = job.steps.find((step) => step.id === "tenant-admission");
  assert.ok(job.steps.indexOf(source) < job.steps.indexOf(compile) && job.steps.indexOf(compile) < job.steps.indexOf(check));
  for (const step of [compile, check]) {
    assert.equal(step.if, undefined);
    assert.equal(step["continue-on-error"], undefined);
    assert.equal(step.shell, "bash");
  }
  assert.deepEqual(compile.env, { KRO_API_BASE: "HEAD" });
  assert.ok(compile.run.includes('kubectl kustomize deploy > "$work/production.yaml"'));
  assert.ok(compile.run.includes("bash .tenant-policy-source/scripts/tests/test-webapp-compiler.sh"));
  assert.ok(compile.run.includes('--render-admission-children "$work/application.json" "$work/children.json"'));
  assert.deepEqual(check.env, { ADMISSION_DIRECTORY: "${{ steps.generated-workloads.outputs.directory }}" });
  assert.ok(check.run.includes('node scripts/tenant-admission-fixtures.mjs "$tenant_graph" "$ADMISSION_DIRECTORY/children.json" < "$ADMISSION_DIRECTORY/production.yaml" |'));
  assert.match(check.run, /go -C \.tenant-policy-source\/scripts\/tests\/tenant-webapp-admission run -mod=readonly \./);
  for (const policy of [
    "restrict-tenant-webapps", "validate-pod-security", "restrict-tenant-route-hostnames",
    "restrict-webapp-child-ownership", "restrict-tenant-secret-stores", "restrict-tenant-network-policies",
  ]) {
    assert.ok(check.run.includes(`"$policies/${policy}.yaml"`));
  }
  const pin = job.steps.find((step) => step.id === "platform-pin");
  assert.ok(pin, "the Platform pin must be checked against Platform main");
  assert.equal(pin.if, undefined);
  assert.equal(pin["continue-on-error"], undefined);
  assert.equal(pin.shell, "bash");
  assert.deepEqual(pin.env, { GH_TOKEN: "${{ github.token }}" });
  assert.ok(job.steps.indexOf(source) < job.steps.indexOf(pin));
  assert.ok(pin.run.includes('pin="$(git -C .tenant-policy-source rev-parse HEAD)"'));
  // The step's shell expands ${pin}; match it literally.
  assert.match(pin.run, /status="\$\(gh api "repos\/devantler-tech\/platform\/compare\/\$\{pin\}\.\.\.main" --jq \.status\)"/);
  assert.match(pin.run, /^\s*ahead\|identical\) echo .*;;$/m);
  assert.match(pin.run, /^\s*\*\) echo .*; exit 1 ;;$/m);
  const publisher = workflow.jobs["publish-container"];
  assert.ok(publisher.needs.includes("test-tenant-admission"));
  assert.ok(publisher.if.includes("needs.test-tenant-admission.result == 'success'"));
  assert.ok(publisher.if.includes("needs.test-tenant-admission.result == 'skipped'"));
  const status = workflow.jobs.status;
  assert.ok(status.needs.includes("test-tenant-admission"));
  const observer = status.steps.find((step) => step.with?.["job-results"]);
  assert.ok(observer.with["job-results"].includes("${{ needs.test-tenant-admission.result }}"));
}

test("the policy check is required and uses an immutable read-only Platform source", () => {
  const workflow = yaml.load(readFileSync(path.join(root, ".github/workflows/ci.yaml"), "utf8"));
  assertAdmissionCI(workflow);
  for (const mutate of [
    (job) => { job.if = false; },
    (job) => { job.permissions.contents = "write"; },
    (job) => { job.steps.find((step) => step.with?.repository === "devantler-tech/platform").with.ref = "main"; },
    (job) => { job.steps.find((step) => step.with?.["go-version-file"]?.endsWith("tenant-webapp-admission/go.mod")).with.cache = true; },
    (job) => { job.steps.find((step) => step.id === "generated-workloads").if = false; },
    (job) => { job.steps.find((step) => step.id === "generated-workloads")["continue-on-error"] = true; },
    (job) => { job.steps.find((step) => step.id === "tenant-admission").env.ADMISSION_DIRECTORY = "fixtures"; },
    (job) => { job.steps.find((step) => step.id === "tenant-admission")["continue-on-error"] = true; },
    (job) => { job.steps = job.steps.filter((step) => step.id !== "platform-pin"); },
    (job) => { job.steps.find((step) => step.id === "platform-pin")["continue-on-error"] = true; },
    (job) => { job.steps.find((step) => step.id === "platform-pin").run = "true"; },
    (job) => {
      const pin = job.steps.find((step) => step.id === "platform-pin");
      pin.run = pin.run.replace("ahead|identical)", "ahead|identical|behind|diverged)");
    },
  ]) {
    const changed = structuredClone(workflow);
    mutate(changed.jobs["test-tenant-admission"]);
    assert.throws(() => assertAdmissionCI(changed));
  }
  const missing = structuredClone(workflow);
  const aggregate = missing.jobs.status.steps.find((step) => step.with?.["job-results"]);
  aggregate.with["job-results"] = aggregate.with["job-results"].replace("${{ needs.test-tenant-admission.result }}", "");
  assert.throws(() => assertAdmissionCI(missing));
  const unchecked = structuredClone(workflow);
  const publisher = unchecked.jobs["publish-container"];
  publisher.if = publisher.if.replace("needs.test-tenant-admission.result", "'success'");
  assert.throws(() => assertAdmissionCI(unchecked));
});
