import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';

const nodeVersion = readFileSync('.node-version', 'utf8').trim();

test('actual default packager pins safe presentation inputs rather than inheriting dotenv values', () => {
  const root = mkdtempSync(path.join(tmpdir(), 'package-profile-'));
  try {
    mkdirSync(path.join(root, 'scripts')); mkdirSync(path.join(root, 'bin'));
    cpSync('scripts/package-runtime.sh', path.join(root, 'scripts/package-runtime.sh'));
    cpSync('.node-version', path.join(root, '.node-version'));
    writeFileSync(path.join(root, 'bin/git'), '#!/bin/sh\nprintf "%s\\n" aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n', { mode: 0o700 });
    const nodeStub = path.join(root, 'bin/node');
    const stubNodeVersion = (version) => writeFileSync(nodeStub, '#!/bin/sh\nprintf "v%s\\n" ' + version + '\n', { mode: 0o700 });
    stubNodeVersion(nodeVersion);
    writeFileSync(path.join(root, 'bin/go'), '#!/bin/sh\nprintf "go version go1.27.5 linux/amd64\\n"\n', { mode: 0o700 });
    writeFileSync(path.join(root, 'bin/npm'), `#!/bin/bash
if [[ "$1" == --version ]]; then printf '11.19.1\\n'; exit 0; fi
"${process.execPath}" -e 'require("node:fs").writeFileSync(process.env.CAPTURE, JSON.stringify({profile:process.env.PUBLIC_CONTENT_PROFILE,company:process.env.FEATURE_COMPANY_IDENTITY,address:process.env.COMPANY_POSTAL_ADDRESS,preview:process.env.FEATURE_PREVIEW_BANNER,offer:process.env.FEATURE_OFFER_COPY,caseStudy:process.env.FEATURE_COACHING_CASE_STUDY,priceClarity:process.env.FEATURE_PROJECT_PRICE_CLARITY,projectInquiry:process.env.FEATURE_PROJECT_INQUIRY,statistics:process.env.FEATURE_VISITOR_STATISTICS,statisticsQuestion:process.env.FEATURE_STATISTICS_QUESTION,bookkeeperCase:process.env.FEATURE_BOOKKEEPER_CASE_STUDY,integrationOffer:process.env.FEATURE_INTEGRATION_OFFER_PAGE,webAppOffer:process.env.FEATURE_WEB_APP_OFFER_PAGE,websiteOffer:process.env.FEATURE_WEBSITE_OFFER_PAGE,indexNow:process.env.FEATURE_INDEXNOW,workshopCase:process.env.FEATURE_WORKSHOP_CASE_STUDY,sponsorship:process.env.FEATURE_COMPANY_SPONSORSHIP,agentPluginsSetup:process.env.FEATURE_AGENT_PLUGINS_SETUP,signUp:process.env.FEATURE_PORTAL_SIGN_UP,hostingOffer:process.env.FEATURE_HOSTING_OFFER_PAGE,integrationExample:process.env.FEATURE_INTEGRATION_EXAMPLE}))'
exit 42
`, { mode: 0o700 });
    const capture = path.join(root, 'captured.json');
    const boundaryEnv = { ...process.env, PATH: `${root}/bin:${process.env.PATH}`, CAPTURE: capture,
      FEATURE_COACHING_CASE_STUDY: 'true', FEATURE_PROJECT_PRICE_CLARITY: 'true', FEATURE_VISITOR_STATISTICS: 'true', FEATURE_STATISTICS_QUESTION: 'true', FEATURE_BOOKKEEPER_CASE_STUDY: 'true', FEATURE_INTEGRATION_OFFER_PAGE: 'true', FEATURE_WEB_APP_OFFER_PAGE: 'true', FEATURE_WEBSITE_OFFER_PAGE: 'true', FEATURE_INDEXNOW: 'true',
      FEATURE_WORKSHOP_CASE_STUDY: 'true', FEATURE_PROJECT_INQUIRY: 'true', FEATURE_COMPANY_SPONSORSHIP: 'true', FEATURE_AGENT_PLUGINS_SETUP: 'true', FEATURE_PORTAL_SIGN_UP: 'true', FEATURE_HOSTING_OFFER_PAGE: 'true', FEATURE_INTEGRATION_EXAMPLE: 'true' };
    for (const declaration of [null, 'latest\n', '26\n']) {
      if (declaration === null) rmSync(path.join(root, '.node-version'));
      else writeFileSync(path.join(root, '.node-version'), declaration);
      const rejected = spawnSync('bash', ['scripts/package-runtime.sh', '--development'], {
        cwd: root, timeout: 10000, env: boundaryEnv,
      });
      assert.equal(rejected.status, 1, `Reject missing, malformed or mismatched Node declaration: ${declaration}`);
      assert.equal(existsSync(capture), false, 'Never invoke the build with an unsupported runtime');
    }
    cpSync('.node-version', path.join(root, '.node-version'));
    const [major, minor, patch] = nodeVersion.split('.').map(Number);
    const lowerVersion = patch > 0 ? [major, minor, patch - 1] : [major, minor - 1, 0];
    stubNodeVersion(lowerVersion.join('.'));
    const unpatched = spawnSync('bash', ['scripts/package-runtime.sh', '--development'], { cwd: root, timeout: 10000, env: boundaryEnv });
    assert.equal(unpatched.status, 1, 'The same major below the minimum cannot package the site');
    assert.equal(existsSync(capture), false);
    stubNodeVersion(nodeVersion);
    const result = spawnSync('bash', ['scripts/package-runtime.sh', '--development'], {
      cwd: root, timeout: 10000,
      env: { ...boundaryEnv,
        COMPANY_POSTAL_ADDRESS: 'Fictional private input', PUBLIC_CONTENT_PROFILE: 'production-template', FEATURE_COMPANY_IDENTITY: 'true', FEATURE_OFFER_COPY: 'true', FEATURE_PREVIEW_BANNER: 'true', FEATURE_SVELTE_FRONTEND: 'true' },
    });
    assert.equal(result.status, 42, 'The boundary double stops immediately after capturing the actual build invocation');
    const defaults = JSON.parse(readFileSync(capture));
    assert.deepEqual(defaults, { profile: 'default', company: 'false', address: '', preview: 'false', offer: 'false', caseStudy: 'false', priceClarity: 'false', projectInquiry: 'false', statistics: 'false', statisticsQuestion: 'false', bookkeeperCase: 'false', integrationOffer: 'false', webAppOffer: 'false', websiteOffer: 'false', indexNow: 'false', workshopCase: 'false', sponsorship: 'false', agentPluginsSetup: 'false', signUp: 'false', hostingOffer: 'false', integrationExample: 'false' });
    stubNodeVersion([major, minor, patch + 1].join('.'));
    const selected = spawnSync('bash',['scripts/package-runtime.sh','--development','--default','--svelte'], {cwd:root,timeout:10000,env:boundaryEnv});
    assert.equal(selected.status,42);
    assert.deepEqual(JSON.parse(readFileSync(capture)), defaults, 'The explicit Svelte argument uses the default build settings');
    writeFileSync(path.join(root, 'scripts/refresh-public-stars.sh'), '#!/bin/sh\nprintf "{}" > "$1"\n');
    const production = spawnSync('bash', ['scripts/package-runtime.sh', '--development', '--production-template', '--svelte'], {
      cwd: root, timeout: 10000,
      env: { ...boundaryEnv, FEATURE_COACHING_CASE_STUDY: 'false', FEATURE_PROJECT_PRICE_CLARITY: 'false', FEATURE_PROJECT_INQUIRY: 'false',
        FEATURE_VISITOR_STATISTICS: 'false', FEATURE_STATISTICS_QUESTION: 'false', FEATURE_BOOKKEEPER_CASE_STUDY: 'false', FEATURE_INTEGRATION_OFFER_PAGE: 'false', FEATURE_WEB_APP_OFFER_PAGE: 'false', FEATURE_WEBSITE_OFFER_PAGE: 'false', FEATURE_INDEXNOW: 'false',
        FEATURE_WORKSHOP_CASE_STUDY: 'false', FEATURE_COMPANY_SPONSORSHIP: 'false', FEATURE_AGENT_PLUGINS_SETUP: 'false', FEATURE_INTEGRATION_EXAMPLE: 'false' },
    });
    assert.equal(production.status, 42, 'The production boundary double stops at the real build invocation');
    assert.deepEqual(JSON.parse(readFileSync(capture)), { profile: 'production-template', company: 'true', address: '', preview: 'false',
      offer: 'true', caseStudy: 'true', priceClarity: 'true', projectInquiry: 'true', statistics: 'true', statisticsQuestion: 'true', bookkeeperCase: 'true', integrationOffer: 'true', webAppOffer: 'true', websiteOffer: 'true', indexNow: 'true',
      workshopCase: 'true', sponsorship: 'true', agentPluginsSetup: 'true', signUp: 'false', hostingOffer: 'false', integrationExample: 'true' }, 'Production pins the approved public presentation settings');
  } finally { rmSync(root, { recursive: true }); }
});

