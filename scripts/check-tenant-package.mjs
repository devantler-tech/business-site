// Application policy over rendered documents; not a Kubernetes admission engine.
import assert from "node:assert/strict";
import { pathToFileURL } from "node:url";
import * as yaml from "js-yaml";

/** Reject extra capabilities rather than trying to enumerate dangerous ones. */
function keys(value, allowed) {
  assert.ok(value && typeof value === "object" && !Array.isArray(value));
  assert.deepEqual(Object.keys(value).sort(), [...allowed].sort());
}

/** The pod settings every Job and CronJob must have: no restarts, no cluster token, no root. */
const hardenedPod = {
  restartPolicy: "Never",
  automountServiceAccountToken: false,
  enableServiceLinks: false,
  securityContext: { runAsNonRoot: true, runAsUser: 65532, runAsGroup: 65532, fsGroup: 65532, seccompProfile: { type: "RuntimeDefault" } },
};
const hardenedContainer = { allowPrivilegeEscalation: false, runAsNonRoot: true, readOnlyRootFilesystem: true, capabilities: { drop: ["ALL"] } };

/** Admit only this application's dormant public package; return its runtime spec. */
export function validateTenantPackage(input) {
  assert.ok(typeof input === "string" && Buffer.byteLength(input) <= 262144, "input size");
  const docs = yaml.loadAll(input);
  assert.equal(docs.length, 14, "resource count");
  const named = (kind, name) => docs.find((d) => d?.kind === kind && d?.metadata?.name === name);
  const app = named("WebApp", "business-site");
  const network = named("CiliumNetworkPolicy", "business-site");
  const budget = docs.find((d) => d?.kind === "PodDisruptionBudget");
  const store = docs.find((d) => d?.kind === "SecretStore");
  const routes = docs.filter((d) => d?.kind === "HTTPRoute");
  for (const resource of [app, network, budget]) {
    keys(resource, ["apiVersion", "kind", "metadata", "spec"]);
    keys(resource.metadata, ["name", "namespace"]);
    assert.equal(resource.metadata.name, "business-site");
    assert.equal(resource.metadata.namespace, "business-site");
  }
  assert.equal(app.apiVersion, "kro.run/v1alpha1");
  assert.equal(network.apiVersion, "cilium.io/v2");
  assert.equal(budget.apiVersion, "policy/v1");
  assert.deepEqual(budget.spec, {
    maxUnavailable: 1,
    selector: { matchLabels: { "app.kubernetes.io/name": "business-site" } },
  });
  keys(store, ["apiVersion", "kind", "metadata", "spec"]);
  assert.equal(store.apiVersion, "external-secrets.io/v1");
  assert.deepEqual(store.metadata, { name: "openbao", namespace: "business-site" });
  assert.deepEqual(store.spec, {
    provider: {
      vault: {
        server: "http://openbao-active.openbao.svc.cluster.local:8200",
        path: "secret",
        version: "v2",
        auth: { kubernetes: { mountPath: "kubernetes", role: "business-site", serviceAccountRef: { name: "business-site" } } },
      },
    },
  });
  // Each public name attaches to its own listener; nothing else may claim a host.
  const route = (name, listeners, hostnames) => ({
    apiVersion: "gateway.networking.k8s.io/v1",
    kind: "HTTPRoute",
    metadata: { name, namespace: "business-site" },
    spec: {
      parentRefs: listeners.map((sectionName) => ({ name: "platform", namespace: "kube-system", sectionName })),
      hostnames,
      rules: [{ backendRefs: [{ name: "business-site", port: 80 }] }],
    },
  });
  assert.deepEqual(routes.sort((a, b) => a.metadata.name.localeCompare(b.metadata.name)), [
    route("business-site-portal", ["https-portal-devantler-tech"], ["portal.devantler.tech"]),
    route("business-site-public", ["https-devantler-tech", "https-www-devantler-tech"], ["devantler.tech", "www.devantler.tech"]),
  ]);
  const spec = app.spec;
  keys(spec, ["name", "image", "host", "port", "replicas", "probePath", "cpuRequest", "memoryRequest", "cpuLimit", "memoryLimit", "args", "runAsUser", "runAsGroup", "readOnlyRootFilesystem", "secretProjections"]);
  assert.equal(spec.name, "business-site");
  // Only the independently verified baseline is admitted before publisher receipt adoption.
  assert.equal(spec.image, "ghcr.io/devantler-tech/business-site@sha256:6f64cba41b8d545c927db23cff5f4fc82dfefca3cfa350ad1ce40757339d708e");
  assert.equal(spec.host, "business-site.platform.devantler.tech");
  assert.equal(spec.port, 8080);
  assert.equal(spec.probePath, "/healthz");
  assert.ok(Number.isInteger(spec.replicas) && spec.replicas >= 2 && spec.replicas <= 3);
  // Deliberately narrow resource policy; capacity changes require reviewed evidence.
  const milliCPU = (v) => {
    assert.ok(typeof v === "string" && /^[1-9][0-9]*m$/.test(v));
    return Number(v.slice(0, -1));
  };
  const mebibytes = (v) => {
    assert.ok(typeof v === "string" && /^[1-9][0-9]*Mi$/.test(v));
    return Number(v.slice(0, -2));
  };
  assert.ok(milliCPU(spec.cpuRequest) >= 10 && milliCPU(spec.cpuRequest) <= milliCPU(spec.cpuLimit));
  assert.ok(milliCPU(spec.cpuLimit) <= 1000);
  assert.ok(mebibytes(spec.memoryRequest) >= 64 && mebibytes(spec.memoryRequest) <= mebibytes(spec.memoryLimit));
  assert.ok(mebibytes(spec.memoryLimit) <= 256);
  assert.equal(spec.runAsUser, 65532);
  assert.equal(spec.runAsGroup, 65532);
  assert.equal(spec.readOnlyRootFilesystem, true);
  assert.deepEqual(spec.args, [
    "--public", "/app/public",
    "--listen", "0.0.0.0:8080",
    "--company-disclosure-projection", "/run/webapp-inputs/disclosure",
    "--public-host", "devantler.tech",
    "--portal-host", "portal.devantler.tech",
    "--portal-settings-projection", "/run/webapp-inputs/portal-settings",
    "--portal-upstream-logout-url", "https://accounts.devantler.tech/oidc/v1/end_session",
    "--portal-upstream-logout-client-id", "399712320588158469",
  ]);
  // The platform composes this one Secret. Its settings item keeps sign-in off
  // until it holds activation keys; no migration or other private input is admitted.
  assert.deepEqual(spec.secretProjections, [{
    secretName: "business-site-runtime",
    items: [
      { key: "company-disclosure", path: "disclosure" },
      { key: "portal-settings", path: "portal-settings" },
      { key: "portal-client-secret", path: "portal-client-secret" },
      { key: "portal-database-ca", path: "portal-database-ca" },
      { key: "smtp-username", path: "smtp-username" },
      { key: "smtp-password", path: "smtp-password" },
      { key: "portal-zitadel-token", path: "portal-zitadel-token" },
      { key: "portal-stalwart-booking", path: "portal-stalwart-booking" },
      { key: "portal-company-stripe-key", path: "portal-company-stripe-key" },
      { key: "portal-company-stripe-webhook-secret", path: "portal-company-stripe-webhook-secret" },
      { key: "numina-api-key", path: "numina-api-key" },
      { key: "stripe-api-key", path: "stripe-api-key" },
      { key: "stripe-webhook-secret", path: "stripe-webhook-secret" },
    ],
  }]);
  // Both migration Jobs run this release's image. Each has one database login
  // projection and a separate runtime role.
  const migrationJob = (name, secretName, runtimeRole) => ({
    apiVersion: "batch/v1",
    kind: "Job",
    metadata: {
      name,
      namespace: "business-site",
      annotations: { "kustomize.toolkit.fluxcd.io/force": "enabled" },
    },
    spec: {
      backoffLimit: 2,
      activeDeadlineSeconds: 240,
      template: {
        metadata: { labels: { "app.kubernetes.io/name": name } },
        spec: {
          ...hardenedPod,
          containers: [{
            name: "migrate",
            image: spec.image,
            args: ["--migrate", "--migration-database-projection", "/run/portal-migration/database-url", "--runtime-role", runtimeRole],
            resources: { requests: { cpu: "10m", memory: "32Mi" }, limits: { cpu: "500m", memory: "128Mi" } },
            securityContext: hardenedContainer,
            volumeMounts: [
              { name: "migration", mountPath: "/run/portal-migration", readOnly: true },
              { name: "tmp", mountPath: "/tmp" },
            ],
          }],
          volumes: [
            {
              name: "migration",
              secret: {
                secretName,
                defaultMode: 0o400,
                items: [{ key: "database-url", path: "database-url" }, { key: "ca.crt", path: "ca.crt" }],
              },
            },
            { name: "tmp", emptyDir: { medium: "Memory", sizeLimit: "1Mi" } },
          ],
        },
      },
    },
  });
  const jobs = docs.filter((d) => d?.kind === "Job").sort((a, b) => a.metadata.name.localeCompare(b.metadata.name));
  assert.deepEqual(jobs, [
    migrationJob("business-site-portal-migration", "business-site-portal-db-migration", "portal_web"),
    migrationJob("business-site-practice-migration", "business-site-practice-migration", "portal_preview_web"),
  ]);
  // The retention purge and the weekly numbers run this release's image once a day with
  // only their own option and the migration Job's Secret, label and pod hardening.
  const [job] = jobs;
  const daily = (name, { schedule, failed, component, container, option, pull = {} }) => ({
    apiVersion: "batch/v1",
    kind: "CronJob",
    metadata: { name, namespace: "business-site" },
    spec: {
      schedule,
      timeZone: "Europe/Copenhagen",
      concurrencyPolicy: "Forbid",
      startingDeadlineSeconds: 3600,
      successfulJobsHistoryLimit: 1,
      failedJobsHistoryLimit: failed,
      jobTemplate: {
        spec: {
          backoffLimit: 0,
          activeDeadlineSeconds: 300,
          template: {
            metadata: { labels: { "app.kubernetes.io/name": "business-site-portal-migration", "app.kubernetes.io/component": component } },
            spec: {
              ...job.spec.template.spec,
              containers: [{
                ...job.spec.template.spec.containers[0],
                name: container,
                args: [option, "--migration-database-projection", "/run/portal-migration/database-url"],
                ...pull,
              }],
            },
          },
        },
      },
    },
  });
  assert.deepEqual(named("CronJob", "business-site-portal-retention"), daily("business-site-portal-retention", {
    schedule: "17 3 * * *", failed: 3, component: "retention-purge", container: "purge", option: "--retention-purge",
  }));
  assert.deepEqual(named("CronJob", "business-site-weekly-numbers"), daily("business-site-weekly-numbers", {
    schedule: "17 4 * * *", failed: 1, component: "weekly-numbers", container: "report", option: "--weekly-numbers",
    pull: { imagePullPolicy: "Always" },
  }));
  // Keep the sign-in check independent of both the serving and purge identities.
  const monitor = "business-site-customer-retention";
  assert.deepEqual(named("CronJob", monitor), {
    apiVersion: "batch/v1",
    kind: "CronJob",
    metadata: { name: monitor, namespace: "business-site" },
    spec: {
      schedule: "17 5 * * *",
      timeZone: "Europe/Copenhagen",
      concurrencyPolicy: "Forbid",
      startingDeadlineSeconds: 300,
      successfulJobsHistoryLimit: 3,
      failedJobsHistoryLimit: 3,
      jobTemplate: {
        spec: {
          backoffLimit: 0,
          activeDeadlineSeconds: 300,
          template: {
            metadata: { labels: { "app.kubernetes.io/name": monitor } },
            spec: {
              ...hardenedPod,
              serviceAccountName: "default",
              containers: [{
                name: "check",
                image: spec.image,
                imagePullPolicy: "Always",
                args: ["--check-customer-retention-projection", "/run/customer-retention/settings"],
                terminationMessagePath: "/dev/termination-log",
                terminationMessagePolicy: "File",
                resources: { requests: { cpu: "10m", memory: "32Mi" }, limits: { cpu: "500m", memory: "128Mi" } },
                securityContext: hardenedContainer,
                volumeMounts: [
                  { name: "reader", mountPath: "/run/customer-retention", readOnly: true },
                  { name: "tmp", mountPath: "/tmp" },
                ],
              }],
              volumes: [{
                name: "reader",
                secret: {
                  secretName: monitor,
                  defaultMode: 0o400,
                  items: ["settings", "ca.crt", "reader-token"].map((key) => ({ key, path: key })),
                },
              }, { name: "tmp", emptyDir: { medium: "Memory", sizeLimit: "1Mi" } }],
            },
          },
        },
      },
    },
  });
  // The daily download of every listed project runs as the portal's own account, with a
  // proof for the token broker only. It has no Secret and no proof for mail.
  const codeCheck = "business-site-project-code-check";
  assert.deepEqual(named("CronJob", codeCheck), {
    apiVersion: "batch/v1",
    kind: "CronJob",
    metadata: { name: codeCheck, namespace: "business-site" },
    spec: {
      schedule: "47 4 * * *",
      timeZone: "Europe/Copenhagen",
      concurrencyPolicy: "Forbid",
      startingDeadlineSeconds: 3600,
      successfulJobsHistoryLimit: 1,
      failedJobsHistoryLimit: 1,
      jobTemplate: {
        spec: {
          backoffLimit: 2,
          activeDeadlineSeconds: 900,
          template: {
            metadata: { labels: { "app.kubernetes.io/name": codeCheck } },
            spec: {
              ...hardenedPod,
              serviceAccountName: "business-site-ses",
              containers: [{
                name: "check",
                image: spec.image,
                imagePullPolicy: "Always",
                args: ["--verify-project-code-projection", "/run/project-code/broker-token"],
                terminationMessagePolicy: "FallbackToLogsOnError",
                resources: { requests: { cpu: "10m", memory: "32Mi" }, limits: { cpu: "500m", memory: "256Mi" } },
                securityContext: hardenedContainer,
                volumeMounts: [{ name: "identity", mountPath: "/run/project-code", readOnly: true }],
              }],
              volumes: [{
                name: "identity",
                projected: {
                  defaultMode: 0o440,
                  sources: [{ serviceAccountToken: { audience: "sts.platform.devantler.tech", expirationSeconds: 600, path: "broker-token" } }],
                },
              }],
            },
          },
        },
      },
    },
  });
  assert.deepEqual(network.spec, {
    endpointSelector: { matchLabels: { "app.kubernetes.io/name": "business-site" } },
    ingress: [{ fromEntities: ["ingress"], toPorts: [{ ports: [{ port: "8080", protocol: "TCP" }] }] }],
    // Exact HTTPS names for the two billing APIs and Stripe's invoice files; nothing else leaves the pod.
    egress: [{
      toFQDNs: [{ matchName: "api.numina.app" }, { matchName: "api.stripe.com" }, { matchName: "pay.stripe.com" }, { matchName: "files.stripe.com" }, { matchName: "invoice.stripe.com" }, { matchName: "invoicedata.stripe.com" }, { matchName: "ec.europa.eu" }],
      toPorts: [{ ports: [{ port: "443", protocol: "TCP" }] }],
    }],
  });
  // Bookkeeper is an independently released service. Its collector may be
  // present in the package while the private inputs and schedule stay dormant.
  assert.deepEqual(named("CronJob", "bookkeeper"), {
    apiVersion: "batch/v1",
    kind: "CronJob",
    metadata: { name: "bookkeeper", namespace: "business-site" },
    spec: {
      schedule: "15 6 * * *",
      timeZone: "Europe/Copenhagen",
      suspend: true,
      concurrencyPolicy: "Forbid",
      startingDeadlineSeconds: 3600,
      successfulJobsHistoryLimit: 3,
      failedJobsHistoryLimit: 3,
      jobTemplate: {
        spec: {
          backoffLimit: 0,
          activeDeadlineSeconds: 1800,
          template: {
            metadata: { labels: { "app.kubernetes.io/name": "bookkeeper" } },
            spec: {
              ...hardenedPod,
              containers: [{
                name: "bookkeeper",
                securityContext: hardenedContainer,
                image: "ghcr.io/devantler-tech/bookkeeper@sha256:2d5c3282c0859d6c8e2439c4ba41f89af09240436ebc60448e747f7063775cac",
                args: [
                  "collect-vouchers",
                  "--mail-url=https://stalwart.platform.devantler.tech",
                  "--mail-user-file=/run/secrets/bookkeeper/mail-user",
                  "--mail-password-file=/run/secrets/bookkeeper/mail-password",
                  "--numina-url=https://api.numina.app",
                  "--numina-token-file=/run/secrets/bookkeeper/numina-api-key",
                  "--folder=",
                  "--limit=100",
                  "--since-file=/run/secrets/bookkeeper/since",
                ],
                resources: { requests: { cpu: "10m", memory: "32Mi" }, limits: { cpu: "200m", memory: "128Mi" } },
                volumeMounts: [{ name: "credentials", mountPath: "/run/secrets/bookkeeper", readOnly: true }],
              }],
              volumes: [{
                name: "credentials",
                secret: {
                  secretName: "bookkeeper",
                  defaultMode: 0o400,
                  items: ["mail-user", "mail-password", "numina-api-key", "since"].map((key) => ({ key, path: key })),
                },
              }],
            },
          },
        },
      },
    },
  });
  assert.deepEqual(named("CiliumNetworkPolicy", "bookkeeper"), {
    apiVersion: "cilium.io/v2",
    kind: "CiliumNetworkPolicy",
    metadata: { name: "bookkeeper", namespace: "business-site" },
    spec: {
      endpointSelector: { matchLabels: { "app.kubernetes.io/name": "bookkeeper" } },
      egress: [{
        toFQDNs: [{ matchName: "stalwart.platform.devantler.tech" }, { matchName: "api.numina.app" }],
        toPorts: [{ ports: [{ port: "443", protocol: "TCP" }] }],
      }],
    },
  });
  return spec;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  try {
    const chunks = [];
    let size = 0;
    for await (const chunk of process.stdin) {
      size += chunk.length;
      assert.ok(size <= 262144);
      chunks.push(chunk);
    }
    validateTenantPackage(Buffer.concat(chunks).toString("utf8"));
    process.stdout.write("tenant package: public-only package accepted\n");
  } catch {
    // Never echo rejected input: it could contain a mistakenly supplied Secret.
    process.stderr.write("tenant package: rejected input; review the public-only package contract\n");
    process.exitCode = 1;
  }
}
