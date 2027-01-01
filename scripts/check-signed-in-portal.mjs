// Walk the real portal, sign-in broker and sign-in service as made-up people, on
// a private Docker network with no way out. No person signs in, and production is
// never contacted. See "Check the signed-in portal" in server/CUSTOMER-IDENTITY.md.
//
// Usage: PLATFORM=<platform checkout> WEBSITE=<website starter with its packages installed> \
//   node scripts/check-signed-in-portal.mjs <portal version>
//   node scripts/check-signed-in-portal.mjs --candidate-digest sha256:<64 lowercase hex characters>
// cspell:words addext axllent Acreateserial chromewebdata configmap DEFAULTINSTANCE extfile FIRSTINSTANCE isready keyout
// cspell:words adgangskode cykelværksted Dans Dansker Linket værkstedet
// cspell:words ændring åbningstider bager brød disken Exif ferie forbi klokken nyheder
// cspell:words forespørgsel portalen tilbud accepteret bestilling mailpit numi MASTERKEY passwordconfirm PLAINAUTH ROOTCERT SMTPCONFIGURATION urlquery ændringsønske materialet
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { createHash, createHmac, generateKeyPairSync, randomBytes, randomUUID, sign } from "node:crypto";
import { appendFileSync, chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { Agent, request } from "node:https";
import { tmpdir } from "node:os";
import path from "node:path";
import { load } from "js-yaml";
import { chromium } from "playwright-core";
import { readYaml } from "./repository-checks.mjs";
import { containerGroupDisclosureFixture } from "./runtime-disclosure-fixture.mjs";
import { resolvePortalImage } from "./signed-in-portal-image.mjs";

const { image: portalImage, label: portalLabel } = resolvePortalImage(process.argv.slice(2));
const checkoutOnly = process.argv[2] === "--candidate-digest";

const caddyImage = "caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0";
const mailImage = "axllent/mailpit:v1.35.1@sha256:1f1a10999bb1ff72519f4d2693b1e08d878dd90f3beeb6abb5ecf1889f960721";

const containers = {};
const secret = () => `Aa1!${randomBytes(24).toString("hex")}`;
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

const docker = (...args) =>
  execFileSync("docker", args, { encoding: "utf8", timeout: 240000, maxBuffer: 16 * 1024 * 1024 }).trim();

/** Retry until check returns something, because each service starts in its own time. */
async function until(what, check, seconds = 60) {
  let last;
  for (const end = Date.now() + seconds * 1000; Date.now() < end; await pause(1000)) {
    try {
      const value = await check();
      if (value) return value;
    } catch (error) {
      last = error;
    }
  }
  throw new Error(`${what} did not happen within ${seconds} seconds`, { cause: last });
}

// --- What production runs -----------------------------------------------------

const platform = (file) => load(readFileSync(path.join(process.env.PLATFORM, "k8s/bases/apps", file), "utf8"));
const imageOf = ({ repository, tag }) => `${repository}@${tag.split("@")[1]}`;
const zitadel = platform("customer-identity/helm-release-zitadel.yaml").spec.values;
const dex = platform("customer-identity/helm-release-dex.yaml").spec.values;
const theme = platform("customer-identity/config-map-dex-theme.yaml");
const database = platform("customer-identity/cluster.yaml").spec.imageName.match(/:(\d+\.\d+)-/)[1];
const loginRoute = platform("customer-identity/http-route-dex.yaml").spec.rules;
const runtime = platform("tenants/business-site/external-secret-runtime.yaml").spec.target.template.data;
// Production's own addresses, which only exist inside the closed network here.
const login = dex.config.issuer;
const [accounts, staff] = ["customer-zitadel", "platform"].map(
  (id) => dex.config.connectors.find((connector) => connector.id === id).config.issuer,
);
const portal = new URL(dex.config.staticClients.find((client) => client.id === "business-portal").redirectURIs[0])
  .origin;
const inbox = "https://inbox.example.invalid";
// The portal asks the accounting service which company its key belongs to before it takes an invoice order.
const accounting = "https://api.numina.app";
const mailService = zitadel.zitadel.configmapConfig.DefaultInstance.SMTPConfiguration.SMTP.Host.split(":");
const images = {
  portal: portalImage,
  zitadel: imageOf(zitadel.image),
  dex: imageOf(dex.image),
  database: `postgres:${database}`,
};

// The proof that the sign-in service gives is short, and the portal's session has to
// outlast it. Production's proof lasts five minutes; half a minute shows the same.
assert.equal(dex.config.expiry.idTokens, "5m", "production changed how long a sign-in proof lasts");
const proof = 30;
const sessionLength = 30 * 60 * 1000;

const contactSetting = "PORTAL_CONTACT_VERIFICATION_FLAG";
const contactAdded = !runtime["portal-settings"].includes(`${contactSetting}=`);

// Only the maintainer opens sign-up in production. Here it goes on for two strangers, and off again.
const signUpSetting = "PORTAL_SIGN_UP_FLAG";
const signUpClosed = !runtime["portal-settings"].includes(`${signUpSetting}=`);
const requestsSetting = "PORTAL_REQUESTS_FLAG";
const declineFeedbackSetting = "PORTAL_PROPOSAL_DECLINE_FEEDBACK_FLAG";

// Production leaves these off until this check has passed with them.
const newsSetting = "PORTAL_NEWS_FLAG";
const newsAdded = !runtime["portal-settings"].includes(`${newsSetting}=`);
const hoursSetting = "PORTAL_OPENING_HOURS_FLAG";
const hoursAdded = !runtime["portal-settings"].includes(`${hoursSetting}=`);
const materialsSetting = "PORTAL_WEBSITE_MATERIALS_FLAG";
const materialsAdded = !runtime["portal-settings"].includes(`${materialsSetting}=`);

const switchedOn = (setting) => `${setting}={"defaultVariant":"on","variants":[{"name":"on","value":true}]}`;

/** Use the invoice settings. The old platform template still includes two retired
 * database fields. Never expand those in a signed-in test. */
function portalSettings(values, signUp, requestsEnabled) {
  let depth = 0;
  const lines = [];
  for (const line of runtime["portal-settings"].split("\n")) {
    const opens = line.match(/\{\{-? *if /g)?.length ?? 0;
    const closes = line.match(/\{\{-? *end/g)?.length ?? 0;
    const wanted = depth === 0 ? /^PORTAL_(?!CLIENT_PREVIEW_)/ : /^PORTAL_(NUMINA|INVOICE_BILLING)_/;
    const name = line.slice(0, line.indexOf("="));
    if (
      opens === 0 && wanted.test(line) && name !== signUpSetting && name !== declineFeedbackSetting &&
      (requestsEnabled || name !== requestsSetting)
    ) {
      lines.push(
        name in values
          ? `${name}=${values[name]}`
          : line.replace("{{ .portal_web_password | urlquery }}", values.password),
      );
    }
    depth += opens - closes;
  }
  // Production leaves this off, and the check has to be able to pass before it goes on.
  if (contactAdded) lines.push(switchedOn(contactSetting));
  if (newsAdded) lines.push(switchedOn(newsSetting));
  if (hoursAdded) lines.push(switchedOn(hoursSetting));
  if (materialsAdded) lines.push(switchedOn(materialsSetting));
  lines.push(switchedOn(declineFeedbackSetting));
  if (signUp) lines.push(switchedOn(signUpSetting));
  const settings = `${lines.join("\n")}\n`;
  assert.equal(depth, 0, "production's portal settings have an unclosed block");
  assert.ok(!settings.includes("{{"), "production fills in a portal setting that this check does not know");
  return settings;
}

// --- The closed network -------------------------------------------------------

const databaseHosts = ["customer-identity-db-rw.customer-identity.svc", "business-site-portal-db-rw.business-site.svc"];

/** The front door to the broker, taking only the methods and paths that production's route takes. */
function brokerRoute() {
  const allowed = loginRoute
    .flatMap((rule) => rule.matches)
    .map(({ method, path: at = { type: "PathPrefix", value: "/" }, ...rest }, index) => {
      assert.ok(
        method && ["Exact", "PathPrefix"].includes(at.type) && Object.keys(rest).length === 0,
        "production routes the sign-in broker in a way that this check does not know",
      );
      const prefix = at.value.replace(/\/$/, "");
      const paths = at.type === "Exact" ? at.value : `${prefix} ${prefix}/*`.trim();
      return `@m${index} {\n    method ${method}\n    path ${paths}\n  }\n  reverse_proxy @m${index} dex:5556\n`;
    });
  return `route {\n  ${allowed.join("  ")}  respond 404\n  }`;
}

/** One authority and one certificate for every name production uses. */
function certificates() {
  const names = [accounts, login, portal, staff, inbox, accounting].map((url) => new URL(url).hostname);
  names.push(mailService[0], ...databaseHosts);
  writeFileSync(path.join(work, "names"), `subjectAltName=${names.map((name) => `DNS:${name}`).join(",")}\n`);
  const openssl = (...args) => execFileSync("openssl", args, { cwd: work, stdio: "pipe" });
  openssl(
    "req",
    "-x509",
    "-newkey",
    "rsa:2048",
    "-nodes",
    "-days",
    "2",
    "-subj",
    "/CN=signed-in portal check",
    "-addext",
    "keyUsage=critical,keyCertSign",
    "-keyout",
    "ca.key",
    "-out",
    "ca.crt",
  );
  openssl(
    "req",
    "-new",
    "-newkey",
    "rsa:2048",
    "-nodes",
    "-subj",
    "/CN=signed-in portal check server",
    "-keyout",
    "tls.key",
    "-out",
    "tls.csr",
  );
  openssl(
    "x509",
    "-req",
    "-in",
    "tls.csr",
    "-CA",
    "ca.crt",
    "-CAkey",
    "ca.key",
    "-CAcreateserial",
    "-days",
    "2",
    "-extfile",
    "names",
    "-out",
    "tls.crt",
  );
  for (const file of ["ca.crt", "tls.crt", "tls.key"]) chmodSync(path.join(work, file), 0o644);
}

/** Write one input file, readable by the container users production runs as. */
function input(name, content) {
  const file = path.join(work, name);
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, content);
  chmodSync(file, 0o644);
  return file;
}

const bind = (source, target) => ["--mount", `type=bind,source=${source},target=${target},readonly`];
const environment = (values) => Object.entries(values).flatMap(([name, value]) => ["--env", `${name}=${value}`]);

function start(name, image, options, command = []) {
  containers[name] = docker(
    "run",
    "--detach",
    "--name",
    `${run}-${name}`,
    "--network",
    run,
    ...options,
    image,
    ...command,
  );
  return containers[name];
}

const sql = (statements) =>
  execFileSync(
    "docker",
    ["exec", "-i", containers.database, "psql", "-X", "-q", "-A", "-t", "-U", "postgres", "-v", "ON_ERROR_STOP=1"],
    { input: statements, stdio: ["pipe", "pipe", "pipe"], timeout: 30000 },
  );

let port;
let front;

/** One JSON call through the front door. Only this machine's loopback is dialled. */
function call(method, url, { token, org, body } = {}) {
  const { hostname, pathname, search } = new URL(url);
  const headers = { Host: hostname, "Content-Type": "application/json", "Connect-Protocol-Version": "1" };
  if (token) headers.Authorization = `Bearer ${token}`;
  if (org) headers["x-zitadel-orgid"] = org;
  return new Promise((resolve, reject) => {
    const req = request(
      {
        host: "127.0.0.1",
        port,
        servername: hostname,
        method,
        path: pathname + search,
        headers,
        agent: front,
        timeout: 15000,
      },
      (res) => {
        let text = "";
        res.setEncoding("utf8");
        res.on("data", (chunk) => {
          text += chunk;
        });
        res.on("end", () => {
          if (res.statusCode < 200 || res.statusCode > 299) {
            reject(
              Object.assign(new Error(`${method} ${hostname}${pathname}: ${res.statusCode} ${text.slice(0, 300)}`), {
                status: res.statusCode,
              }),
            );
          } else resolve(text.startsWith("{") ? JSON.parse(text) : text);
        });
      },
    );
    req.on("error", reject);
    req.on("timeout", () => req.destroy(new Error(`${method} ${hostname}${pathname} timed out`)));
    req.end(body === undefined ? undefined : JSON.stringify(body));
  });
}

async function startServices() {
  const passwords = {
    zitadel: secret(),
    dex: secret(),
    migrator: randomBytes(24).toString("hex"),
    web: randomBytes(24).toString("hex"),
  };
  // Internal: nothing on this network can reach the internet, so production's own
  // host names can be used without any risk of reaching production.
  docker("network", "create", "--internal", run);
  cleanup.unshift(() => docker("network", "rm", run));
  cleanup.unshift(() => {
    for (const id of Object.values(containers)) docker("rm", "--force", "--volumes", id);
  });
  certificates();
  front = new Agent({ ca: readFileSync(path.join(work, "ca.crt")) });

  start(
    "database",
    images.database,
    [
      ...databaseHosts.flatMap((host) => ["--network-alias", host]),
      ...environment({ POSTGRES_PASSWORD: secret() }),
      ...bind(path.join(work, "tls.crt"), "/tls.crt"),
      ...bind(path.join(work, "tls.key"), "/tls.key"),
      "--entrypoint",
      "/bin/sh",
    ],
    [
      "-ec",
      `install -o postgres -m 0600 /tls.key /tmp/tls.key
exec docker-entrypoint.sh postgres -c ssl=on -c ssl_cert_file=/tls.crt -c ssl_key_file=/tmp/tls.key`,
    ],
  );
  await until("the database start", () =>
    docker("exec", containers.database, "pg_isready", "-h", "127.0.0.1", "-U", "postgres"),
  );
  sql(`CREATE ROLE zitadel LOGIN PASSWORD '${passwords.zitadel}';
CREATE DATABASE zitadel OWNER zitadel;
CREATE ROLE customer_dex LOGIN PASSWORD '${passwords.dex}';
CREATE DATABASE customer_dex OWNER customer_dex;
CREATE ROLE portal_migrator LOGIN PASSWORD '${passwords.migrator}';
CREATE ROLE portal_web LOGIN NOINHERIT PASSWORD '${passwords.web}';
CREATE DATABASE portal OWNER portal_migrator;
\\connect portal
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
`);

  // The local inbox answers under the mail service's own name, port and TLS, and takes any login.
  start("mail", mailImage, [
    "--network-alias",
    "mail",
    "--network-alias",
    mailService[0],
    ...bind(path.join(work, "tls.crt"), "/tls.crt"),
    ...bind(path.join(work, "tls.key"), "/tls.key"),
    ...environment({
      MP_SMTP_BIND_ADDR: `0.0.0.0:${mailService[1]}`,
      MP_SMTP_TLS_CERT: "/tls.crt",
      MP_SMTP_TLS_KEY: "/tls.key",
      MP_SMTP_AUTH_ACCEPT_ANY: "true",
    }),
  ]);
  // The staff sign-in only has to be discoverable, or the broker refuses to start.
  const discovery = JSON.stringify({
    issuer: staff,
    authorization_endpoint: `${staff}/auth`,
    token_endpoint: `${staff}/token`,
    jwks_uri: `${staff}/keys`,
    response_types_supported: ["code"],
    subject_types_supported: ["public"],
    id_token_signing_alg_values_supported: ["RS256"],
  });
  // The accounting service only confirms the made-up key. It takes no invoice, so the portal keeps trying.
  const company = runtime["portal-settings"].match(/^PORTAL_NUMINA_COMPANY_ID=(\S+)$/m)[1];
  const key = JSON.stringify({
    company: { id: company },
    scopes: ["invoices:read", "invoices:write", "invoices:book", "contacts:read", "contacts:write"],
  });
  const site = (url, rule) => `${url} {\n  tls /tls.crt /tls.key\n  ${rule}\n}\n`;
  const caddyfile = input(
    "Caddyfile",
    `{\n  auto_https off\n  admin off\n}\n${site(
      accounts,
      "reverse_proxy zitadel:8080",
    )}${site(login, brokerRoute())}${site(
      portal,
      "reverse_proxy portal:8080",
    )}${site(inbox, "reverse_proxy mail:8025")}${site(staff, `respond \`${discovery}\``)}${site(
      accounting,
      `respond /v1/me \`${key}\`\n  respond 503`,
    )}`,
  );
  // Only the front door also gets a loopback port, for this script and its browser.
  containers.door = docker(
    "create",
    "--name",
    `${run}-door`,
    "--publish",
    "127.0.0.1::443",
    ...bind(caddyfile, "/etc/caddy/Caddyfile"),
    ...bind(path.join(work, "tls.crt"), "/tls.crt"),
    ...bind(path.join(work, "tls.key"), "/tls.key"),
    caddyImage,
  );
  docker(
    "network",
    "connect",
    ...[accounts, login, portal, staff, accounting].flatMap((url) => ["--alias", new URL(url).hostname]),
    run,
    containers.door,
  );
  docker("start", containers.door);
  port = JSON.parse(docker("inspect", containers.door))[0].NetworkSettings.Ports["443/tcp"][0].HostPort;
  return passwords;
}

// --- The sign-in service, set up like production ------------------------------

function auditSystem() {
  const username = "portal-audit-check";
  const { privateKey, publicKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
  const users = {
    [username]: { KeyData: Buffer.from(publicKey.export({ type: "spki", format: "pem" })).toString("base64") },
  };
  const encode = (value) => Buffer.from(JSON.stringify(value)).toString("base64url");

  const api = (method, route, body) => {
    const now = Math.floor(Date.now() / 1000);
    const header = encode({ alg: "RS256", typ: "JWT" });
    const claims = encode({ iss: username, sub: username, aud: [accounts], iat: now, exp: now + 60 });
    const data = `${header}.${claims}`;
    const signature = sign("RSA-SHA256", Buffer.from(data), privateKey).toString("base64url");
    return call(method, `${accounts}/system/v1${route}`, { token: `${data}.${signature}`, body });
  };

  return { users, api };
}

async function startZitadel(password, auditUsers) {
  const config = structuredClone(zitadel.zitadel.configmapConfig);
  delete config.SystemAPIUsers;
  if (auditUsers) config.SystemAPIUsers = auditUsers;
  config.FirstInstance.PatPath = "/out/token";
  config.FirstInstance.Org.Machine = {
    Machine: { Username: "check", Name: "check" },
    Pat: { ExpirationDate: new Date(Date.now() + 86400000).toISOString() },
  };
  const file = input("zitadel/config.yaml", JSON.stringify(config));
  const out = path.join(work, "out");
  mkdirSync(out);
  chmodSync(out, 0o777);
  const options = [
    `--user=${zitadel.securityContext.runAsUser}:${zitadel.securityContext.runAsGroup}`,
    "--read-only",
    "--cap-drop=ALL",
    ...environment({
      ZITADEL_MASTERKEY: randomBytes(16).toString("hex"),
      ZITADEL_DATABASE_POSTGRES_USER_PASSWORD: password,
      ZITADEL_DATABASE_POSTGRES_USER_SSL_ROOTCERT: "/db-ca/ca.crt",
      ZITADEL_FIRSTINSTANCE_ORG_HUMAN_PASSWORD: secret(),
      ZITADEL_DEFAULTINSTANCE_SMTPCONFIGURATION_SMTP_PLAINAUTH_USER: "check",
      ZITADEL_DEFAULTINSTANCE_SMTPCONFIGURATION_SMTP_PLAINAUTH_PASSWORD: "check",
      SSL_CERT_FILE: "/db-ca/ca.crt",
    }),
    ...bind(file, "/config/config.yaml"),
    ...bind(path.join(work, "ca.crt"), "/db-ca/ca.crt"),
    "--mount",
    `type=bind,source=${out},target=/out`,
  ];
  docker(
    "run",
    "--rm",
    "--network",
    run,
    ...options,
    images.zitadel,
    "init",
    "zitadel",
    "--config",
    "/config/config.yaml",
  );
  start(
    "zitadel",
    images.zitadel,
    ["--network-alias", "zitadel", ...options],
    [
      "start-from-setup",
      "--config",
      "/config/config.yaml",
      "--steps",
      "/config/config.yaml",
      "--masterkeyFromEnv",
      "--tlsMode",
      "external",
    ],
  );
  await until("the sign-in service start", () => call("GET", `${accounts}/debug/ready`), 180);
  return execFileSync("docker", ["cp", `${containers.zitadel}:/out/token`, "-"])
    .toString("utf8", 512)
    .replace(/\0.*$/s, "")
    .trim();
}

/** The organization, broker client, portal account and operator that production's setup job keeps. */
async function provision(token) {
  const api = (method, route, body, org) => call(method, accounts + route, { token, org, body });
  const { org: home } = await until("the first organization", () => api("GET", "/admin/v1/orgs/default"));
  const { organizationId: customers } = await api("POST", "/v2/organizations", { name: "Customers" });
  const { projectId } = await api("POST", "/zitadel.project.v2.ProjectService/CreateProject", {
    organizationId: home.id,
    name: "Customer sign-in",
  });
  const app = await api("POST", "/zitadel.application.v2.ApplicationService/CreateApplication", {
    projectId,
    name: "Customer Dex",
    oidcConfiguration: {
      redirectUris: [`${login}/callback`],
      responseTypes: ["OIDC_RESPONSE_TYPE_CODE"],
      grantTypes: ["OIDC_GRANT_TYPE_AUTHORIZATION_CODE"],
      applicationType: "OIDC_APP_TYPE_WEB",
      authMethodType: "OIDC_AUTH_METHOD_TYPE_BASIC",
      version: "OIDC_VERSION_1_0",
      postLogoutRedirectUris: [`${portal}/signed-out`, "https://devantler.tech/"],
      loginVersion: { loginV1: {} },
    },
  });
  const { userId: machine } = await api(
    "POST",
    "/management/v1/users/machine",
    { userName: "business-portal", name: "business-portal" },
    customers,
  );
  await until("the portal account", () =>
    api("POST", "/management/v1/orgs/me/members", { userId: machine, roles: ["ORG_USER_MANAGER"] }, customers),
  );
  const { token: directory } = await api(
    "POST",
    `/management/v1/users/${machine}/pats`,
    { expirationDate: new Date(Date.now() + 86400000).toISOString() },
    customers,
  );
  const operator = { email: "operator@example.com", password: secret() };
  const { userId } = await api("POST", "/v2/users/human", {
    username: operator.email,
    organization: { orgId: home.id },
    profile: { givenName: "Olivia", familyName: "Operator" },
    email: { email: operator.email, isVerified: true },
    password: { password: operator.password, changeRequired: false },
  });
  return { api, customers, client: app.oidcConfiguration, directory, operator: { ...operator, userId } };
}

// --- The broker and the portal ------------------------------------------------

async function startDex(client, password, portalSecret) {
  const config = { ...dex.config, expiry: { ...dex.config.expiry, idTokens: `${proof}s` } };
  const files = {
    ...theme.data,
    ...Object.fromEntries(
      Object.entries(theme.binaryData).map(([name, value]) => [name, Buffer.from(value, "base64")]),
    ),
  };
  for (const [name, content] of Object.entries(files)) input(`theme/${name}`, content);
  start(
    "dex",
    images.dex,
    [
      "--network-alias",
      "dex",
      "--read-only",
      "--tmpfs",
      "/tmp",
      "--cap-drop=ALL",
      "--user=65534:65534",
      ...environment({
        DEX_CONTINUE_ON_CONNECTOR_FAILURE: "false",
        CUSTOMER_DEX_DB_PASSWORD: password,
        CUSTOMER_ZITADEL_CLIENT_ID: client.clientId,
        CUSTOMER_ZITADEL_CLIENT_SECRET: client.clientSecret,
        CUSTOMER_PORTAL_CLIENT_SECRET: portalSecret,
        PLATFORM_DEX_CLIENT_SECRET: secret(),
        CUSTOMER_PORTAL_AGENT_CLIENT_SECRET: secret(),
        SSL_CERT_FILE: "/db-ca/ca.crt",
      }),
      ...bind(input("dex.yaml", JSON.stringify(config)), "/etc/dex/config.yaml"),
      ...bind(path.join(work, "ca.crt"), "/db-ca/ca.crt"),
      ...bind(path.join(work, "theme"), "/srv/dex/web/themes/devantler-tech"),
    ],
    ["dex", "serve", "/etc/dex/config.yaml"],
  );
  await until("the broker start", () => call("GET", `${login}/.well-known/openid-configuration`));
}

/** Mount one projection the way Kubernetes does; the portal refuses anything looser. */
function projection(target, files) {
  const fixture = containerGroupDisclosureFixture(images.portal, docker, 0, 65532, 0o440, files);
  cleanup.push(() => fixture.close());
  return [fixture.mount[0], fixture.mount[1].replace("target=/projection", `target=${target}`)];
}

/** The broker's name for one account, as customeridentity.DexSubject builds it. */
function subject(userId) {
  const field = (number, value) => Buffer.concat([Buffer.from([(number << 3) | 2, value.length]), Buffer.from(value)]);
  return Buffer.concat([field(1, userId), field(2, "customer-zitadel")]).toString("base64url");
}

const limits = [
  "--read-only",
  "--cap-drop=ALL",
  "--security-opt=no-new-privileges",
  "--user=65532:65532",
  "--tmpfs",
  "/tmp:uid=65532,gid=65532,mode=0700",
];

function migratePortal(passwords) {
  const ca = readFileSync(path.join(work, "ca.crt"), "utf8");
  const migration = new URL(`postgres://portal_migrator:${passwords.migrator}@${databaseHosts[1]}:5432/portal`);
  migration.search = "sslmode=verify-full&sslrootcert=/run/portal-migration/ca.crt";
  docker(
    "run",
    "--rm",
    "--network",
    run,
    ...limits,
    ...projection("/run/portal-migration", {
      "database-url": migration.href,
      "ca.crt": ca,
    }),
    images.portal,
    "--migrate",
    "--migration-database-projection",
    "/run/portal-migration/database-url",
    "--runtime-role",
    "portal_web",
  );
}

/** Start the portal, or replace the running one, as a changed setting does in production. */
async function startPortal({ client, customers, directory, operator }, passwords, portalSecret, signUp, requestsEnabled) {
  if (containers.portal) docker("rm", "--force", "--volumes", containers.portal);
  const ca = readFileSync(path.join(work, "ca.crt"), "utf8");
  const { args } = readYaml("deploy/base/webapp.yaml").spec;
  start(
    "portal",
    images.portal,
    [
      "--network-alias",
      "portal",
      ...limits,
      ...environment({ SSL_CERT_FILE: "/run/webapp-inputs/portal-database-ca" }),
      ...projection("/run/webapp-inputs", {
        "portal-settings": portalSettings(
          {
            password: passwords.web,
            PORTAL_OPERATOR_SUBJECTS: subject(operator.userId),
            PORTAL_UPSTREAM_CLIENT_ID: client.clientId,
            PORTAL_ZITADEL_ORG_ID: customers,
          },
          signUp,
          requestsEnabled,
        ),
        "portal-client-secret": portalSecret,
        "portal-zitadel-token": directory,
        "portal-database-ca": ca,
        "portal-stalwart-booking": "{}",
        "smtp-username": "check",
        "smtp-password": "check",
        "portal-company-stripe-key": "",
        "portal-company-stripe-webhook-secret": "",
        "numina-api-key": `numi_${randomBytes(24).toString("hex")}`,
        "stripe-api-key": "",
        "stripe-webhook-secret": "",
        "portal-github-app": "",
      }),
    ],
    args,
  );
  await until("the portal start", () => call("GET", `${portal}/healthz`));
}

// --- People and their browsers ------------------------------------------------

/** The current authenticator code (RFC 6238); one code is never used twice. */
async function code(person) {
  const step = () => Math.floor(Date.now() / 30000);
  while (step() <= (person.step ?? 0)) await pause(500);
  person.step = step();
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  const bits = [...person.authenticator]
    .map((letter) => alphabet.indexOf(letter).toString(2).padStart(5, "0"))
    .join("");
  const key = Buffer.from(bits.match(/.{8}/g).map((byte) => parseInt(byte, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(person.step));
  const digest = createHmac("sha1", key).update(counter).digest();
  return String((digest.readUInt32BE(digest[19] & 15) & 0x7fffffff) % 1000000).padStart(6, "0");
}

const submit = (page) =>
  Promise.all([page.waitForLoadState("load"), page.locator("button[type=submit]").first().click()]);
const shown = (page, selector) => page.locator(selector).first().isVisible();

/** Answer the sign-in service's pages in whatever order it shows them, up to the portal page that has this form. */
async function signIn(page, person, arrived = "form[action*='/logout']") {
  const inPortal = () => page.url().startsWith(`${portal}/`);
  for (let step = 0; step < 15; step++) {
    await page.waitForLoadState("load");
    // On a phone, signing out is inside the closed menu, so the form is on the page but not visible.
    if (inPortal() && (await page.locator(arrived).count())) return;
    const alert = page.locator(".lgn-error").first();
    if (await alert.isVisible()) throw new Error(`the sign-in service says: ${(await alert.innerText()).trim()}`);
    if (await shown(page, "#loginName")) await page.fill("#loginName", person.email);
    else if (await shown(page, "#password")) await page.fill("#password", person.password);
    else if (await shown(page, "#secret")) {
      person.authenticator = (await page.locator("#secret").innerText()).trim();
      await page.fill("#code", await code(person));
    } else if (await shown(page, "input[name=provider][value='0'], label[for^='0']")) {
      await page.locator("input[name=provider][value='0']").check({ force: true });
    } else if (await shown(page, "#code")) await page.fill("#code", await code(person));
    else if (!(await shown(page, "button[type=submit]")) || inPortal()) {
      // Also when the portal has just come back: its own buttons are not part of the sign-in.
      await pause(500);
      continue;
    }
    await submit(page);
  }
  throw new Error("the sign-in did not reach the portal");
}

/** Whether the sign-in service still takes this person's password, in a fresh browser. */
async function passwordTaken(browser, person) {
  const page = await visit(browser);
  await page.goto(`${portal}/sign-in?lang=en`);
  await page.fill("#loginName", person.email);
  await submit(page);
  await page.fill("#password", person.password);
  await submit(page);
  // It either asks for the second factor or refuses in its own words; anything else is a broken page.
  const answer = await until(
    "a clear answer from the sign-in service",
    async () => {
      if (await shown(page, "#code")) return "taken";
      return (await page.getByText("Username or Password is invalid").isVisible()) && "refused";
    },
    20,
  );
  await page.context().close();
  return answer === "taken";
}

/** Try to sign in with this password in a fresh browser, and return what the sign-in service then shows. */
async function tryPassword(browser, person, password) {
  const page = await visit(browser);
  await page.goto(`${portal}/sign-in?lang=en`);
  await page.fill("#loginName", person.email);
  await submit(page);
  // A locked account is refused before the password is asked for.
  if (await shown(page, "#password")) {
    await page.fill("#password", password);
    await submit(page);
  }
  const text = await page.locator("body").innerText();
  await page.context().close();
  return text;
}

let lastPage;
async function visit(browser, screen = {}) {
  const context = await browser.newContext({ ignoreHTTPSErrors: true, locale: "en-GB", ...screen });
  context.setDefaultTimeout(20000);
  lastPage = await context.newPage();
  return lastPage;
}

const press = (page, name) =>
  Promise.all([page.waitForEvent("load"), page.getByRole("button", { name, exact: true }).first().click()]);

/** The operator's own search under Customers. */
async function findCustomer(page, email) {
  await page.goto(`${portal}/operator/customer-accounts?lang=en&q=${encodeURIComponent(email)}`);
  const row = page.locator("a.operator-workspace-row", { hasText: email });
  if ((await row.count()) === 1) return row;
  assert.equal(
    await page.getByText("No customers match your search.").isVisible(),
    true,
    "the customer search gave no clear answer",
  );
  return undefined;
}

// --- The walk -----------------------------------------------------------------

const passed = [];
const step = (text) => {
  passed.push(text);
  console.log(`ok - ${text}`);
};

/** Save an address in the portal, ask the sign-in provider to confirm it, and read what the page then says. */
async function confirmContact(page, customer, email) {
  await page.goto(`${portal}/contact?lang=en`);
  await page.fill("#contact-name", customer.name);
  await page.fill("#contact-email", email);
  await press(page, "Save contact details");
  const saved = page.locator("#contact-pending");
  assert.match(await saved.innerText(), /^This contact email is not verified\./);
  await press(page, "Confirm with your sign-in provider");
  await signIn(page, customer, "form.contact-form");
  const alert = page.locator(".form-error");
  const problem = (await alert.isVisible()) ? await alert.innerText() : "";
  await page.goto(`${portal}/contact?lang=en`);
  assert.equal(await page.inputValue("#contact-email"), email);
  return { problem, saved: await saved.innerText() };
}

async function contactAddress(page, customer) {
  const emails = async () => (await call("GET", `${inbox}/api/v1/messages?limit=1`)).total;
  const before = await emails();
  const other = await confirmContact(page, customer, "another.address@example.com");
  assert.match(other.problem, /could not be confirmed\. Reload your contact details and use the same sign-in account/);
  assert.match(other.saved, /^This contact email is not verified\./);
  step("A contact address that the sign-in provider does not know stays unconfirmed, and the page says what to do.");
  const own = await confirmContact(page, customer, customer.email);
  assert.equal(own.problem, "");
  assert.match(own.saved, /^Confirmed by your sign-in provider\./);
  assert.equal(await emails(), before, "confirming a contact address sent an email");
  step("The customer confirms the address they sign in with. The portal shows it as confirmed and sends no email.");
}

/** The portal's stored session behind this browser, or undefined when there is none. */
async function storedSession(page) {
  const cookies = await page.context().cookies(portal);
  const token = cookies.find(({ name }) => name === "__Host-portal_session")?.value;
  assert.ok(token, "the browser has no portal session");
  const key = createHash("sha256").update(token).digest("base64url");
  const where = `WHERE token='${key}'`;
  const ends = sql(`\\connect portal\nSELECT round(extract(epoch FROM expiry)*1000) FROM portal_sessions ${where};\n`)
    .toString()
    .trim();
  return ends === "" ? undefined : { ends: Number(ends), where };
}

async function reviewEmails(browser, page, customer) {
  const answer = page.getByText("You have opted out of review emails.");
  await page.goto(`${portal}/email-preferences?lang=en`);
  assert.equal(await answer.isVisible(), false, "a new customer has already opted out");
  await press(page, "Opt out of review emails");
  assert.equal(await answer.isVisible(), true);
  await page.goto(`${portal}/?lang=en`);
  const { where } = await storedSession(page);
  const menu = page.locator(".workspace-toggle:not([open]) summary");
  if (await menu.isVisible()) await menu.click();
  await page.locator("form[action*='/logout'] button[type=submit]").first().click();
  await until(
    "the sign-out",
    () => sql(`\\connect portal\nSELECT count(*) FROM portal_sessions ${where};\n`).toString().trim() === "0",
  );
  await page.context().close();

  const back = await visit(browser);
  const from = Date.now();
  await back.goto(`${portal}/sign-in?lang=en`);
  await signIn(back, customer);
  const to = Date.now();
  await back.goto(`${portal}/email-preferences?lang=en`);
  assert.equal(
    await back.getByText("You have opted out of review emails.").isVisible(),
    true,
    "the choice was lost after signing out",
  );
  step("The customer opts out of review emails, signs out and signs in again. The choice is still there.");
  return { page: back, from, to };
}

async function sessionEnds({ page, from, to }, customer) {
  const requests = `${portal}/requests?lang=en`;
  const { ends, where } = await storedSession(page);
  assert.ok(ends >= from + sessionLength && ends <= to + sessionLength, "the session does not last 30 minutes");
  while (Date.now() < to + (proof + 5) * 1000) await pause(500);
  assert.equal((await page.goto(requests)).status(), 200, "Requests closed when the sign-in proof expired");
  assert.equal((await storedSession(page)).ends, ends, "opening a page moved the end of the session");
  step("Requests still opens after the sign-in proof has expired. The session ends 30 minutes after the sign-in.");

  // Only the stored end moves, so the portal decides exactly as it does after 30 minutes.
  sql(`\\connect portal\nUPDATE portal_sessions SET expiry=now() ${where};\n`);
  assert.equal((await page.goto(requests)).status(), 403, "Requests opened after the session had ended");
  assert.equal(await page.getByRole("heading", { name: "Sign in to continue" }).isVisible(), true);
  await page.locator("a.button[href*='/sign-in']").click();
  await signIn(page, customer);
  assert.equal((await page.goto(requests)).status(), 200);
  step("After the session has ended, Requests asks the customer to sign in again, and then it opens.");
}

async function customerAccountID(api, email, customers) {
  const { result } = await api("POST", "/v2/users", { queries: [{ emailQuery: { emailAddress: email } }] });
  assert.equal(result.length, 1);
  assert.equal(result[0].details.resourceOwner, customers);
  return result[0].userId;
}

/** The two cases in server/SUPPORT.md, "A customer who can't sign in". */
async function cannotSignIn(browser, page, customer, { api, customers }) {
  await page.context().close();
  const account = `/v2/users/${await customerAccountID(api, customer.email, customers)}`;
  const state = async () => (await api("GET", account)).user.state;

  for (let attempt = 0; (await state()) !== "USER_STATE_LOCKED"; attempt++) {
    assert.ok(attempt < 10, "wrong passwords never locked the account");
    await tryPassword(browser, customer, secret());
  }
  assert.match(await tryPassword(browser, customer, customer.password), /locked/i);
  await api("POST", `${account}/unlock`, {});
  await until("the account to open", async () => (await state()) === "USER_STATE_ACTIVE");
  const unlocked = await visit(browser);
  await unlocked.goto(`${portal}/sign-in?lang=en`);
  const authenticator = customer.authenticator;
  await signIn(unlocked, customer);
  assert.equal(customer.authenticator, authenticator, "unlocking the account asked for a new second factor");
  await unlocked.context().close();
  step("After too many wrong passwords the account is locked. Once unlocked, the same password and code work again.");

  await api("DELETE", `${account}/totp`);
  const replaced = await visit(browser);
  await replaced.goto(`${portal}/sign-in?lang=en`);
  await signIn(replaced, customer);
  assert.notEqual(customer.authenticator, authenticator, "the customer did not set up a new authenticator");
  step("The customer has lost their phone. Once the old authenticator is removed, they add a new one and get in.");
  return replaced;
}

/** Open every folded part of the page, so that its text can be read and filled in. */
const unfold = (within) =>
  within.locator("details").evaluateAll((all) => {
    for (const details of all) details.open = true;
  });

/** Open the page again and go to one place on it. A new place alone would keep the page from before. */
async function openAt(page, url, place) {
  const response = await page.goto(url);
  await page.goto(url + place);
  return response;
}

async function selectedProjectTab(office, target) {
  const selected = await office.locator(".project-tabs a").evaluateAll((links) =>
    links.filter((link) => getComputedStyle(link).boxShadow !== "none").map((link) => link.hash),
  );
  assert.deepEqual(selected, [target]);
}

/** The operator saves the next version of an offer and shares it with the customer. */
async function shareOffer(office, request, version, { scope, deliverables, oneTime, monthly }) {
  await openAt(office, `${portal}/operator/requests/${request}?lang=en`, "#offer-editor-title");
  // The terms start folded, and hosting needs a description of the data processing in both languages.
  await unfold(office.locator("form.offer-editor"));
  await office.selectOption("#proposal-service-kind", "software");
  for (const [field, value] of Object.entries({
    "#scope": scope,
    "#deliverables": deliverables,
    "#one-time": oneTime,
    "#monthly": monthly,
    "#proposal-delivery-days": 21,
    "#one-time-terms": "Paid once.",
    "#monthly-terms": "Paid every month.",
    "#processing-schedule-en": "Made-up data only.",
    "#processing-schedule-da": "Kun opdigtede data.",
  })) {
    await office.fill(field, String(value));
  }
  await press(office, "Save private draft");
  await office.goto(office.url().split("#")[0]);
  await selectedProjectTab(office, "#offer");
  await office.locator('a[href="#latest-private-offer"]').first().click();
  await office.getByText(`Share version ${version}`, { exact: true }).click();
  await press(office, `Share version ${version} for review`);
}

/** Wait for one email, if need be the one with these words. The portal sends the emails in its queue once a minute. */
async function emailed(to, subject, words = "") {
  const query = encodeURIComponent(`to:${to} subject:"${subject}"${words && ` "${words}"`}`);
  return until(
    `the email "${subject}"`,
    async () => {
      const { messages } = await call("GET", `${inbox}/api/v1/search?query=${query}`);
      return messages.length > 0 && call("GET", `${inbox}/api/v1/message/${messages[0].ID}`);
    },
    120,
  );
}

/** The customer accepts the offer that is shared now. */
async function acceptOffer(page, request) {
  await page.goto(`${portal}/requests/${request}?lang=en`);
  await press(page, "Review before accepting");
  await page.check("#confirm-proposal");
  await press(page, "Confirm this proposal");
}

/** The customer asks for a website, and the page they come to names the new request. */
async function sendRequest(page, lang, title, brief, name, earlier = 0) {
  await page.goto(`${portal}/requests/new?lang=${lang}`);
  // The first request asks who the customer is when introductions are enabled.
  if (await page.locator("#introduction-kind").count()) {
    assert.equal(earlier, 0, "a returning customer was asked to introduce themselves again");
    await page.selectOption("#introduction-kind", "private");
    await page.fill("#introduction-name", name);
    await page.fill("#introduction-about", "I help people find local shops.");
  }
  await page.selectOption("#request-product", "website");
  await page.fill("#request-title", title);
  await page.fill("#request-brief", brief);
  const invalid = await page.locator("form.request-form :invalid").evaluateAll((fields) => fields.map((field) => field.id));
  assert.deepEqual(invalid, [], "the browser cannot submit the request with these invalid fields");
  const [submitted] = await Promise.all([
    page.waitForRequest((request) => request.method() === "POST" && request.url() === `${portal}/requests`),
    press(page, lang === "da" ? "Send forespørgsel" : "Send request"),
  ]);
  const form = submitted.postData();
  assert.ok(form, "the submitted request had no form data");
  const receipt = new URL(page.url());
  const request = receipt.pathname.match(/\/requests\/([A-Z2-7]{26})$/)?.[1];
  assert.ok(request, `sending a request led to ${page.url()}`);
  const [retry] = await Promise.all([
    page.waitForResponse((response) => response.request().method() === "POST" && response.url() === `${portal}/requests`),
    page.waitForEvent("load"),
    page.evaluate((data) => {
      const retryForm = Object.assign(document.createElement("form"), { method: "post", action: "/requests" });
      for (const [name, value] of new URLSearchParams(data)) {
        retryForm.append(Object.assign(document.createElement("input"), { type: "hidden", name, value }));
      }
      document.body.append(retryForm);
      retryForm.submit();
    }, form),
  ]);
  assert.equal(retry.status(), 303, "retrying the same request did not return a receipt");
  assert.equal(page.url(), receipt.href, "retrying the same request changed its receipt");
  assert.equal((await page.goto(`${portal}/requests?lang=${lang}`)).status(), 200);
  assert.equal(await page.locator(".request-history-row").count(), earlier + 1, "retrying created another request");
  return request;
}

async function acceptedTerms(office, page, customer) {
  const request = await sendRequest(page, "en", "Clara's new website", "A website that shows the opening hours.", customer.name);
  const agreed = { scope: "Five pages.", deliverables: "The opening hours.", oneTime: 23456, monthly: 678 };
  await shareOffer(office, request, 1, agreed);

  const from = Math.floor(Date.now() / 1000) * 1000;
  await acceptOffer(page, request);
  const to = Date.now();

  /** The one recorded agreement has to show exactly what the customer accepted, and when. */
  const recorded = async (state) => {
    await page.goto(`${portal}/requests/${request}?lang=en`);
    await unfold(page);
    const agreement = page.getByRole("region", { name: "Recorded acceptance", exact: true });
    assert.equal(await agreement.count(), 1, "the page does not show one recorded agreement");
    const text = await agreement.innerText();
    // This walks released versions, and older ones write 23456 without a separator.
    const plain = text.replace(/(\d),(?=\d{3}\b)/g, "$1");
    for (const part of [
      "Version 1",
      state,
      agreed.scope,
      agreed.deliverables,
      `${agreed.oneTime} DKK`,
      `${agreed.monthly} DKK`,
    ]) {
      assert.ok(plain.includes(part), `the recorded agreement does not show "${part}":\n${text}`);
    }
    const at = Date.parse(await agreement.locator("time").getAttribute("datetime"));
    assert.ok(at >= from && at <= to, "the recorded agreement has another date than the acceptance");
  };
  await recorded("This is the currently shared proposal.");
  step("The customer accepts the operator's offer. The recorded agreement shows its scope, prices and date.");

  const next = { scope: "Nine pages.", deliverables: "A web shop.", oneTime: 34567, monthly: 789 };
  await shareOffer(office, request, 2, next);
  await recorded("this acceptance does not cover new scope.");
  step("After the operator shares a new offer, the agreement still shows what the customer accepted, and when.");
  return request;
}

/** The customer orders the accepted offer by invoice. Before is called on the page with the order form. */
async function orderByInvoice(page, customer, request, before = async () => {}) {
  // The invoice needs an address, so the order waits for it.
  const order = page.getByRole("button", { name: "Order with obligation to pay", exact: true });
  await page.goto(`${portal}/requests/${request}?lang=en`);
  assert.equal(await order.count(), 0, "the customer can order without an address for the invoice");
  await Promise.all([page.waitForEvent("load"), page.locator("#missing-contact-details a.button").click()]);
  // Somebody who has just signed up has saved no contact details yet.
  await page.fill("#contact-name", customer.name);
  await page.fill("#contact-email", customer.email);
  await page.selectOption("#contact-country", "DK");
  await page.fill("#contact-street", "Example Street 1");
  await page.fill("#contact-zip", "8000");
  await page.fill("#contact-city", "Example City");
  await press(page, "Save and return to request");
  assert.equal(new URL(page.url()).pathname, `/requests/${request}`, "saving the address leaves the order");

  assert.match(await page.locator(".checkout-decision").innerText(), /Invoice \(bank transfer\)/);
  const reviewedTerms = await page
    .locator(".checkout-project .project-resources > details.order-terms > p.request-brief")
    .allTextContents();
  assert.equal(reviewedTerms.length, 3, "checkout must show both language copies and the processing agreement");
  for (const box of await page.locator("form.project-order-form input[type=checkbox][required]").all()) {
    assert.equal(await order.isDisabled(), true, "the customer can order before every box is ticked");
    await box.check();
  }
  await before();
  const orderURL = `${portal}/requests/${request}/orders`;
  const [submitted] = await Promise.all([
    page.waitForResponse((response) => response.request().method() === "POST" && response.url() === orderURL),
    press(page, "Order with obligation to pay"),
  ]);
  assert.equal(submitted.status(), 303, "placing an invoice order must redirect to its receipt");
  await page.locator('.project-tabs [href="#order-payment"]').click();
  const number = (await page.locator(".recorded-order code").first().innerText()).trim();
  assert.match(number, /^\S{10,}$/, "the order page shows no order number");

  const mail = await emailed(customer.email, "Order confirmation");
  assert.ok(mail.Text.includes(number), "the order confirmation does not name the order");

  await page.locator('.project-tabs [href="#project-details"]').click();
  const [download] = await Promise.all([
    page.waitForEvent("download"),
    page.getByRole("link", { name: "Download your order confirmation", exact: true }).click(),
  ]);
  const saved = readFileSync(await download.path(), "utf8").replaceAll("\r\n", "\n").trimEnd();
  assert.ok(saved === mail.Text.replaceAll("\r\n", "\n").trimEnd(), "the downloaded receipt differs from the email");
  for (const terms of reviewedTerms) {
    assert.ok(terms.trim().length > 0 && saved.includes(terms), "the receipt does not preserve all the reviewed terms");
  }
}

async function placesOrder(page, customer, request) {
  const offer = await emailed(customer.email, "Your proposal has been updated");
  const shown = `${portal}/requests/${request}?lang=en`;
  assert.ok(offer.Text.includes(shown), "the email about the new offer does not lead to it");
  await acceptOffer(page, request);
  await orderByInvoice(page, customer, request);
  step("The customer orders by invoice. The download and email agree and preserve the complete checkout terms.");

  const operator = runtime["portal-settings"].match(/^PORTAL_OPERATOR_MAIL=(\S+)$/m)[1];
  for (const subject of ["Ny forespørgsel i portalen", "Et tilbud er accepteret", "Ny bestilling i portalen"]) {
    const { Text: text } = await emailed(operator, subject);
    assert.ok(
      text.includes(`${portal}/operator/requests/${request}?lang=da`),
      `"${subject}" does not lead to the request`,
    );
    assert.doesNotMatch(text, /clara|opening hours/i, `"${subject}" shows something from the customer`);
  }
  step(
    "The operator gets an email about the request, the accepted offer and the order, with nothing from the customer.",
  );
}

/** The last day of the 21 agreed days, counted in Denmark. The order can be from just before midnight. */
const deliveryDays = () =>
  [0, 30].map((minutes) => {
    const placed = new Date(Date.now() - minutes * 60000);
    const ordered = placed.toLocaleDateString("sv-SE", { timeZone: "Europe/Copenhagen" });
    const last = new Date(Date.parse(ordered) + 21 * 86400000);
    return last.toLocaleDateString("en-GB", { day: "numeric", month: "long", year: "numeric", timeZone: "UTC" });
  });

/** The terms say that customers can follow their project in the portal. */
async function followsProject(office, page, request) {
  const updates = page.locator("#project-progress", { hasText: "Work in progress" });
  assert.equal(await updates.count(), 0, "the work started by itself");
  await openAt(office, `${portal}/operator/requests/${request}?lang=en`, "#update-status");
  // Before portal 3.143.0 the operator picked the status from a list.
  const list = office.locator("#progress-stage");
  if (await list.count()) await list.selectOption({ label: "Work in progress" });
  else await office.locator(".project-progress-choice summary", { hasText: "Work in progress" }).click();
  await press(office, "Publish update");
  await page.goto(`${portal}/requests/${request}?lang=en`);
  await page.locator('.project-tabs [href="#project-progress"]').click();
  assert.equal(await updates.getByRole("heading", { name: "Project updates" }).isVisible(), true);
  const delivery = (await page.locator("#agreed-delivery").innerText()).trim();
  assert.ok(
    deliveryDays().some((day) => delivery === `Agreed delivery: by ${day}`),
    `the project shows another delivery date than the offer: "${delivery}"`,
  );
  step("The operator publishes an update. The customer sees it on the order, with the agreed delivery date.");
}

async function customerCheckout(browser, operator, restart) {
  const customer = { email: "clara.customer@example.com", name: "Clara Customer", password: secret() };
  const office = await visit(browser);
  await office.goto(`${portal}/sign-in?lang=en`);
  await signIn(office, operator);
  await office.goto(`${portal}/operator/customers?lang=en&view=new`);
  await office.locator("form[action*='/operator/api/workspaces'] input[name=display_name]").last().fill("Clara's shop");
  await office.locator("form[action*='/operator/api/workspaces'] button[type=submit]").last().click();
  await office.goto(`${portal}/operator/invitations/new?lang=en`);
  await office.selectOption("#invite-workspace", { label: "Clara's shop" });
  await office.fill("#invite-name", customer.name);
  await office.fill("#invite-email", customer.email);
  await press(office, "Invite customer");
  step("The operator signs in with a second factor, creates a workspace and invites a customer.");

  const mail = await until("the invitation email", async () => {
    const { messages } = await call(
      "GET",
      `${inbox}/api/v1/search?query=${encodeURIComponent(`to:${customer.email}`)}`,
    );
    return messages.length > 0 && call("GET", `${inbox}/api/v1/message/${messages[0].ID}`);
  });
  const links = [...mail.HTML.replaceAll("&amp;", "&").matchAll(/href="([^"]+)"/g)].map((match) => match[1]);
  const invitation = links.find((link) => link.startsWith(`${accounts}/ui/login/user/init`));
  assert.ok(invitation, "the invitation email has no link to choose a password");
  const home = await visit(browser);
  await home.goto(invitation);
  await home.fill("#password", customer.password);
  await home.fill("#passwordconfirm", customer.password);
  await submit(home);
  await home.goto(`${portal}/sign-in?lang=en`);
  await signIn(home, customer);
  step("The customer opens the emailed invitation, chooses a password, adds a second factor and reaches the portal.");
  await contactAddress(home, customer);
  const session = await reviewEmails(browser, home, customer);
  await sessionEnds(session, customer);
  const request = await acceptedTerms(office, session.page, customer);
  const receipt = `${portal}/requests/${request}?lang=en`;
  await restart(false, false);
  assert.equal((await openAfterPortalRestart(session.page, receipt)).status(), 404, "the receipt is visible with requests off");
  assert.equal(
    (await session.page.goto(`${portal}/requests/new?lang=en`)).status(),
    404,
    "intake is open with requests off",
  );
  await restart(false);
  assert.equal(
    (await openAfterPortalRestart(session.page, receipt)).status(),
    200,
    "the receipt is missing after requests return",
  );
  assert.equal(session.page.url(), receipt, "restoring requests did not open the same receipt");
  step(
    "Retrying the request gives the same receipt. Switching requests off hides it and closes intake. Restoring the setting brings the same receipt back.",
  );
  await placesOrder(session.page, customer, request);
  return { office, page: session.page, customer, request };
}

async function closedAccount(browser, { api, customers }, { office, page, customer, request }) {
  await followsProject(office, page, request);
  const back = await cannotSignIn(browser, page, customer, { api, customers });
  await back.context().close();

  await (await until("the customer in the directory", () => findCustomer(office, customer.email))).click();
  assert.equal(await office.locator(".customer-account-details .operator-status").innerText(), "Active");
  const workspaceLink = office.locator(".operator-workspace-index a[href*='/operator/customers?'][href*='workspace=']").first();
  const workspaceName = (await workspaceLink.innerText()).trim();
  const workspaceURL = new URL(await workspaceLink.getAttribute("href"), office.url());
  const removeLink = office.getByRole("link", { name: customer.email, exact: false })
    .and(office.locator("a.operator-danger-link[href*='view=remove']"));
  const removalDialog = office.locator("#remove-member-dialog");
  const confirmRemoval = office.locator("form[action*='/operator/api/members/remove'] button[type=submit]");
  for (const lang of ["da", "en"]) {
    workspaceURL.searchParams.set("lang", lang);
    await office.goto(workspaceURL.href);
    await removeLink.click();
    if (await removalDialog.count() === 0) {
      // Older releases use the same confirmation on a separate page.
      await confirmRemoval.click();
      break;
    }
    assert.equal(office.url(), workspaceURL.href);
    assert.ok(await removalDialog.isVisible(), "the workspace removal dialog did not open");
    assert.equal(await removalDialog.locator("p strong").innerText(), workspaceName);
    assert.ok((await removalDialog.locator("[data-member-removal-target]").innerText()).includes(customer.email));
    await removalDialog.getByRole("button", { name: lang === "da" ? "Annuller" : "Cancel" }).click();
    await removalDialog.waitFor({ state: "hidden" });
    assert.equal(await removeLink.evaluate((link) => document.activeElement === link), true);
    if (lang === "en") {
      await removeLink.click();
      await Promise.all([office.waitForEvent("load"), confirmRemoval.click()]);
      assert.equal(office.url(), workspaceURL.href);
      assert.equal(await removeLink.count(), 0, "the removed member is still on the same workspace page");
    }
  }
  await (await until("the former customer in the directory", () => findCustomer(office, customer.email))).click();
  assert.equal(await office.locator(".customer-account-details .operator-status").innerText(), "Former customer");
  const deadline = await office.locator(".customer-account-details time").getAttribute("datetime");
  const days = Math.round((Date.parse(deadline) - Date.now()) / 86400000);
  assert.ok(days >= 29 && days <= 31, `the account is kept until ${deadline}`);
  assert.equal(await passwordTaken(browser, customer), true, "the password must still work before the deletion");
  step("Removed from the workspace, the customer is a former customer with 30 days left. The password still works.");

  const accountID = await customerAccountID(api, customer.email, customers);
  const event = await until("the fictional customer's sign-in audit event", async () => {
    const [first] = await signInEvents(api, accountID, { asc: true });
    return first;
  });
  await api("DELETE", `/v2/users/${accountID}`);
  await until(
    "the deletion in the operator's search",
    async () => (await findCustomer(office, customer.email)) === undefined,
    30,
  );
  assert.equal(await passwordTaken(browser, customer), false, "the password of a deleted account was accepted");
  step("After the sign-in account is deleted, the portal no longer finds the email and the old password is refused.");
  return { office, accountID, event };
}

async function signInEvents(api, accountID, query = {}) {
  const { events = [] } = await api("POST", "/admin/v1/events/_search", {
    aggregateId: accountID,
    eventTypes: ["user.human.password.check.succeeded"],
    limit: 1,
    ...query,
  });
  return events;
}

async function checkSignInAudit(browser, { api, operator }, system, { accountID, event }) {
  assert.ok(
    event.sequence && Number.isFinite(Date.parse(event.creationDate)),
    "the recorded event has no identity or time",
  );
  const recordedEventVisible = async () => {
    const [first] = await signInEvents(api, accountID, { asc: true });
    return first?.sequence === event.sequence;
  };
  await until("the same audit event after account removal", recordedEventVisible, 30);

  const { result } = await system("POST", "/instances/_search", { query: { limit: 2 } });
  assert.ok(result?.length === 1 && /^\d+$/.test(result[0].id), "the disposable service must have one instance");
  const limits = `/instances/${result[0].id}/limits`;
  const retentionSeconds = 30;
  await until("the recorded event to fall outside the short query window", () => {
    return Date.now() - Date.parse(event.creationDate) > (retentionSeconds + 1) * 1000;
  }, retentionSeconds + 5);

  try {
    await system("PUT", limits, { auditLogRetention: `${retentionSeconds}s` });
    await until("the short query window to hide the original event", async () => !(await recordedEventVisible()), 30);

    const recent = await visit(browser);
    const started = Date.now();
    try {
      await recent.goto(`${portal}/sign-in?lang=en`);
      await signIn(recent, operator);
      await until("a recent sign-in event to remain visible", async () => {
        const [latest] = await signInEvents(api, operator.userId);
        return latest && Date.parse(latest.creationDate) >= started;
      }, 20);
      assert.equal(await recordedEventVisible(), false, "the short query window still returned the original event");
    } finally {
      await recent.context().close();
    }
  } finally {
    await system("DELETE", limits);
  }

  await until("the original event after resetting the query window", recordedEventVisible, 30);
  step(
    "The original sign-in event remained after account removal. The short query window hid it and kept a recent sign-in visible. Resetting the window made the original event visible again.",
  );
}

// --- Two strangers who sign up by themselves ----------------------------------

const computer = { viewport: { width: 1280, height: 900 } };
const phone = { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true };

/** Nobody should have to scroll sideways. */
async function fits(page, name) {
  const wider = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  assert.ok(wider <= 0, `"${name}" is ${wider} pixels wider than the screen`);
}

/** One page has to be in this language, have this heading, and fit the screen. */
async function readable(page, lang, heading) {
  assert.equal(await page.locator("html").getAttribute("lang"), lang, `${page.url()} is in another language`);
  assert.equal((await page.locator("h1").innerText()).trim(), heading);
  await fits(page, heading);
}

const signUpWords = {
  en: {
    ask: "Ask for an account",
    asked: "Check your email",
    subject: "Confirm your email address",
    confirm: "Confirm your email address",
    ready: "Choose a password",
    expired: "This link no longer works",
  },
  da: {
    ask: "Få en konto",
    asked: "Se din e-mail",
    subject: "Din e-mailadresse skal bekræftes",
    confirm: "Bekræft din e-mailadresse",
    ready: "Vælg en adgangskode",
    expired: "Linket virker ikke længere",
  },
};

const send = (page) =>
  Promise.all([page.waitForEvent("load"), page.locator("main form button[type=submit]").first().click()]);

/** Fill in the form like a person: the portal refuses one that is sent within three seconds. */
async function askForAccount(page, person) {
  await page.goto(`${portal}/sign-up?lang=${person.lang}`);
  await readable(page, person.lang, signUpWords[person.lang].ask);
  const [first, last] = person.name.split(" ");
  await page.fill("#sign-up-first-name", first);
  await page.fill("#sign-up-last-name", last);
  await page.fill("#sign-up-email", person.email);
  await pause(3500);
  await send(page);
  await readable(page, person.lang, signUpWords[person.lang].asked);
  return page.locator("main").innerText();
}

/** The form, the page behind the emailed link and a link that has ended, in each language and on each screen. */
async function signUpPages(browser, link) {
  for (const [lang, words] of Object.entries(signUpWords)) {
    for (const screen of [computer, phone]) {
      const page = await visit(browser, screen);
      await page.goto(`${portal}/sign-up?lang=${lang}`);
      await readable(page, lang, words.ask);
      const confirm = new URL(link);
      confirm.searchParams.set("lang", lang);
      await page.goto(confirm.href);
      await readable(page, lang, words.confirm);
      confirm.searchParams.set("code", "A".repeat(26));
      await page.goto(confirm.href);
      await readable(page, lang, words.expired);
      await page.context().close();
    }
  }
}

/** A stranger asks for an account and comes to an empty workspace of their own. */
async function signsUp(browser, person) {
  const words = signUpWords[person.lang];
  const page = await visit(browser, person.screen);
  await askForAccount(page, person);
  const mail = await emailed(person.email, words.subject);
  const link = mail.Text.match(/https:\/\/\S+\/sign-up\/confirm\?\S+/)?.[0];
  assert.ok(link?.startsWith(`${portal}/`), "the email has no link that confirms the address");
  if (person.looksAround) await signUpPages(browser, link);
  await page.goto(link);
  await readable(page, person.lang, words.confirm);
  await send(page);
  await readable(page, person.lang, words.ready);
  const choose = await page.locator("main a.button").getAttribute("href");
  assert.ok(choose.startsWith(`${accounts}/ui/login/user/invite?`), "the page does not lead to a password");
  await page.goto(choose);
  await page.fill("#password", person.password);
  await page.fill("#passwordconfirm", person.password);
  await submit(page);
  await page.goto(`${portal}/sign-in?lang=${person.lang}`);
  await signIn(page, person);
  assert.ok(person.authenticator, "the new customer got in without a second factor");
  assert.equal((await page.goto(`${portal}/requests?lang=${person.lang}`)).status(), 200);
  assert.equal(await page.locator(requestLinks).count(), 0, "a new workspace already has a request");
  return page;
}

const requestLinks = "main a[href*='/requests/']:not([href*='/requests/new'])";

/** Remember every link and form on this page that belongs to the request, with the form filled in. */
async function remember(page, request, ways) {
  await unfold(page);
  const found = await page.evaluate((id) => {
    const own = (url) => new URL(url, location.href);
    const links = [...document.querySelectorAll("a[href]")].map((link) => ({ at: own(link.href) }));
    const forms = [...document.querySelectorAll("form")].map((form) => {
      const fields = new URLSearchParams();
      for (const field of form.elements) {
        if (!field.name || field.name === "csrf_token") continue;
        if (field.type === "radio" && !field.checked) continue;
        fields.append(field.name, field.value || "made up");
      }
      const at = own(form.getAttribute("action") ?? "");
      return { at, fields: [...fields], post: form.method === "post" };
    });
    return [...links, ...forms]
      .filter(({ at }) => at.origin === location.origin && at.pathname.includes(id))
      .map(({ at, fields, post }) => ({ path: at.pathname + at.search, fields, post: Boolean(post) }));
  }, request);
  for (const way of found) ways.set(`${way.post ? "POST" : "GET"} ${way.path}`, way);
}

/** What the portal answers when this customer opens one address or sends one form. */
async function answerTo(page, { path: at, fields, post }) {
  let response;
  if (post) {
    await page.goto(`${portal}/contact?lang=en`);
    [response] = await Promise.all([
      page.waitForResponse((answer) => answer.request().method() === "POST"),
      page.waitForEvent("load"),
      page.evaluate(
        ([action, values]) => {
          const form = Object.assign(document.createElement("form"), { method: "post", action });
          const token = document.querySelector("input[name=csrf_token]").value;
          for (const [name, value] of [["csrf_token", token], ...values]) {
            form.append(Object.assign(document.createElement("input"), { type: "hidden", name, value }));
          }
          document.body.append(form);
          form.submit();
        },
        [at, fields],
      ),
    ]);
  } else response = await page.goto(portal + at);
  return { status: response.status(), text: await page.locator("body").innerText() };
}

/** Try everything the owner can do with a request as somebody else. It has to look like a request that isn't there. */
async function keptOut(page, request, ways) {
  const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  const guess = [...randomBytes(26)].map((byte) => letters[byte % 32]).join("");
  for (const [name, way] of ways) {
    const theirs = await answerTo(page, way);
    const missing = await answerTo(page, JSON.parse(JSON.stringify(way).replaceAll(request, guess)));
    assert.ok(theirs.status >= 400, `another customer got ${theirs.status} for ${name}`);
    assert.deepEqual(theirs, missing, `the answer shows another customer that the request exists: ${name}`);
  }
}

/** Everything the owner sees on their own request, to notice a change that somebody else made. */
async function ownView(page, request) {
  await page.goto(`${portal}/requests/${request}?lang=en`);
  return page.locator("main").innerText();
}

async function openAfterPortalRestart(page, url) {
  for (let retry = 0; ; retry++) {
    try {
      return await page.goto(url);
    } catch (error) {
      // Replacing the container can change Chromium's network and leave an error-page navigation in flight.
      const networkChanged =
        error instanceof Error &&
        (error.message.includes("net::ERR_NETWORK_CHANGED") ||
          error.message.includes('interrupted by another navigation to "chrome-error://chromewebdata/"'));
      if (!networkChanged || retry === 2) throw error;
      await pause(250);
    }
  }
}

const workspaceOf = (request) =>
  sql(`\\connect portal\nSELECT client_id FROM portal_requests WHERE id='${request}';\n`).toString().trim();

/** Declining lets the customer edit the request and accept only the new offer. */
async function declinesOffer(office, customer) {
  const { page, request, offer } = customer;
  const path = `/requests/${request}?lang=en`;
  await page.goto(portal + path);
  await press(page, "Review before accepting");
  await page.check("#confirm-proposal");
  const ways = new Map();
  await remember(page, request, ways);
  const stale = [...ways.values()].find((way) => way.post && way.path.endsWith("/proposal-acceptance"));
  assert.ok(stale, "the check did not find the original proposal's acceptance form");
  const reason = page.getByRole("combobox", { name: "What made you say no? (optional)", exact: true });
  const decline = page.getByRole("button", { name: "Yes, decline this proposal", exact: true });
  assert.equal(await reason.inputValue(), "", "an answer was selected before the customer chose one");
  await decline.focus();
  await page.keyboard.press("Shift+Tab");
  assert.equal(await reason.evaluate((select) => select === document.activeElement), true);
  await page.keyboard.press("ArrowDown");
  assert.equal(await reason.inputValue(), "price");
  await page.keyboard.press("Tab");
  assert.equal(await decline.evaluate((button) => button === document.activeElement), true);
  await Promise.all([page.waitForEvent("load"), page.keyboard.press("Enter")]);
  assert.equal(await page.getByText("Proposal declined", { exact: true }).count(), 1);
  assert.equal(await page.getByRole("button", { name: "Review before accepting", exact: true }).count(), 0);
  const receipt = page.getByRole("link", { name: "Download your decline receipt", exact: true });
  // Only Chromium uses the isolated front door configured by the host resolver rules.
  const [download] = await Promise.all([page.waitForEvent("download"), receipt.click()]);
  assert.equal(download.suggestedFilename(), "devantler-tech-proposal-decline.json");
  const declineReceipt = JSON.parse(readFileSync(await download.path(), "utf8"));
  assert.equal(declineReceipt.reason, "price");
  assert.equal(declineReceipt.proposal_version, 1);

  await page.getByRole("link", { name: "Edit request", exact: true }).click();
  const revisedBrief = "Add a page for seasonal bicycle repairs.";
  await page.fill("#request-brief", revisedBrief);
  await press(page, "Save changes");
  assert.equal(await page.getByText(revisedBrief, { exact: true }).count(), 1);
  const revisedScope = "Four pages, including seasonal repairs.";
  await shareOffer(office, request, 2, { ...offer, scope: revisedScope });

  const old = await answerTo(page, stale);
  assert.equal(old.status, 409, "the declined proposal was still available for acceptance");
  await acceptOffer(page, request);
  await page.goto(portal + path);
  await unfold(page);
  const agreement = page.getByRole("region", { name: "Recorded acceptance", exact: true });
  assert.equal(await agreement.count(), 1, "there is more than one recorded acceptance");
  assert.match(await agreement.innerText(), /Version 2/);
  assert.equal(await agreement.getByText(revisedScope, { exact: true }).count(), 1);
  step("The customer declines by keyboard, downloads their answer, edits the request and accepts only the revised version.");
}

/** Record a delivery by hand, then read the customer's single response from both sides. */
async function deliversProject(office, customer, other) {
  const { page, request } = customer;
  const customerPath = `/requests/${request}?lang=en`;
  const operatorURL = `${portal}/operator/requests/${request}?lang=en`;
  const evidence = "Delivered the fictional bakery website.";
  const answer = "Please make the opening hours easier to find.";
  const feedback = page.locator("#project-feedback");
  assert.equal(await feedback.count(), 0, "the customer can give delivery feedback before delivery");

  assert.equal(await page.locator("#pace-plan").count(), 0, "Pace plans are available before delivery");
  assert.equal((await openAt(office, operatorURL, "#review-delivery")).status(), 200);
  assert.match(await office.locator(".project-next").innerText(), /Hosting and monthly payments continue/);
  await office.locator("#delivery-evidence").fill(evidence);
  await office.locator("#final-decision").check();
  await press(office, "Mark as delivered");
  assert.match(await office.locator(".project-next").innerText(), /Delivered, hosting runs/);

  assert.equal((await page.goto(portal + customerPath)).status(), 200);
  await page.locator('.project-tabs [href="#project-progress"]').click();
  assert.equal(
    await page.locator("#project-progress").getByText("Delivered to you", { exact: true }).count(),
    1,
    "the customer does not see their verified delivery",
  );
  assert.ok(!(await page.locator("main").innerText()).includes(evidence), "the customer sees the operator's note");
  await page.locator('.project-tabs [href="#project-feedback"]').click();
  await feedback.locator("#feedback-outcome").selectOption("problem");
  await feedback.locator("#feedback-details").fill(answer);
  await press(page, "Send feedback");

  assert.equal((await page.reload()).status(), 200);
  assert.equal(await feedback.getByRole("heading", { name: "Your feedback was received", exact: true }).count(), 1);
  assert.equal(await feedback.getByText(answer, { exact: true }).count(), 1);
  assert.equal(await feedback.locator("form").count(), 0, "the customer can give feedback a second time");

  assert.equal((await openAt(office, operatorURL, "#customer-feedback")).status(), 200);
  const updates = office.locator("#project-progress");
  assert.equal(await updates.getByRole("heading", { name: "Customer feedback", exact: true }).count(), 1);
  assert.equal(await updates.getByText(answer, { exact: true }).count(), 1);
  assert.equal(await updates.getByText(evidence, { exact: true }).count(), 1);

  const unrelated = await answerTo(other.page, { path: customerPath });
  assert.equal(unrelated.status, 404, "another customer could open the delivered project");
  for (const text of ["Delivered to you", evidence, answer]) {
    assert.ok(!unrelated.text.includes(text), "another customer sees delivery or feedback");
  }
  step("The operator records delivery, the customer gives feedback once, and only the right people can read it.");
}

/** Record whether the fictional bakery website has hosted records to collect. */
async function recordsHostedContent(office, { request }) {
  assert.match(request, /^[A-Z2-7]{26}$/);
  // The invoice order does not record a hosting entitlement. Add one in the disposable database.
  const project = sql(`\\connect portal
INSERT INTO portal_hosting_entitlements (request_id, client_id)
SELECT id, client_id FROM portal_requests WHERE id = '${request}'
RETURNING request_id;
`).toString().trim();
  assert.equal(project, request, "the fixture did not add hosting to this project");

  const records = `${portal}/operator/requests/${request}?lang=en`;
  assert.equal((await openAt(office, records, "#project-content-inventory")).status(), 200);
  const heading = office.getByRole("heading", { name: "Hosted records", exact: true });
  assert.equal(await heading.isVisible(), true, "the operator does not see Hosted records");
  const form = office.locator(`form[action$="/requests/${request}/content-inventory"]`);
  const choice = form.getByLabel("Do hosted records need to be collected?");
  assert.equal(await choice.inputValue(), "undecided", "the project already has a hosted records answer");
  await choice.selectOption({ label: "Records need to be collected" });
  await Promise.all([
    office.waitForEvent("load"),
    form.getByRole("button", { name: "Save answer", exact: true }).click(),
  ]);
  assert.equal((await office.reload()).status(), 200);
  assert.equal(await choice.inputValue(), "records", "the operator does not see the saved hosted records answer");
  step(
    "The operator opens Hosted records for the fictional website, saves that records need to be collected, and sees the answer again after reloading.",
  );
}

// The website a customer gets from us: the starter, with the packages it is built with.
const website = path.join(process.env.WEBSITE, "stacks/svelte-site");
const websiteImage = readFileSync(path.join(website, "Dockerfile"), "utf8").match(/^FROM (node:\S+@sha256:\S+) /m)[1];

/** Fetch the news with the website's own command, on the closed network, and build the website with it. */
function buildWebsite(address) {
  docker(
    "run",
    "--rm",
    "--network",
    run,
    "--read-only",
    "--cap-drop=ALL",
    `--user=${process.getuid()}:${process.getgid()}`,
    ...environment({ NODE_EXTRA_CA_CERTS: "/ca.crt" }),
    ...bind(path.join(work, "ca.crt"), "/ca.crt"),
    "--mount",
    `type=bind,source=${website},target=/website`,
    websiteImage,
    "node",
    "/website/src/lib/fetch-news.ts",
    address,
  );
  execFileSync("npm", ["run", "build"], { cwd: website, stdio: "pipe", timeout: 120000 });
}

/** A file of the built website, or undefined when it has none at that address. */
function websiteFile(address) {
  const file = path.join(website, "build", address);
  return existsSync(file) ? readFileSync(file) : undefined;
}

const websitePage = (address) => websiteFile(`${address}/index.html`)?.toString();

/** A large photo that was taken sideways and says where, as a phone makes one. */
async function photo(page) {
  const drawn = await page.evaluate(async () => {
    const canvas = Object.assign(document.createElement("canvas"), { width: 4032, height: 3024 });
    const paper = canvas.getContext("2d");
    const pixels = paper.createImageData(canvas.width, canvas.height);
    // Grain makes the file as heavy as a real photo.
    const shades = new Uint32Array(pixels.data.buffer);
    for (let at = 0; at < shades.length; at++) {
      shades[at] = 0xff000000 + 0x010101 * (80 + Math.floor(Math.random() * 96));
    }
    paper.putImageData(pixels, 0, 0);
    const file = await new Promise((resolve) => canvas.toBlob(resolve, "image/jpeg", 1));
    return new Promise((resolve) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result.split(",")[1]);
      reader.readAsDataURL(file);
    });
  });
  const jpeg = Buffer.from(drawn, "base64");
  // Exif: turn the picture a quarter, and it was taken at 55° 40' north.
  const where = Buffer.from(
    [
      "ffe10064457869660000" + "4d4d002a00000008",
      "0002" + "011200030000000100060000" + "882500040000000100000026" + "00000000",
      "0002" + "0001000200000002" + "4e000000" + "000200050000000300000044" + "00000000",
      "0000003700000001" + "0000002800000001" + "0000000000000001",
    ].join(""),
    "hex",
  );
  return Buffer.concat([jpeg.subarray(0, 2), where, jpeg.subarray(2)]);
}

/** How wide and high a JPEG is, from the header of its first frame. */
function sides(jpeg) {
  let at = 2;
  while (jpeg[at + 1] < 0xc0 || jpeg[at + 1] > 0xc2) at += 2 + jpeg.readUInt16BE(at + 2);
  return [jpeg.readUInt16BE(at + 7), jpeg.readUInt16BE(at + 5)];
}

/** The website material that a customer saves in the portal, from the order's email to the message to the operator. */
async function sendsMaterials({ page, request, email }, other) {
  const confirmation = await emailed(email, "Order confirmation");
  assert.ok(
    confirmation.Text.includes("Add your logo, text and photos on the order page."),
    "the order confirmation does not say where to add the material",
  );
  const materials = `${portal}/requests/${request}/materials`;
  assert.equal((await page.goto(`${portal}/requests/${request}?lang=en`)).status(), 200);
  await page.locator('.project-tabs [href="#hosted-website"]').click();
  await Promise.all([page.waitForEvent("load"), page.locator(`a[href*="/requests/${request}/materials"]`).click()]);

  const business = "We bake bread for our town.";
  await page.fill("#materials-business", business);
  await page.fill("#materials-services", "Rye bread, 35 kr.");
  await page.fill("#materials-contact", "Example Street 1, 8000 Example City");
  await press(page, "Save text");
  await page.getByText("Your text was saved.", { exact: true }).waitFor();

  // A logo with a see-through background has to stay see-through.
  const logo = await page.evaluate(() => {
    const canvas = Object.assign(document.createElement("canvas"), { width: 400, height: 100 });
    const paper = canvas.getContext("2d");
    paper.fillStyle = "#a33";
    paper.fillRect(100, 25, 200, 50);
    return canvas.toDataURL("image/png").split(",")[1];
  });
  await page
    .locator("#materials-logo-file")
    .setInputFiles({ name: "logo.png", mimeType: "image/png", buffer: Buffer.from(logo, "base64") });
  await press(page, "Save logo");
  await page.getByText("Your logo was saved.", { exact: true }).waitFor();
  const corner = await page.locator("img.materials-logo").evaluate(async (shown) => {
    await shown.decode();
    const canvas = Object.assign(document.createElement("canvas"), { width: 400, height: 100 });
    const paper = canvas.getContext("2d");
    paper.drawImage(shown, 0, 0);
    return [shown.naturalWidth, shown.naturalHeight, paper.getImageData(0, 0, 1, 1).data[3]];
  });
  assert.deepEqual(corner, [400, 100, 0], "the saved logo has another size, or is no longer see-through");

  const taken = await photo(page);
  const chosen = page.locator("#materials-photo-file");
  await chosen.setInputFiles({ name: "IMG_0002.jpg", mimeType: "image/jpeg", buffer: taken });
  await until("a photo that is small enough to send", () =>
    chosen.evaluate((field) => field.validity.valid && field.files[0].size < 4 * 1024 * 1024),
  );
  const form = page.locator("form", { has: chosen });
  await form.locator("input[name=description]").fill("The oven in the bakery");
  await press(page, "Save photo");
  await page.getByText("Your photo was saved.", { exact: true }).waitFor();
  const kept = new URL(await page.locator("img.materials-photo").getAttribute("src"), portal).href;

  const ways = new Map();
  for (const at of [`${materials}/logo`, kept]) {
    const { pathname } = new URL(at);
    ways.set(`GET ${pathname}`, { path: pathname, post: false });
  }
  await remember(page, request, ways);
  await Promise.all([
    page.waitForEvent("load"),
    page.getByRole("link", { name: "Remove the photo: The oven in the bakery", exact: true }).click(),
  ]);
  await remember(page, request, ways);
  for (const wanted of ["/materials", "/materials/logo", "/materials/photos", "/remove", "/materials/complete"]) {
    assert.ok(
      [...ways.keys()].some((name) => name.startsWith("POST ") && name.split("?")[0].endsWith(wanted)),
      `the check did not find ${wanted}`,
    );
  }
  await keptOut(other.page, request, ways);

  // The customer comes back later and finds everything as it was.
  const answer = await page.goto(kept);
  const picture = await answer.body();
  assert.deepEqual(sides(picture), [1800, 2400], "the photo is not the right way up, or has another size");
  assert.ok(!picture.includes("Exif"), "the photo still says where it was taken");
  assert.equal((await page.goto(`${materials}?lang=en`)).status(), 200);
  assert.equal(await page.locator("#materials-business").inputValue(), business, "the saved text is gone");
  assert.equal(await page.locator("img.materials-logo").count(), 1, "the saved logo is gone");
  assert.equal(await page.locator("img.materials-photo").count(), 1, "the saved photo is gone");
  await press(page, "That's everything");
  await page.locator("#materials-completion-status").waitFor();

  const operator = runtime["portal-settings"].match(/^PORTAL_OPERATOR_MAIL=(\S+)$/m)[1];
  const { Text: told } = await emailed(operator, "En kunde har bekræftet materialet");
  assert.ok(told.includes(request), "the email about the material does not lead to the project");
  assert.ok(!told.includes(business), "the email shows what the customer wrote");
  step(
    `The order confirmation says where to add material for the website. The customer saves text, a see-through logo and a sideways photo of ${taken.length} bytes, finds them again, and says that it is everything. The portal keeps an upright photo of ${picture.length} bytes without the place. The operator gets one email with nothing from the customer, and the other customer can't see or change anything.`,
  );
}

/** What the customer writes in the portal is on their website, and goes again, without anybody touching it. */
async function writesNews(office, { page, request }, other) {
  assert.equal((await openAt(office, `${portal}/operator/requests/${request}?lang=en`, "#project-news")).status(), 200);
  await selectedProjectTab(office, "#project-progress");
  await office.locator("#project-news-languages").selectOption("da,en");
  await press(office, "Open the news");
  const address = new URL(await office.locator("#project-news + p code").innerText(), portal).href;
  buildWebsite(address);
  assert.equal(websitePage("nyheder"), undefined, "a website without posts has a news page");

  const news = `${portal}/requests/${request}/news?lang=en`;
  assert.equal((await page.goto(news)).status(), 200);
  const taken = await photo(page);
  assert.ok(taken.length > 5_000_000, `the photo is only ${taken.length} bytes`);
  await page.fill("input[name=title-da]", "Nyt brød hver dag");
  await page.fill("textarea[name=text-da]", "Vi bager fra klokken 6.\n\nKom forbi.");
  await page.fill("input[name=title-en]", "New bread every day");
  await page.fill("textarea[name=text-en]", "We bake from 6 o'clock.\n\nCome by.");
  const chosen = page.locator("input[name=picture]");
  await chosen.setInputFiles({ name: "IMG_0001.jpg", mimeType: "image/jpeg", buffer: taken });
  const sent = await until("a smaller picture", () =>
    chosen.evaluate((field) => field.validity.valid && field.files[0].size < 2_000_000 && field.files[0].size),
  );
  await page.fill("input[name=words-da]", "Et brød på disken");
  await page.fill("input[name=words-en]", "A loaf on the counter");
  await press(page, "Save the post");
  assert.equal(await page.getByRole("heading", { name: "New bread every day", exact: true }).count(), 1);
  const ways = new Map();
  await remember(page, request, ways);
  assert.ok([...ways.keys()].some((name) => name.endsWith("/news/removal")), "the check did not find the removal");
  await keptOut(other.page, request, ways);

  const [post] = JSON.parse(await call("GET", address));
  const answer = await page.goto(`${address}/${post.picture}`);
  const picture = await answer.body();
  assert.deepEqual(sides(picture), [960, 1280], "the picture is not the right way up, or has another size");
  assert.ok(picture.length <= 200_000, `the picture is ${picture.length} bytes`);
  assert.ok(!picture.includes("Exif"), "the picture still says where it was taken");
  step(
    `The operator opens the news of a website. The customer writes a post in two languages with a sideways photo of ${taken.length} bytes. The browser sends ${sent}, and the portal keeps an upright picture of ${picture.length} without the place. The other customer can't open, change or remove the post.`,
  );

  buildWebsite(address);
  for (const [folder, title, text, words] of [
    ["nyheder", "Nyt brød hver dag", "Vi bager fra klokken 6.", "Et brød på disken"],
    ["en/news", "New bread every day", "Come by.", "A loaf on the counter"],
  ]) {
    assert.ok(websitePage(folder)?.includes(title), `the website doesn't list the post in ${folder}`);
    const own = websitePage(`${folder}/${post.id}`);
    assert.ok(own?.includes(title) && own.includes(text), `the website doesn't show the post in ${folder}`);
    assert.ok(
      own.includes(`src="/nyheder/${post.picture}"`) && own.includes(`alt="${words}"`),
      `the website doesn't show the picture and its words in ${folder}`,
    );
  }
  assert.deepEqual(websiteFile(`nyheder/${post.picture}`), picture, "the website has another picture than the portal");
  await page.goto(news);
  await unfold(page);
  await press(page, "Remove the post");
  buildWebsite(address);
  assert.equal(websitePage("nyheder"), undefined, "the website still has news");
  assert.equal(websitePage(`nyheder/${post.id}`), undefined, "the website still shows the removed post");
  assert.equal(websiteFile(`nyheder/${post.picture}`), undefined, "the website still has the removed picture");
  step(
    "The website fetches the post with its own command and shows it in both languages, with its picture. When the customer removes it, both are gone from the website too.",
  );
}

/** The hours that the customer keeps in the portal are on the website's contact page, and in what search engines read. */
async function keepsHours(office, { page, request }, other) {
  assert.equal((await openAt(office, `${portal}/operator/requests/${request}?lang=en`, "#project-news")).status(), 200);
  await unfold(office);
  const address = new URL(await office.locator("#project-news + p code").innerText(), portal).href;
  const saved = () => call("GET", `${address}/hours`);
  assert.equal((await page.goto(`${portal}/requests/${request}?lang=en`)).status(), 200);
  await page.locator('.project-tabs [href="#hosted-website"]').click();
  await Promise.all([
    page.waitForEvent("load"),
    page.locator(`a[href*="/requests/${request}/hours"]`).first().click(),
  ]);

  const usual = { start: "09:00", end: "17:30" };
  for (const day of [0, 1, 2, 3, 4]) {
    await page.fill(`input[name=start-${day}-0]`, usual.start);
    await page.fill(`input[name=end-${day}-0]`, day === 4 ? "08:00" : usual.end);
  }
  await press(page, "Save opening hours");
  assert.match(await page.getByRole("alert").innerText(), /closing time must be after the opening time/);
  assert.deepEqual((await saved()).week, [], "hours that can't be right were saved");
  await page.fill("input[name=end-4-0]", "12:00");
  await page.fill("input[name=start-4-1]", "13:00");
  await page.fill("input[name=end-4-1]", "24:00");
  await press(page, "Save opening hours");

  // Far enough ahead to still be to come when the website is built.
  const date = new Date(Date.now() + 30 * 24 * 60 * 60 * 1000).toISOString().slice(0, 10);
  await page.fill("input[name=date]", date);
  await page.fill("input[name=reason-da]", "Vi holder ferie");
  await page.fill("input[name=reason-en]", "We are on holiday");
  await press(page, "Add the day");
  const friday = [
    { start: "09:00", end: "12:00" },
    { start: "13:00", end: "24:00" },
  ];
  assert.deepEqual(await saved(), {
    week: [[usual], [usual], [usual], [usual], friday, [], []],
    days: [{ date, periods: [], texts: { da: "Vi holder ferie", en: "We are on holiday" } }],
  });
  const ways = new Map();
  await remember(page, request, ways);
  for (const wanted of ["/hours", "/hours/days", "/hours/days/removal"]) {
    assert.ok(
      [...ways.keys()].some((name) => name.startsWith("POST ") && name.endsWith(wanted)),
      `the check did not find ${wanted}`,
    );
  }
  await keptOut(other.page, request, ways);

  buildWebsite(address);
  for (const [folder, open, closed, reason] of [
    ["kontakt", "Åbningstider", "Lukket", "Vi holder ferie"],
    ["en/contact", "Opening hours", "Closed", "We are on holiday"],
  ]) {
    const contact = websitePage(folder) ?? "";
    for (const words of [open, "09:00–17:30", "09:00–12:00, 13:00–24:00", closed, reason]) {
      assert.ok(contact.includes(words), `the website doesn't show "${words}" in ${folder}`);
    }
    const told = [...contact.matchAll(/<script type="application\/ld\+json">(.*?)<\/script>/gs)]
      .map(([, words]) => JSON.parse(words))
      .find((words) => "openingHoursSpecification" in words);
    assert.ok(told, `search engines get no opening hours from ${folder}`);
    const { openingHoursSpecification: week, specialOpeningHoursSpecification: special } = told;
    assert.equal(week.length, 6, "search engines get another week than the customer saved");
    assert.deepEqual(special, [
      { "@type": "OpeningHoursSpecification", opens: "00:00", closes: "00:00", validFrom: date, validThrough: date },
    ]);
  }
  await page.goto(`${portal}/requests/${request}/hours?lang=en`);
  await press(page, `Remove ${date}`);
  assert.deepEqual((await saved()).days, [], "the removed day is still at the website's address");
  step(
    "The customer saves the week's opening hours and a day that is closed. Hours that can't be right are refused with the reason. The website shows them in both languages and tells search engines the same. The other customer can't see or change them.",
  );
}

/** An accepted offer can still be cancelled until the customer orders it. */
async function cancelsRequest({ page, request }) {
  const requestPath = `/requests/${request}?lang=en`;
  const row = `a.request-history-row[href$="${requestPath}"]`;
  assert.equal((await page.goto(`${portal}/requests?lang=en`)).status(), 200);
  await page.locator(row).click();
  await page.getByRole("link", { name: "Cancel this request", exact: true }).click();
  const warning = page.locator("#cancellation-notice");
  assert.match(await warning.innerText(), /Your acceptance of the quote \(version 2\) lapses/);
  assert.match(await warning.innerText(), /nothing to pay and nothing to get back/);
  assert.equal(await page.locator("#confirm-cancellation").isChecked(), false);
  assert.equal(await page.getByRole("button", { name: "Cancel the request", exact: true }).isDisabled(), true);

  await page.getByRole("link", { name: "Keep the request", exact: true }).click();
  assert.equal((await page.goto(`${portal}/requests?lang=en`)).status(), 200);
  assert.equal(await page.locator(row).isVisible(), true, "reading the warning cancelled the request");
  await page.locator(row).click();
  await page.getByRole("link", { name: "Cancel this request", exact: true }).click();
  await page.locator("#confirm-cancellation").check();
  await press(page, "Cancel the request");
  assert.match(await page.locator("main").innerText(), /Request cancelled/);

  assert.equal((await page.goto(`${portal}/requests?lang=en`)).status(), 200);
  const archive = page.locator("details.cancelled-requests");
  assert.equal(await page.locator(row).count(), 1, "the cancelled request also appears in the active list");
  await archive.locator("summary").click();
  await archive.locator(row).click();
  assert.match(await page.locator("main").innerText(), /You owe nothing for it/);
  step(
    "The customer confirms cancellation of an unordered request. It leaves the active list and stays in cancelled requests.",
  );
}

/** The operator corrects and closes a request, takes that back, and deletes it for good. An accepted offer is kept. */
async function tidiesUp(office, { page, request: agreed, name }) {
  const title = "A second website";
  const request = await sendRequest(page, "en", title, "Only an idea so far.", name, 1);
  const project = `${portal}/operator/requests/${request}?lang=en`;
  const listed = async (state) => {
    assert.equal((await office.goto(`${portal}/operator/requests?lang=en${state}`)).status(), 200);
    return (await office.locator(`a[href*="/operator/requests/${request}"]`).count()) > 0;
  };
  const rename = async (name) => {
    await office.goto(project);
    await office.getByRole("link", { name: "Edit project", exact: true }).click();
    await office.fill("#edit-title", name);
    await press(office, "Save changes");
    assert.ok((await ownView(page, request)).includes(name), "the customer does not see the corrected title");
  };
  for (const [screen, name] of [[phone, `${title} (corrected)`], [computer, title]]) {
    await office.setViewportSize(screen.viewport);
    for (const [address, controls] of [
      ["/operator/requests?lang=en", ["New project"]],
      [`/operator/requests/${request}?lang=en`, ["Edit project", "Close project"]],
      ["/operator/customers?lang=en", ["New customer"]],
      [`/operator/customers?lang=en&workspace=${workspaceOf(request)}`, ["Edit customer", "Close workspace"]],
    ]) {
      await office.goto(`${portal}${address}`);
      await fits(office, address);
      for (const control of controls) {
        const found = office.locator("main").locator("a, button, summary").filter({ hasText: control }).first();
        assert.ok(await found.isVisible(), `"${control}" is missing on ${address}`);
      }
    }
    await rename(name);
  }

  await office.goto(project);
  await press(office, "Close project");
  assert.equal(new URL(office.url()).pathname, new URL(project).pathname, "closing led away from the project");
  assert.equal(await office.getByRole("status").getByText("Project closed.").isVisible(), true);
  assert.equal(await listed(""), false, "the closed project is still in the active list");
  assert.equal(await listed("&state=closed"), true, "the closed project is not under Closed");
  assert.ok((await ownView(page, request)).includes(title), "closing took the project away from the customer");
  assert.equal(await page.getByText("This project is closed.", { exact: true }).count(), 1);
  await office.goto(project);
  await press(office, "Reopen project");
  assert.equal(await listed(""), true, "the reopened project is not back in the active list");
  step("On a phone and a computer, the operator finds where to create, edit and close projects and customers.");
  step("The operator corrects a title, closes the project and reopens it. The customer keeps seeing their project.");

  // Nobody paid for this one. An accepted offer alone keeps nothing.
  await office.goto(`${portal}/operator/requests/${agreed}?lang=en`);
  assert.equal(await office.getByRole("link", { name: "Delete project", exact: true }).isVisible(), true);
  await office.goto(project);
  await press(office, "Close project");
  const review = office.getByRole("dialog");
  const remove = review.getByRole("button", { name: "Delete project", exact: true });
  for (const screen of [phone, computer]) {
    await office.setViewportSize(screen.viewport);
    await listed("&state=closed");
    const list = office.url();
    const ask = office.getByRole("link", { name: `Delete ${title}`, exact: true });
    await ask.click();
    await review.waitFor();
    await fits(office, "the question before a deletion");
    assert.ok((await review.innerText()).includes(title), "the question does not name the project");
    assert.match(await review.innerText(), /This cannot be undone/);
    assert.equal(await remove.isDisabled(), true, "a deletion does not wait for the name");
    await review.getByRole("textbox").fill(title.slice(1));
    assert.equal(await remove.isDisabled(), true, "a different name allows the deletion");
    await review.getByRole("link", { name: "Cancel", exact: true }).click();
    await review.waitFor({ state: "hidden" });
    // The browser reports the closed dialog before the address follows.
    await office.waitForURL((url) => url.href === list);
    assert.equal(await ask.evaluate((link) => link === document.activeElement), true, "cancelling lost the place in the list");
  }
  await office.goto(project);
  await office.getByRole("link", { name: "Delete project", exact: true }).click();
  await review.getByRole("textbox").fill(title);
  await remove.click();
  await office.waitForURL((url) => url.searchParams.get("done") === "deleted");
  assert.equal(await office.getByRole("status").getByText("Project deleted.").isVisible(), true);
  assert.equal((await office.goto(project)).status(), 404, "the operator can still open the deleted project");
  assert.equal(await listed("&state=closed"), false, "the deleted project is still under Closed");
  assert.equal((await page.goto(`${portal}/requests/${request}?lang=en`)).status(), 404);
  assert.equal((await page.goto(`${portal}/requests?lang=en`)).status(), 200);
  assert.ok(!(await page.locator("main").innerText()).includes(title), "the customer still sees the deleted project");
  step(
    "The operator deletes a closed project for good after typing its name in a dialog, on a phone and a computer. It's gone for the operator and the customer.",
  );
}

/** Give this fictional order a billing period that has already started in the disposable database. */
function startsBilling(request) {
  assert.match(request, /^[A-Z2-7]{26}$/);
  const order = sql(`\\connect portal
UPDATE portal_orders
   SET monthly_from = date_trunc('month', CURRENT_TIMESTAMP AT TIME ZONE 'Europe/Copenhagen') - interval '1 month'
 WHERE request_id = '${request}' AND collection = 'invoice' AND monthly_minor > 0
 RETURNING id;
`).toString().trim();
  assert.match(order, /^\S{10,}$/, "the fixture did not find one monthly invoice order");
  return order;
}

/** An invoice customer orders a Pace, changes it and ends it, and sees the new monthly total each time. */
async function managesPace({ page, request, email, offer }, order) {
  const url = `${portal}/requests/${request}?lang=en`;
  const review = page.locator("#pace-review");
  const plans = page.locator("#pace-plan");
  assert.equal((await page.goto(url)).status(), 200);
  assert.equal(await plans.count(), 1, "the customer cannot order Pace after delivery");

  /** Agree to the choice on the page. Its total has to be right before the customer agrees, and after. */
  const agree = async (total, button) => {
    const form = review.locator("form[data-consent]");
    const prices = (await review.locator(".pace-plan-prices").innerText()).replaceAll(",", "");
    assert.match(prices, new RegExp(`New monthly total incl\\. VAT\\s+${total} DKK\\b`));
    const month = await review.locator(".pace-plan-prices time").innerText();
    assert.match(month, /^\w+ \d{4}$/, "the page does not name the first month at the new price");
    const send = form.getByRole("button", { name: button, exact: true });
    for (const box of await form.getByRole("checkbox").all()) {
      assert.equal(await send.isDisabled(), true, "the customer can order Pace before every box is ticked");
      await box.check();
    }
    await press(page, button);
    return month;
  };
  const orders = async (plan, price) => {
    assert.equal((await page.goto(url)).status(), 200);
    await page.locator('.project-tabs [href="#pace-review"]').click();
    await plans.selectOption(`pace-${plan.toLowerCase()}`);
    await press(page, "Review monthly price");
    const total = offer.monthly + price;
    const month = await agree(total, "Order with obligation to pay");
    const agreed = (await review.innerText()).replaceAll(",", "");
    assert.ok(agreed.includes(`${plan} Pace starts in ${month} at ${price} DKK a month including VAT.`), agreed);
    assert.equal(await plans.count(), 0, "the customer can order a second Pace before the first one starts");
    return { total, month };
  };

  const slow = await orders("Slow", 500);
  // A plan can only be changed once it runs, so the first one starts this month instead of the next.
  const started = sql(`\\connect portal
UPDATE portal_pace_agreements
   SET effective_month = date_trunc('month', CURRENT_TIMESTAMP AT TIME ZONE 'Europe/Copenhagen')
 WHERE order_id = '${order}' AND addon_id = 'pace-slow'
 RETURNING id;
`).toString().trim();
  assert.match(started, /^\S{10,}$/, "the fixture did not find one Pace agreement");
  const medium = await orders("Medium", 1500);

  await page.locator('.project-tabs [href="#project"]').click();
  await page.locator('.project-endings [href="#billing-end"]').click();
  await page.getByRole("link", { name: "Review ending Pace", exact: true }).click();
  await review.locator(".pace-plan-prices").waitFor();
  const end = await agree(offer.monthly, "End Pace");
  const ended = `Pace ends from ${end}. Your monthly total from then is ${offer.monthly} DKK including VAT.`;
  assert.ok((await review.innerText()).includes(ended), "the page does not show that Pace ends");

  for (const [plan, { total, month }] of Object.entries({ Slow: slow, Medium: medium })) {
    const mail = await emailed(email, "Pace change confirmation", `${plan} Pace costs`);
    const text = mail.Text.replace(/(\d),(?=\d{3}\b)/g, "$1");
    assert.ok(text.includes(`the monthly total is ${total} DKK including VAT.`), "the email shows another total");
    assert.ok(text.includes(`The agreement begins in ${month}.`), "the email shows another first month");
  }
  const goodbye = await emailed(email, "Pace cancellation confirmation");
  assert.ok(goodbye.Text.includes(`Pace ends from ${end}.`), "the email shows another last month of Pace");
  assert.ok(goodbye.Text.includes(`from then is ${offer.monthly} DKK`), "the email shows another total");
  step(
    "After delivery, the customer orders a Pace by invoice, changes it and ends it. The page shows the new monthly total before each choice, and the emails repeat it.",
  );
}

/** A customer asks for new features on a project we host. The operator reads the first one and closes it. */
async function asksForFeatures(office, { page, request, title }, other) {
  const project = `${portal}/requests/${request}?lang=`;
  const words = {
    da: { add: "Bed om en ændring", send: "Send forespørgsel", queue: "Se projektets Pace-kø" },
    en: { add: "Ask for a change", send: "Send request", queue: "View this project’s Pace queue" },
  };
  const send = async (lang, name) => {
    await page.fill("#request-title", name);
    await page.fill("#request-brief", "Show the opening hours on the front page.");
    await press(page, words[lang].send);
  };
  const sent = () => {
    const id = new URL(page.url()).pathname.match(/\/requests\/([A-Z2-7]{26})$/)?.[1];
    assert.ok(id, `sending a request led to ${page.url()}`);
    return id;
  };
  const ask = async (lang, name) => {
    assert.equal((await page.goto(project + lang)).status(), 200);
    await page.locator('.project-tabs [href="#pace-queue"]').click();
    const add = page.getByRole("link", { name: words[lang].add, exact: true });
    await Promise.all([page.waitForEvent("load"), add.click()]);
    const chosen = await page.locator("#request-project").evaluate((field) => field.selectedOptions[0].textContent);
    assert.equal(chosen.trim(), title, "the form does not choose the project the customer came from");
    assert.equal(await page.locator("#request-product").inputValue(), "website");
    await send(lang, name);
  };
  const open = async () => {
    assert.equal((await page.goto(`${project}en`)).status(), 200);
    await page.locator('.project-tabs [href="#pace-queue"]').click();
    return page.locator("#pace-queue .request-history-row").count();
  };

  const features = [];
  for (const lang of ["da", "en"]) {
    await ask(lang, `Feature ${features.length + 1}`);
    features.push(sent());
    await unfold(page);
    const receipt = await page.locator("main").innerText();
    assert.ok(receipt.includes(title), "the receipt does not name the project");
    assert.equal(await page.getByRole("link", { name: words[lang].queue, exact: true }).count(), 1);
  }
  const [first] = features;
  const ways = new Map();
  for (const path of ["", "/edit", "/cancellation"]) {
    await page.goto(`${portal}/requests/${first}${path}?lang=en`);
    await remember(page, first, ways);
  }
  assert.ok(ways.size > 2, "the check did not find what the customer can do with a feature");
  await keptOut(other.page, first, ways);
  const link = { path: `/requests/new?lang=en&project=${request}`, post: false };
  await keptOut(other.page, request, new Map([["a link to the project", link]]));
  step(
    "The customer asks for a feature on the hosted project in Danish and one in English. Each receipt names the project. The other customer can't open the request or use the link to the project.",
  );

  while (features.length < 10) {
    await ask("en", `Feature ${features.length + 1}`);
    features.push(sent());
  }
  assert.equal(new Set(features).size, 10);
  await ask("en", "One too many");
  assert.match(await page.locator("main").innerText(), /You can have 10 open feature requests at a time\./);
  assert.equal(await open(), 10, "the project does not show the ten open features");

  assert.equal((await office.goto(`${portal}/operator/requests/${first}?lang=en`)).status(), 200);
  await unfold(office);
  const read = await office.locator("main").innerText();
  for (const part of [`Feature request for ${title}`, "Pace payment unconfirmed", "Show the opening hours"]) {
    assert.ok(read.includes(part), `the operator does not see "${part}"`);
  }
  assert.equal(await office.locator("form.offer-editor").count(), 0, "the operator can write an offer for a feature");
  await office.getByRole("link", { name: "End or cancel", exact: true }).click();
  await office.getByRole("link", { name: "Close request", exact: true }).click();
  assert.match(await office.locator("main").innerText(), /The customer gets no email/);
  const close = office.locator('form[action$="/finished"] [name="confirmation"]');
  assert.equal(await close.isChecked(), false);
  await close.check();
  await press(office, "Close request");
  assert.equal(await open(), 9, "the closed feature is still open");
  await page.goto(`${portal}/requests/${first}?lang=en`);
  assert.equal(await page.locator(".request-receipt dt", { hasText: /^Closed$/ }).count(), 1);
  await ask("en", "In the free place");
  sent();
  assert.equal(await open(), 10);
  step(
    "Ten features can be open at a time. The operator sees which project one is for and that its Pace isn't paid yet, and closes it. The customer sees that, and the place is free again.",
  );

  assert.equal((await page.goto(`${portal}/requests/new?lang=en`)).status(), 200);
  assert.equal(await page.locator("#request-project").inputValue(), "", "a new request starts on an old project");
  await page.selectOption("#request-product", "website");
  await send("en", "A second website");
  sent();
  assert.match(await page.locator("main").innerText(), /Scope and price must be agreed before paid work can begin\./);
  assert.equal(await open(), 10, "a new project counts as a feature");
  step("A request for a new project still asks for an offer.");
}

/** An invoice customer sees the same last billed month before and after ending hosting. */
async function endsHosting({ page, request, email }, order) {
  const url = `${portal}/requests/${request}?lang=en`;
  assert.equal((await page.goto(url)).status(), 200);
  await page.locator('.project-endings [href="#billing-end"]').click();
  await page.getByRole("link", { name: "Review ending hosting" }).click();
  const review = page.locator("#billing-end-confirmation");
  assert.match(await review.innerText(), /Your monthly services are ending/);
  const month = (await review.innerText()).match(/Hosting and monthly add-ons run through (\d{4}-\d{2})\./)?.[1];
  assert.ok(month, "the warning does not name the last billed month");
  const confirmation = review.getByRole("checkbox", {
    name: "I agree to end hosting and monthly billing as shown above.",
  });
  const lastDay = new Date(Date.parse(`${month}-01T00:00:00Z`));
  lastDay.setUTCMonth(lastDay.getUTCMonth() + 1, 0);
  const endLabel = "End hosting on " + lastDay.toLocaleDateString("en-GB", { dateStyle: "long", timeZone: "UTC" });
  const end = review.getByRole("button", { name: endLabel, exact: true });
  assert.equal(await confirmation.isChecked(), false);
  assert.equal(await end.isDisabled(), true, "the customer can end hosting without agreeing to the warning");
  await confirmation.check();
  await press(page, endLabel);
  await page.locator('.project-tabs [href="#order-payment"]').click();
  assert.match(await page.locator(".recorded-order").innerText(), /Monthly billing ends/);
  assert.equal(await page.locator(".recorded-order").getByText(`after ${month}`, { exact: true }).count(), 1);
  assert.equal(await page.locator('#billing-end a[href*="end=hosting"]').count(), 0, "hosting can still be ended again");

  const ending = await emailed(email, "Your monthly services are ending");
  const monthInMail = new Intl.DateTimeFormat("en-GB", {
    month: "long",
    year: "numeric",
    timeZone: "UTC",
  }).format(new Date(`${month}-01T00:00:00Z`));
  assert.ok(ending.Text.includes(`You have ended hosting on order ${order}.`), "the email does not name the order");
  assert.ok(ending.Text.includes(`The last month you pay for is ${monthInMail}.`), "the email shows another last month");
  step("The customer agrees to end hosting. The warning, receipt and email agree on the last billed month.");
}

async function strangers(browser, office, restart) {
  const visitor = await visit(browser);
  const nowhere = (await visitor.goto(`${portal}/no-such-page`)).status();
  assert.equal(nowhere, 404);
  assert.equal((await visitor.goto(`${portal}/sign-up`)).status(), 404, "sign-up is open before it is switched on");
  await restart(true);
  assert.equal((await visitor.goto(`${portal}/sign-up`)).status(), 200);

  const sara = {
    email: "sara.stranger@example.com",
    name: "Sara Stranger",
    password: secret(),
    lang: "en",
    screen: computer,
    looksAround: true,
    title: "Sara's bakery website",
    brief: "A website for the bakery.",
    offer: { scope: "Four bakery pages.", deliverables: "The bakery's menu.", oneTime: 21345, monthly: 567 },
  };
  const dan = {
    email: "dan.dansker@example.com",
    name: "Dan Dansker",
    password: secret(),
    lang: "da",
    screen: phone,
    title: "Dans nye cykelværksted",
    brief: "En hjemmeside til værkstedet.",
    offer: { scope: "Three workshop pages.", deliverables: "The workshop's prices.", oneTime: 19876, monthly: 456 },
  };
  sara.page = await signsUp(browser, sara);
  step(
    "Sign-up is switched on. A stranger asks for an account, confirms the address, chooses a password, adds a second factor and reaches an empty workspace.",
  );
  dan.page = await signsUp(browser, dan);
  step(
    "A second stranger does the same in Danish on a phone. The sign-up pages fit a phone and a computer in both languages.",
  );

  const answers = [];
  for (const email of [sara.email, "somebody.new@example.com"]) {
    const page = await visit(browser);
    answers.push(await askForAccount(page, { ...sara, email }));
    await page.context().close();
  }
  assert.equal(answers[0], answers[1], "the page tells who already has an account");
  const known = await emailed(sara.email, "Your account at Devantler Tech");
  assert.ok(known.Text.includes(`${portal}/sign-in?lang=en`), "the email does not lead to the sign-in");
  step(
    "Asking again with an address that has an account gives the same page as a new one. The email leads to the sign-in.",
  );

  for (const person of [sara, dan]) {
    person.request = await sendRequest(person.page, person.lang, person.title, person.brief, person.name);
    await shareOffer(office, person.request, 1, person.offer);
    person.ways = new Map();
    const own = `${portal}/requests/${person.request}`;
    for (const page of ["", "/edit", "/cancellation", "/agreement", "/invoices/acceptance"]) {
      const at = new URL(own + page).pathname;
      person.ways.set(`GET ${at}`, { path: at, post: false });
    }
    for (const page of ["/edit", "/cancellation", ""]) {
      await person.page.goto(`${own}${page}?lang=en`);
      await remember(person.page, person.request, person.ways);
    }
    await press(person.page, "Review before accepting");
    await remember(person.page, person.request, person.ways);
    assert.ok(
      [...person.ways.keys()].some((name) => name.endsWith("/proposal-acceptance")),
      "the check did not find the form that accepts an offer",
    );
  }
  const pairs = [
    [sara, dan],
    [dan, sara],
  ];
  for (const [owner, other] of pairs) {
    const before = await ownView(owner.page, owner.request);
    assert.ok(before.includes(owner.offer.scope), "the owner does not see their own offer");
    await keptOut(other.page, owner.request, owner.ways);
    const workspace = workspaceOf(owner.request);
    assert.notEqual(workspace, workspaceOf(other.request), "both customers share one workspace");
    const open = (id) => ({ path: "/workspaces/open?lang=en", fields: [["workspace", id]], post: true });
    const theirs = await answerTo(other.page, open(workspace));
    assert.equal(theirs.status, 403, "a customer opened somebody else's workspace");
    assert.deepEqual(theirs, await answerTo(other.page, open(`ws-${"a".repeat(26)}`)));
    for (const page of ["/", "/requests", "/contact"]) {
      const { text } = await answerTo(other.page, { path: `${page}?lang=en` });
      for (const part of [owner.title, owner.name, owner.email, owner.request]) {
        assert.ok(!text.includes(part), `${page} shows another customer's ${part}`);
      }
    }
    assert.equal(await ownView(owner.page, owner.request), before, "another customer changed the request");
  }
  step(
    "Each customer sends a request and gets an offer. Neither can open, change, accept or decline the other's, and a guess gets the same answer.",
  );

  await acceptOffer(sara.page, sara.request);
  await declinesOffer(office, dan);
  await orderByInvoice(sara.page, sara, sara.request, () => remember(sara.page, sara.request, sara.ways));
  await sara.page.goto(`${portal}/requests/${sara.request}?lang=en`);
  await remember(sara.page, sara.request, sara.ways);
  for (const wanted of ["/orders", "/agreement"]) {
    assert.ok(
      [...sara.ways.keys()].some((name) => name.includes(wanted)),
      `the check did not find ${wanted} on the order`,
    );
  }
  await sara.page.locator('.project-tabs [href="#order-payment"]').click();
  const ordered = await sara.page.locator(".recorded-order code").first().innerText();
  await keptOut(dan.page, sara.request, sara.ways);
  await sara.page.goto(`${portal}/requests/${sara.request}?lang=en`);
  await sara.page.locator('.project-tabs [href="#order-payment"]').click();
  assert.equal(await sara.page.locator(".recorded-order code").first().innerText(), ordered);
  step(
    "Both accept their offers, and the first one orders by invoice. The other customer can't open or change the order or download its confirmation.",
  );

  await sendsMaterials(sara, dan);
  await deliversProject(office, sara, dan);
  await recordsHostedContent(office, sara);
  await writesNews(office, sara, dan);
  await keepsHours(office, sara, dan);

  await restart(false);
  assert.equal((await openAfterPortalRestart(visitor, `${portal}/sign-up`)).status(), 404, "sign-up is still open");
  for (const person of [sara, dan]) {
    const answer = await openAfterPortalRestart(person.page, `${portal}/requests/${person.request}?lang=${person.lang}`);
    assert.equal(answer.status(), 200, "switching sign-up off signed a customer out");
    assert.ok((await person.page.locator("main").innerText()).includes(person.title));
  }
  step(
    "The one setting is switched off again. Sign-up is gone, and both customers are still signed in to their own requests.",
  );

  await cancelsRequest(dan);
  await tidiesUp(office, dan);
  const order = startsBilling(sara.request);
  await managesPace(sara, order);
  await asksForFeatures(office, sara, dan);
  await endsHosting(sara, order);
}

async function main() {
  const passwords = await startServices();
  const portalSecret = secret();
  const audit = checkoutOnly ? undefined : auditSystem();
  const setup = await provision(await startZitadel(passwords.zitadel, audit?.users));
  await startDex(setup.client, passwords.dex, portalSecret);
  migratePortal(passwords);
  const restart = (signUp, requestsEnabled = true) => startPortal(setup, passwords, portalSecret, signUp, requestsEnabled);
  await restart(false);
  // Every name leads to the front door, so the browser cannot reach production either.
  const browser = await chromium.launch({
    channel: "chrome",
    args: [`--host-resolver-rules=MAP *.devantler.tech 127.0.0.1:${port}, MAP * ~NOTFOUND, EXCLUDE 127.0.0.1`],
  });
  cleanup.unshift(() => browser.close());
  const checkout = await customerCheckout(browser, setup.operator, restart);
  if (!checkoutOnly) {
    const closed = await closedAccount(browser, setup, checkout);
    await checkSignInAudit(browser, setup, audit.api, closed);
    await strangers(browser, closed.office, restart);
  }
}

const run = `signed-in-portal-${randomUUID().slice(0, 8)}`;
const work = mkdtempSync(path.join(tmpdir(), "signed-in-portal-"));
const cleanup = [() => rmSync(work, { recursive: true, force: true })];
let failure;
try {
  await main();
} catch (error) {
  failure = error;
  console.error(error);
  for (const [name, id] of Object.entries(containers)) {
    try {
      console.error(
        `--- ${name}\n${execFileSync("sh", ["-c", `docker logs --tail 25 ${id} 2>&1`], { encoding: "utf8" })}`,
      );
    } catch {
      /* the container never started */
    }
  }
  if (lastPage && !lastPage.isClosed()) {
    console.error(`--- page ${lastPage.url()}\n${(await lastPage.content().catch(() => "")).slice(0, 6000)}`);
  }
}
for (const undo of cleanup) {
  try {
    await undo();
  } catch (error) {
    console.error(`cleanup: ${error.message}`);
    failure ??= error;
  }
}
const summary = [
  `## Signed-in portal: ${failure ? "failed" : "passed"}`,
  "",
  ...passed.map((text) => `- ✅ ${text}`),
  // The reason stays in the job log: an error can quote what a service answered.
  ...(failure ? ["- ❌ The next step failed. The job log says why."] : []),
  "",
  ...(contactAdded ? ["Production has contact confirmation switched off. This check switched it on.", ""] : []),
  ...(newsAdded ? ["Production has news on a customer's website switched off. This check switched it on.", ""] : []),
  ...(hoursAdded ? ["Production has opening hours switched off. This check switched them on.", ""] : []),
  ...(materialsAdded
    ? ["Production has saving material for a website switched off. This check switched it on.", ""]
    : []),
  ...(signUpClosed ? ["Production has sign-up switched off. This check switched it on, and off again.", ""] : []),
  `The sign-in proof lasted ${proof} seconds here, and lasts five minutes in production.`,
  "",
  `Portal ${portalLabel}, sign-in service ${zitadel.image.tag.split("@")[0]},`,
  `broker ${dex.image.tag.split("@")[0]}, PostgreSQL ${database}.`,
];
if (process.env.GITHUB_STEP_SUMMARY) appendFileSync(process.env.GITHUB_STEP_SUMMARY, `${summary.join("\n")}\n`);
console.log(summary.join("\n"));
process.exitCode = failure ? 1 : 0;