test('only the published package builds the site for later moments too', () => {
  const root = mkdtempSync(path.join(tmpdir(), 'package-moments-'));
  const temporary = mkdtempSync(path.join(tmpdir(), 'package-later-'));
  try {
    for (const folder of ['scripts', 'bin', 'server']) mkdirSync(path.join(root, folder));
    cpSync('scripts/package-runtime.sh', path.join(root, 'scripts/package-runtime.sh'));
    cpSync('.node-version', path.join(root, '.node-version'));
    writeFileSync(path.join(root, 'scripts/check-portal-artifacts.sh'), 'exit 0\n');
    writeFileSync(path.join(root, 'scripts/refresh-public-stars.sh'), 'printf "{}" > "$1"\n');
    const executable = (name, body) => writeFileSync(path.join(root, 'bin', name), `#!/bin/sh\n${body}\n`, { mode: 0o700 });
    executable('git', 'echo aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa');
    // The packager stops at the digest check, after its last build.
    executable('go', 'echo "go version go1.27.5 linux/amd64"');
    executable('node', `case "$*" in
--version) echo v${nodeVersion} ;;
"scripts/scheduled-site.mjs moments")
  if [ -n "$SCHEDULED_MOMENTS" ]; then printf "%s\\n" "$SCHEDULED_MOMENTS"; fi ;;
"scripts/scheduled-site.mjs add "*)
  test "$(cat "$3/moment")" = "$5" || exit 1
  for cache in content-images imagetools; do
    cmp -s "$3/$cache-cache" "$4/$cache-cache" || {
      echo "$5 did not use the first build's $cache cache" >&2
      exit 1
    }
  done
  echo "added $5" >> "$BUILDS" ;;
"scripts/scheduled-site.mjs check "*)
  if grep -q '^Built and checked ' "$GITHUB_STEP_SUMMARY"; then
    echo 'package timing was written before the scheduled site check' >&2
    exit 1
  fi
  test -n "$PUBLIC_SITE_AT" && echo "checked" >> "$BUILDS" ;;
esac`);
    executable('npm', `if [ "$1" = --version ]; then echo 11.19.1; exit; fi
# The first build writes to the shared log before the workers start.
if [ ! -s "$BUILDS" ]; then
  mkdir -p dist web/build
  echo 'initial root distribution' > dist/initial-dist-output
  echo 'initial Svelte build' > web/build/initial-web-output
else
  copied_output=0
  for sentinel in dist/initial-dist-output web/build/initial-web-output; do
    if [ -e "$sentinel" ]; then
      echo "scheduled worker inherited initial build output: $sentinel" >&2
      copied_output=1
    fi
  done
  [ "$copied_output" -eq 0 ] || exit 1
fi
mkdir -p dist node_modules/.cache/content-images web/node_modules/.cache/imagetools
(cd -P node_modules/.cache/content-images && pwd -P) > dist/content-images-cache || exit 1
(cd -P web/node_modules/.cache/imagetools && pwd -P) > dist/imagetools-cache || exit 1
echo "$PUBLIC_SITE_AT" > dist/moment
echo "built $PUBLIC_SITE_AT" >> "$BUILDS"
[ "$PUBLIC_SITE_AT" != "$BROKEN" ] || { echo "broken build" >&2; exit 7; }`);
    const builds = path.join(root, 'builds');
    const summary = path.join(root, 'step-summary.md');
    const moments = ['2027-01-05', '2027-01-26', '2027-02-09', '2027-02-23', '2027-03-09'].map(day => `${day}T06:00:00Z`);
    const readSummary = () => readFileSync(summary, 'utf8');
    const pack = (/** @type {string} */ variant, broken = '', scheduledMoments = moments) => {
      writeFileSync(builds, '');
      writeFileSync(summary, '');
      return spawnSync('bash', ['scripts/package-runtime.sh', '--development', variant], {
        cwd: root, timeout: 10000, encoding: 'utf8',
        env: { ...process.env, PATH: `${root}/bin:${process.env.PATH}`, BUILDS: builds, BROKEN: broken,
          GITHUB_STEP_SUMMARY: summary, SCHEDULED_MOMENTS: scheduledMoments.join('\n'), TMPDIR: temporary },
      });
    };
    /** @param {string} variant */
    const run = (variant, scheduledMoments = moments) => {
      const result = pack(variant, '', scheduledMoments);
      assert.doesNotMatch(result.stdout, /scheduled worker inherited initial build output/, 'scheduled workers start without initial build output');
      assert.match(result.stderr, /did not return a digest/, 'the packager reached the end of its builds');
      const [now, ...later] = readFileSync(builds, 'utf8').trim().split('\n');
      assert.match(now, /^built 20\d\d-/);
      return later;
    };
    assert.deepEqual(run('--default'), []);
    assert.doesNotMatch(readSummary(), /^Built and checked /m, 'the default profile has no timing measurement');
    // The builds run side by side, so only what goes into the package has an order.
    const later = run('--production-template');
    assert.deepEqual(later.slice(0, 5).sort(), moments.map(moment => `built ${moment}`));
    assert.deepEqual(later.slice(5), [...moments.map(moment => `added ${moment}`), 'checked']);
    assert.match(readSummary(), /^Built and checked 1 initial version and 5 later versions in \d+ seconds\.$/m);
    assert.deepEqual(run('--production-template', []), ['checked']);
    assert.match(readSummary(), /^Built and checked 1 initial version and 0 later versions in \d+ seconds\.$/m);
    const stopped = pack('--production-template', moments[4]);
    assert.equal(stopped.status, 1, 'a later version that does not build stops the package');
    assert.match(stopped.stdout, /broken build/, 'the log says why');
    assert.doesNotMatch(readFileSync(builds, 'utf8'), /added|checked/);
    assert.doesNotMatch(readSummary(), /^Built and checked /m, 'a failed build has no timing measurement');
    assert.deepEqual(readdirSync(temporary), [], 'the copies are removed');
  } finally { for (const folder of [root, temporary]) rmSync(folder, { recursive: true }); }
});
