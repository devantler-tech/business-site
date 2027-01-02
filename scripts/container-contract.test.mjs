import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { assertDisclosureArchive, privateDisclosureFixture } from './runtime-disclosure-fixture.mjs';

test('actual numeric archive ownership must match before an image fixture can count', () => {
  const fixture = privateDisclosureFixture();
  try {
    for (const [uid, gid] of [[0, 65532], [65533, 65532], [65532, 65533]]) {
      const owner = process.platform === 'darwin'
        ? ['--uid', String(uid), '--gid', String(gid)]
        : [`--owner=${uid}`, `--group=${gid}`];
      const archive = execFileSync('tar', [...owner, '-cf', '-', '-C', fixture.directory, 'disclosure'], { timeout: 5000 });
      assertDisclosureArchive(archive, uid, gid);
      assert.throws(() => assertDisclosureArchive(archive, uid + 1, gid));
      assert.throws(() => assertDisclosureArchive(archive, uid, gid + 1));
    }
  } finally {
    fixture.close();
  }
});

// Exercise the README's real shell selection/cd/argument handling. A Docker
// boundary double avoids requiring a daemon for these documentation checks;
// container-smoke.test.mjs separately exercises the actual image in Linux CI.
const examples = [...readFileSync('server/README.md', 'utf8').matchAll(/```sh\n([\s\S]*?)\n```/g)].map(match => match[1]);
const packageExample = examples.find(example => example.includes('./business-site --version'));
const containerExample = examples.find(example => example.includes('docker build --file Dockerfile'));
const mainPushCondition = "github.event_name == 'push' && github.ref == 'refs/heads/main' && github.repository == 'devantler-tech/business-site'";
const skippableValidators = [
  'build-docs',
  'test-svelte-company',
  'audit-docs',
  'test-docs-audit-wrapper',
  'test-docs-npm-toolchain',
  'drift-check-active-projects',
];
const mandatory = [
  'test-repository-contracts',
  'test-portal-identity',
  'test-portal-flows',
  'test-portal-contact',
  'test-portal-quality',
  'test-tenant-admission',
  'test-combined-runtime',
  'test-production-runtime',
  'test-portal-accessibility',
];
const checks = [...skippableValidators, ...mandatory];
const publicationValidators = ['changes', 'queue', ...checks];
const acceptableValidation = job => `contains(fromJSON('["success","skipped"]'), needs.${job}.result)`;
const common = [
  '!cancelled()', mainPushCondition, "needs.changes.result == 'success'", "needs.queue.result == 'success'",
].join(' && ');
const normal = [
  "needs.queue.outputs.evidence == ''",
  ...skippableValidators.map(acceptableValidation),
  ...mandatory.map(job => `needs.${job}.result == 'success'`),
].join(' && ');
const reused = [
  "needs.queue.outputs.evidence != ''",
  ...checks.map(job => `needs.${job}.result == 'skipped'`),
].join(' && ');
const publicationCondition = `${common} && ((${normal}) || (${reused}))`;

/** Check the exact grouping before evaluating both allowed paths. */
function allowsPublication(condition, context) {
  assert.equal(condition.replace(/\s+/g, ' ').trim(), publicationCondition);
  const evaluate = expression => expression.split(' && ').every(term => {
    if (term === '!cancelled()') return !context.cancelled;
    if (term.startsWith('needs.queue.outputs.evidence')) {
      return Boolean(context.needs.queue?.evidence) === term.includes('!=');
    }
    const result = /^contains\(fromJSON\('([^']+)'\), needs\.([a-z-]+)\.result\)$/.exec(term);
    if (result) return JSON.parse(result[1]).includes(context.needs[result[2]]?.result);
    const match = /^(github\.(event_name|ref|repository)|needs\.([a-z-]+)\.result) == '([^']+)'$/.exec(term);
    assert.ok(match, 'Unrecognized publication condition');
    const actual = match[2] ? context.github[match[2]] : context.needs[match[3]]?.result;
    return actual === match[4];
  });
  return evaluate(common) && (evaluate(normal) || evaluate(reused));
}

test('main builds have independent concurrency while pull requests and merge groups are grouped by ref', async () => {
  const yaml = await import('js-yaml');
  const workflow = yaml.load(readFileSync('.github/workflows/ci.yaml', 'utf8'));
  assert.deepEqual(workflow.concurrency, {
    group: "ci-${{ github.workflow }}-${{ github.event_name == 'push' && github.ref == 'refs/heads/main' && github.run_id || github.ref }}",
    'cancel-in-progress': "${{ github.event_name != 'push' || github.ref != 'refs/heads/main' }}",
  });
});

test('main publication requires every validation result and a successful tested image', async () => {
  const yaml = await import('js-yaml');
  const w = yaml.load(readFileSync('.github/workflows/ci.yaml', 'utf8'));
  const context = {
    cancelled: false, ancestors: ['success', 'skipped', 'success'],
    github: { event_name: 'push', ref: 'refs/heads/main', repository: 'devantler-tech/business-site' },
    needs: Object.fromEntries(publicationValidators.map(job => [job, { result: 'success' }])),
  };
  assert.equal(allowsPublication(w.jobs['publish-container'].if, context), true);
  for (const prerequisite of publicationValidators) {
    for (const result of ['failure', 'skipped', 'cancelled', 'abandoned', 'unknown', '', undefined]) {
      const changed = structuredClone(context);
      if (result === undefined) delete changed.needs[prerequisite];
      else changed.needs[prerequisite].result = result;
      assert.equal(
        allowsPublication(w.jobs['publish-container'].if, changed),
        result === 'skipped' && skippableValidators.includes(prerequisite),
        `${prerequisite} result ${result}`,
      );
    }
  }
  for (const [field, value] of [['event_name', 'pull_request'], ['event_name', 'merge_group'], ['ref', 'refs/heads/feature'], ['repository', 'example/fork']]) {
    const changed = structuredClone(context);
    changed.github[field] = value;
    assert.equal(allowsPublication(w.jobs['publish-container'].if, changed), false);
  }
  assert.equal(allowsPublication(w.jobs['publish-container'].if, { ...context, cancelled: true }), false);
  const allowed = c => allowsPublication(w.jobs['publish-container'].if, c);
  for (const name of checks) context.needs[name].result = 'skipped';
  assert.equal(allowed(context), false);
  context.needs.queue.evidence = 'checked';
  assert.equal(allowed(context), true);
  for (const name of publicationValidators) {
    for (const result of ['success', 'failure', 'cancelled', 'skipped', '', undefined]) {
      const changed = structuredClone(context);
      if (result === undefined) delete changed.needs[name];
      else changed.needs[name].result = result;
      assert.equal(allowed(changed), result === context.needs[name].result);
    }
  }
  for (const event_name of ['pull_request', 'merge_group']) {
    assert.equal(allowed({ ...context, github: { ...context.github, event_name } }), false);
  }
  assert.equal(allowed({ ...context, cancelled: true }), false);
});

test('the final required check rejects absent or unsuccessful main publication', async () => {
  const yaml = await import('js-yaml');
  const w = yaml.load(readFileSync('.github/workflows/ci.yaml', 'utf8'));
  const guard = w.jobs.status.steps.find(step => step.env?.PUBLICATION_RESULT);
  assert.ok(guard, 'A skipped publisher must not pass the main-push required check.');
  assert.equal(guard.if.replace(/\s+/g, ' ').trim(), mainPushCondition);
  assert.equal(guard.env.PUBLICATION_RESULT, '${{ needs.publish-container.result }}');
  assert.equal(guard.env.CHECKOUT_RESULT, '${{ needs.checkout-walk.result }}');
  assert.ok(guard['continue-on-error'] == null || guard['continue-on-error'] === false);
  for (const result of ['success', 'failure', 'skipped', 'cancelled', '']) for (const attempt of ['2', '1', '']) for (const checkout of ['success', 'failure', 'skipped', '']) {
    const execution = spawnSync('bash', ['-e', '-c', guard.run], {
      env: { PATH: process.env.PATH, PUBLICATION_RESULT: result, CHECKOUT_RESULT: checkout, PUBLISHED_ATTEMPT: attempt, GITHUB_RUN_ATTEMPT: '2' },
      timeout: 5000, encoding: 'utf8',
    });
    assert.equal(execution.error, undefined);
    assert.equal(execution.status === 0, result === 'success' && attempt === '2' && checkout === 'success', result);
  }
});

test('both image checks must finish successfully before login', async t => {
  const { load } = await import('js-yaml');
  const steps = load(readFileSync('.github/workflows/ci.yaml', 'utf8')).jobs['publish-container'].steps;
  const smoke = steps.find(s => s.run?.includes('docker load'));
  assert.ok(steps.indexOf(smoke) < steps.findIndex(s => s.uses?.startsWith('docker/login-action@')));
  const cwd = mkdtempSync(path.join(tmpdir(), 'both-images-'));
  t.after(() => rmSync(cwd, { force: true, recursive: true }));
  const sha = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim();
  for (const [command, body] of Object.entries({
    git: 'echo "$SOURCE_SHA"', tar: 'exit 0', docker: 'test "$1" = load',
    node: 'echo "$2" >>checked\nif [[ "$2" == business-site:test ]]; then sleep .1; fi\ntest "$2" != "$FAIL"',
  })) writeFileSync(path.join(cwd, command), '#!/bin/bash\n' + body + '\n', { mode: 0o700 });
  const images = ['business-site:production-test', 'business-site:test'];
  for (const fail of ['', ...images]) {
    writeFileSync(path.join(cwd, 'checked'), '');
    const result = spawnSync('bash', ['-e', '-c', smoke.run], {
      cwd, env: { PATH: cwd + ':' + process.env.PATH, SOURCE_SHA: sha, FAIL: fail }, timeout: 5000,
    });
    assert.ifError(result.error);
    assert.equal(result.status === 0, !fail);
    if (!fail) assert.deepEqual(readFileSync(path.join(cwd, 'checked'), 'utf8').trim().split('\n').sort(), images);
  }
});

test('the base image must carry its publisher signature before the first container build', async () => {
  const yaml = await import('js-yaml');
  const { jobs } = yaml.load(readFileSync('.github/workflows/ci.yaml', 'utf8'));
  const checks = new Set();
  for (const { steps } of [jobs['test-combined-runtime'], jobs['test-production-runtime']]) {
    const verify = steps.findIndex(step => step.run?.includes('cosign verify'));
    const install = steps.findIndex(step => step.uses?.startsWith('sigstore/cosign-installer@'));
    assert.ok(install >= 0 && install < verify, 'Cosign must be installed before the signature check.');
    assert.ok(verify < steps.findIndex(step => step.run?.includes('docker build')), 'The check must run before any build.');
    assert.equal(steps[verify].if, undefined);
    assert.ok(!steps[verify]['continue-on-error']);
    checks.add(steps[verify].run);
  }
  assert.equal(checks.size, 1, 'Both containers need the same signature check.');
  const [signatureCheck] = checks;

  const digest = `sha256:${'a'.repeat(64)}`;
  const fixture = mkdtempSync(path.join(tmpdir(), 'base-image-'));
  try {
    // Accepts only the publisher's identity on the expected digest, as the real registry check would.
    writeFileSync(path.join(fixture, 'cosign'), `#!/usr/bin/env bash
[[ "$*" == "verify --certificate-identity keyless@distroless.iam.gserviceaccount.com --certificate-oidc-issuer https://accounts.google.com gcr.io/distroless/static-debian13:nonroot@${digest}" ]]
`, { mode: 0o755 });
    const check = from => {
      writeFileSync(path.join(fixture, 'Dockerfile'), `${from}\nWORKDIR /app\n`);
      return spawnSync('bash', ['-e', '-o', 'pipefail', '-c', signatureCheck], {
        cwd: fixture, env: { PATH: `${fixture}:${process.env.PATH}` }, timeout: 5000, encoding: 'utf8',
      }).status === 0;
    };
    const image = 'FROM gcr.io/distroless/static-debian13:nonroot';
    assert.equal(check(`${image}@${digest}`), true);
    assert.equal(check(`${image}@sha256:${'b'.repeat(64)}`), false, 'An unsigned digest must fail.');
    assert.equal(check(image), false, 'A tag without a digest must fail.');
    assert.equal(check(`FROM example.com/static-debian13:nonroot@${digest}`), false, 'Another publisher must fail.');
    for (const from of ['from', ' FROM', '\tFrom', 'FROM\t', 'FROM \\\n ', 'FR\\ \nOM', '# note \\\nFROM', 'FROM \\\n\n# note\n']) {
      assert.equal(check(`${image}@${digest}\n${from} scratch`), false, `A second base image must fail: ${JSON.stringify(from)}`);
    }
    assert.equal(check(`${image}@${digest}`.replace('FROM ', ' from\t')), true, 'The one base image is read in another form.');
    assert.equal(check(`${image}@${digest}\nFROM scratch`), false, 'A second base image must fail.');
    assert.equal(check('# FROM scratch'), false, 'No base image must fail.');
  } finally {
    rmSync(fixture, { recursive: true, force: true });
  }
});

test('staging publication selects the exact repository digest and rejects ambiguous identity', async () => {
  const yaml = await import('js-yaml');
  const workflow = yaml.load(readFileSync('.github/workflows/ci.yaml', 'utf8'));
  const publish = workflow.jobs['publish-container'].steps.find(step => step.id === 'image');
  const expected = 'ghcr.io/devantler-tech/business-site@sha256:' + 'a'.repeat(64);
  const other = 'business-site@sha256:' + 'b'.repeat(64);
  // Only Docker is doubled: execute the actual workflow shell and real jq.
  // The image can retain other repository identities after archive load/retag.
  const docker = `docker() {
    case "$1" in
      tag) [[ "$2" == business-site:production-test && "$3" == ghcr.io/devantler-tech/business-site:staging-123-2 ]] ;;
      push) [[ "$2" == ghcr.io/devantler-tech/business-site:staging-123-2 ]] && return "$PUSH_RESULT" ;;
      image)
        [[ "$2" == inspect && "$3" == ghcr.io/devantler-tech/business-site:staging-123-2 && "$4" == --format ]] || return 64
        case "$5" in
          '{{index .RepoDigests 0}}') printf '%s' "$REPO_DIGESTS" | jq -r '.[0]' ;;
          '{{json .RepoDigests}}') printf '%s' "$REPO_DIGESTS" ;;
          *) return 64 ;;
        esac ;;
      *) return 64 ;;
    esac
  }
export -f docker\n`;
  for (const [digests, accepted, pushResult = '0'] of [
    [[other, expected], true],
    [[expected, other], true],
    [[expected, expected], true],
    [[], false],
    [[other], false],
    [[expected, 'ghcr.io/devantler-tech/business-site@sha256:' + 'c'.repeat(64)], false],
    [['ghcr.io/devantler-tech/business-site-other@sha256:' + 'a'.repeat(64)], false],
    [['ghcr.io/devantler-tech/business-site@sha256:invalid'], false],
    [[expected, 'ghcr.io/devantler-tech/business-site@sha256:invalid'], false],
    [null, false],
    [[expected, null], false],
    [[expected], false, '1'],
  ]) {
    const fixture = mkdtempSync(path.join(tmpdir(), 'staging-digest-'));
    const output = path.join(fixture, 'output');
    try {
      const result = spawnSync('bash', ['-e', '-c', docker + publish.run], {
        env: {
          PATH: process.env.PATH, RUN_ID: '123', RUN_ATTEMPT: '2',
          GITHUB_OUTPUT: output, REPO_DIGESTS: JSON.stringify(digests), PUSH_RESULT: pushResult,
          REGISTRY_RETRY_DELAYS: '',
        },
        timeout: 5000, encoding: 'utf8',
      });
      assert.equal(result.error, undefined);
      assert.equal(result.status === 0, accepted, JSON.stringify({ digests, pushResult, stderr: result.stderr }));
      assert.equal(existsSync(output) ? readFileSync(output, 'utf8') : '', accepted ? `ref=${expected}\ndigest=sha256:${'a'.repeat(64)}\n` : '');
    } finally {
      rmSync(fixture, { recursive: true, force: true });
    }
  }
});

for (const [name, example] of [['package', packageExample], ['container', containerExample]]) {
  for (const directories of [[], ['package.one'], ['package.with spaces'], ['package.one', 'package.two']]) {
    test(`${name} instructions handle ${directories.length ? directories.join(', ') : 'no generated package'}`, () => {
      const fixture = realpathSync(mkdtempSync(path.join(tmpdir(), 'runtime-readme-')));
      try {
        mkdirSync(path.join(fixture, 'runtime-dist'));
        for (const directory of directories) mkdirSync(path.join(fixture, 'runtime-dist', directory));
        const selection = name === 'package'
          ? example.split('node scripts/runtime-smoke.test.mjs runtime-dist\n')[1]
            .replace('./business-site --version', 'pwd -P')
            .replace('./business-site --listen 127.0.0.1:8080', ':')
          : example.split('\nnode scripts/container-smoke.test.mjs')[0];
        const capture = name === 'container' ? 'docker() { printf "%s\\0" "$@"; }\ngit() { printf "%s" fixture-revision; }\n' : '';
        const result = spawnSync('bash', ['-c', capture + selection], { cwd: fixture, encoding: 'utf8', timeout: 5000 });
        if (directories.length !== 1) {
          assert.notEqual(result.status, 0, 'Missing or ambiguous package selection must stop.');
          assert.equal(result.stdout, '', 'A rejected package must not reach execution/build.');
        } else {
          assert.equal(result.status, 0, result.stderr);
          if (name === 'package') {
            assert.equal(result.stdout.trim(), path.join(fixture, 'runtime-dist', directories[0]));
          } else {
            assert.deepEqual(result.stdout.split('\0').slice(0, -1), [
              'build', '--file', 'Dockerfile', '--label',
              'org.opencontainers.image.source=https://github.com/devantler-tech/business-site',
              '--label', 'org.opencontainers.image.revision=fixture-revision',
              '--tag', 'business-site:test', `runtime-dist/${directories[0]}`,
            ]);
          }
        }
      } finally {
        rmSync(fixture, { recursive: true, force: true });
      }
    });
  }
}

test('a confined non-root image is supplied for the actual runtime package', () => {
  assert.ok(existsSync('Dockerfile'), 'The combined runtime has no container definition.');
  const file = readFileSync('Dockerfile', 'utf8');
  assert.match(file, /^FROM gcr\.io\/distroless\/static-debian13:nonroot@sha256:[a-f0-9]{64}$/m);
  assert.match(file, /^USER 65532:65532$/m);
  assert.match(file, /^COPY --chown=65532:65532 business-site build-receipt\.json README\.md MIGRATIONS\.md \/app\/$/m);
  assert.match(file, /^COPY --chown=65532:65532 public\/ \/app\/public\/$/m);
  assert.match(file, /^COPY --chown=65532:65532 notices\/ \/app\/notices\/$/m);
  assert.doesNotMatch(file, /^COPY .*\. \/app\//m);
  assert.match(file, /^ENTRYPOINT \["\/app\/business-site"\]$/m);
  assert.match(file, /^CMD \["--public", "\/app\/public", "--listen", "0\.0\.0\.0:8080"\]$/m);
  assert.doesNotMatch(file, /^RUN |^ADD |^ENV PORTAL_/m);
});

/** Reject skipped image validation, broad artifacts or incomplete success aggregation. */
function assertCI(w) {
  const miss = "!cancelled() && needs.queue.outputs.evidence == ''";
  for (const name of mandatory) {
    const job = w.jobs[name];
    assert.equal(job.if, '${{ ' + miss + ' }}');
    assert.equal(job.needs, 'queue');
    assert.ok(!job['continue-on-error']);
  }
  const filters = ['docs', 'docs', 'docs-deps', 'docs-audit-contract', 'docs-npm-toolchain', 'active-projects'];
  for (const [i, name] of skippableValidators.entries()) {
    assert.equal(w.jobs[name].if, '${{ ' + miss + " && needs.changes.outputs." + filters[i] + " == 'true' }}");
    assert.deepEqual(w.jobs[name].needs, ['changes', 'queue']);
  }
  const queue = w.jobs.queue;
  assert.equal(queue.if.replace(/\s+/g, ' ').trim(), mainPushCondition);
  assert.equal(queue.needs, undefined);
  const filtersOf = job => job.steps.find(step => step.id === 'filter');
  assert.deepEqual(filtersOf(queue), filtersOf(w.jobs.changes));
  // cspell:words dorny
  assert.match(filtersOf(queue).uses, /^dorny\/paths-filter@[0-9a-f]{40}$/);
  assert.deepEqual(queue.permissions, { contents: 'read', actions: 'read' });
  assert.equal(queue.outputs.evidence, "${{ steps.lookup.outcome == 'success' && steps.lookup.outputs.evidence || '' }}");
  assert.equal(w.jobs.changes.outputs.filters, '${{ steps.filter.outputs.changes }}');
  const lookup = queue.steps.find(step => step.id === 'lookup');
  assert.equal(lookup.run, 'node scripts/queue-evidence.mjs select');
  assert.equal(lookup['continue-on-error'], true);
  assert.equal(lookup.env.BEFORE, '${{ github.event.before }}');
  assert.equal(lookup.env.FILTERS, '${{ steps.filter.outputs.changes }}');
  assert.equal(lookup.env.GITHUB_WORKFLOW_SHA, '${{ github.workflow_sha }}');
  const steps = w.jobs['test-combined-runtime'].steps;
  const build = steps.findIndex(s => s.run?.includes('docker build --file Dockerfile'));
  const smoke = steps.findIndex(s => s.run === 'node scripts/container-smoke.test.mjs business-site:test runtime-dist');
  const archive = steps.findIndex(s => s.run?.includes('docker save business-site:test'));
  const upload = steps.findIndex(s => s.with?.name === 'business-site-container');
  assert.ok(build >= 0 && smoke > build && archive > smoke && upload > archive, 'Missing actual container build/test/archive chain.');
  for (const i of [build, smoke, archive, upload]) {
    assert.equal(steps[i].if, undefined);
    assert.ok(steps[i]['continue-on-error'] == null || steps[i]['continue-on-error'] === false);
  }
  assert.equal(steps[upload].with.path, 'runtime-dist/container');
  assert.equal(steps[upload].with['if-no-files-found'], 'error');
  const publish = w.jobs['publish-container'];
  assert.ok(publish, 'Publication must be inside the successful CI chain, not a privileged workflow_run.');
  assert.deepEqual(publish.needs, publicationValidators);
  // The whole-repository scan judges pull requests. A push to main publishes what they already checked.
  const required = [...publicationValidators, 'portal-coverage', 'lint-repository', 'publish-container', 'checkout-walk'];
  assert.deepEqual(w.jobs.status.needs, required);
  assert.deepEqual(Object.keys(w.jobs).sort(), [...required, 'status'].sort());
  assert.equal(w.jobs['lint-repository'].if, "github.event_name == 'pull_request'");
  assert.equal(publish.if.replace(/\s+/g, ' ').trim(), publicationCondition);
  assert.equal(publish.uses, undefined);
  assert.ok(Array.isArray(publish.steps), 'The main-only publisher must be a native CI job.');
  assert.deepEqual(publish.permissions, { contents: 'read', actions: 'read', packages: 'write', 'id-token': 'write' });
  assert.equal(publish.secrets, undefined);
}

test('CI must exercise and retain the actual container before distribution', async () => {
  const yaml = await import('js-yaml');
  const w = yaml.load(readFileSync('.github/workflows/ci.yaml', 'utf8'));
  assertCI(w);
  for (const mutate of [
    w => { w.jobs.queue.outputs.evidence = 'unchecked'; },
    w => { w.jobs.queue.if = 'true'; },
    w => { w.jobs['build-docs'].if = 'false'; },
    w => { w.jobs['test-svelte-company'].if = 'false'; },
    w => { w.jobs['test-portal-quality'].if = 'false'; },
    w => { w.jobs['test-portal-quality']['continue-on-error'] = true; },
    w => { w.jobs['test-combined-runtime'].needs = ['test-portal-identity']; },
    w => { w.jobs['test-portal-identity'].if = 'false'; },
    w => { w.jobs['test-portal-flows'].if = 'false'; },
    w => { w.jobs['test-combined-runtime'].needs = ['test-portal-flows']; },
    w => { w.jobs['test-combined-runtime'].if = 'false'; },
    w => { w.jobs['test-production-runtime'].if = 'false'; },
    w => { w.jobs['test-combined-runtime'].steps.find(s => s.run?.includes('docker build --file Dockerfile')).if = 'false'; },
    w => { w.jobs['test-combined-runtime'].steps.find(s => s.run?.includes('node scripts/container-smoke.test.mjs'))['continue-on-error'] = true; },
    w => { w.jobs['test-combined-runtime'].steps.find(s => s.with?.name === 'business-site-container').with.path = '.'; },
    w => { w.jobs['publish-container'].needs = ['test-combined-runtime']; },
    w => { w.jobs.status.needs = w.jobs.status.needs.filter(n => n !== 'publish-container'); },
    w => { w.jobs.status.needs = w.jobs.status.needs.filter(n => n !== 'checkout-walk'); },
    w => { w.jobs.status.needs = w.jobs.status.needs.filter(n => n !== 'audit-docs'); },
    w => { w.jobs.status.needs = w.jobs.status.needs.filter(n => n !== 'lint-repository'); },
    w => { w.jobs['lint-repository'].if = 'false'; },
    w => { w.jobs['publish-container'].needs = w.jobs['publish-container'].needs.filter(n => n !== 'audit-docs'); },
    w => { w.jobs['publish-container'].needs = w.jobs['publish-container'].needs.filter(n => n !== 'test-portal-contact'); },
    w => { w.jobs['publish-container'].if = w.jobs['publish-container'].if.replace(`${acceptableValidation('audit-docs')} &&`, ''); },
    w => { w.jobs['publish-container'].if = w.jobs['publish-container'].if.replace("needs.test-combined-runtime.result == 'success'", acceptableValidation('test-combined-runtime')); },
    w => { w.jobs['publish-container'].if = w.jobs['publish-container'].if.replace("needs.test-production-runtime.result == 'success'", acceptableValidation('test-production-runtime')); },
    w => { w.jobs['publish-container'].if = `true || (${w.jobs['publish-container'].if})`; },
    w => { w.jobs['publish-container'].secrets = 'inherit'; },
  ]) {
    const changed = structuredClone(w); mutate(changed); assert.throws(() => assertCI(changed), String(mutate));
  }
});

/** Bind publication to this main-push CI artifact and require verified-image execution. */
function assertPublisher(w) {
  assert.equal(w.on.workflow_run, undefined);
  assert.equal(w.on.pull_request_target, undefined);
  assert.deepEqual(w.permissions, {});
  const j = w.jobs['publish-container'];
  assert.equal(j.if.replace(/\s+/g, ' ').trim(), publicationCondition);
  assert.equal(j.env.SOURCE_SHA, '${{ github.sha }}');
  assert.equal(j.env.CI_RUN_ID, '${{ github.run_id }}');
  assert.equal(j.env.CI_RUN_ATTEMPT, '${{ github.run_attempt }}');
  assert.equal(j.outputs['run-attempt'], '${{ github.run_attempt }}');
  assert.deepEqual(j.permissions, { contents: 'read', actions: 'read', packages: 'write', 'id-token': 'write' });
  const steps = j.steps;
  assert.equal(steps.find(s => s.uses?.startsWith('actions/checkout@')).with.ref, '${{ github.sha }}');
  const downloads = steps.filter(s => s.uses?.startsWith('actions/download-artifact@'));
  assert.deepEqual(downloads.map(s => s.with.name), ['business-site-container', 'business-site-production-container']);
  for (const download of downloads) {
    assert.equal(download.with['run-id'], '${{ github.run_id }}');
    assert.equal(download.with.path, 'runtime-dist/container');
    assert.equal(download.if, "needs.queue.outputs.evidence == ''");
    assert.equal(download.with['digest-mismatch'], 'error');
  }
  const exercise = steps.findIndex(s => s.run?.includes('node scripts/container-smoke.test.mjs business-site:test runtime-dist'));
  const publish = steps.findIndex(s => s.run?.includes('docker push'));
  const verify = steps.findIndex(s => s.run?.includes('cosign verify '));
  const publishedSmoke = steps.findIndex(s => s.run?.includes('node scripts/container-smoke.test.mjs "$PUBLISHED_IMAGE" runtime-production-dist'));
  assert.ok(exercise >= 0 && publish > exercise && verify > publish && publishedSmoke > verify);
  assert.equal(steps[verify].env.QUEUE_EVIDENCE, '${{ needs.queue.outputs.evidence }}');
  // Run the step's own lines: cosign refuses a value with a comma or a quote.
  const note = steps[verify].run.match(/if \[\[ -n "\$QUEUE_EVIDENCE" \]\]; then\n[\s\S]+?\nfi\n/)[0];
  const annotations = evidence => spawnSync('bash', ['-euo', 'pipefail', '-c', `annotations=()\n${note}printf '%s\\n' "\${annotations[@]}"`], {
    encoding: 'utf8', env: { PATH: process.env.PATH, QUEUE_EVIDENCE: evidence }, timeout: 10000,
  });
  const archive = digit => ({ id: 7, size: 9, digest: 'sha256:' + digit.repeat(64) });
  const evidence = { run: 123, attempt: 1, source: 'a'.repeat(40), branch: 'gh-readonly-queue/main/pr-1-' + 'b'.repeat(40), combined: archive('c'), production: archive('d') };
  assert.deepEqual(annotations(JSON.stringify(evidence)).stdout.trim().split('\n'), [
    '-a', 'devantler.queue-run-id=123',
    '-a', 'devantler.queue-combined-digest=sha256:' + 'c'.repeat(64),
    '-a', 'devantler.queue-production-digest=sha256:' + 'd'.repeat(64),
  ]);
  for (const broken of ['{}', 'no JSON', JSON.stringify({ ...evidence, run: '1,2' }), JSON.stringify({ ...evidence, combined: { digest: 'sha256:c,d' } })]) {
    assert.notEqual(annotations(broken).status, 0, broken);
  }
  assert.equal(steps.find(s => s.with?.name === 'business-site-container-publication').with.overwrite, true);
  const queueStep = mode => {
    const index = steps.findIndex(s => s.run === 'node scripts/queue-evidence.mjs ' + mode);
    const step = steps[index];
    assert.equal(step.if, "needs.queue.outputs.evidence != ''");
    assert.ok(!step['continue-on-error']);
    assert.equal(step.env.EVIDENCE, '${{ needs.queue.outputs.evidence }}');
    assert.equal(step.env.FILTERS, '${{ needs.changes.outputs.filters }}');
    return index;
  };
  assert.ok(queueStep('verify') < exercise);
  assert.ok(queueStep('confirm') > exercise && queueStep('confirm') < steps.findIndex(s => s.uses?.startsWith('docker/login-action@')));
  const setupGo = steps.findIndex(s => s.uses?.startsWith('actions/setup-go@'));
  assert.ok(setupGo >= 0 && setupGo < exercise, 'Publication must provision the module toolchain before its Go-backed image checks.');
  assert.match(steps[setupGo].uses, /^actions\/setup-go@[0-9a-f]{40}$/);
  assert.equal(steps[setupGo].with['go-version-file'], 'server/go.mod');
  assert.equal(steps[setupGo].with['cache-dependency-path'], 'server/go.sum');
  assert.equal(steps[setupGo].if, undefined);
  assert.ok(steps[setupGo]['continue-on-error'] == null || steps[setupGo]['continue-on-error'] === false);
  assert.match(steps[publish].run, /docker tag business-site:production-test/);
  assert.match(steps[exercise].run, /node scripts\/container-smoke\.test\.mjs business-site:production-test runtime-production-dist/);
  for (const i of [exercise, publish, verify, publishedSmoke]) {
    assert.equal(steps[i].if, undefined);
    assert.ok(steps[i]['continue-on-error'] == null || steps[i]['continue-on-error'] === false);
  }
}

test('a registry that is a moment behind does not fail the publication', () => {
  const folder = mkdtempSync(path.join(realpathSync(tmpdir()), 'registry-retry-'));
  try {
    // The command fails until its third call.
    const publish = (works, delays) => {
      const calls = path.join(folder, `calls-${works}`);
      const result = spawnSync('bash', ['scripts/registry-retry.sh', 'bash', '-c',
        'echo "$2" >> "$0"; test "$(wc -l < "$0")" -ge "$1" || { echo "blob unknown to registry" >&2; exit 7; }; echo done',
        calls, String(works), 'one argument'], {
        encoding: 'utf8', env: { PATH: process.env.PATH, REGISTRY_RETRY_DELAYS: delays }, timeout: 10000,
      });
      return { ...result, calls: readFileSync(calls, 'utf8').trim().split('\n') };
    };
    const late = publish(3, '0 0 0 0');
    assert.equal(late.status, 0, late.stderr);
    assert.equal(late.stdout, 'done\n');
    assert.deepEqual(late.calls, ['one argument', 'one argument', 'one argument']);
    const never = publish(9, '0 0');
    assert.equal(never.status, 7, 'A registry that never answers must fail the run.');
    assert.equal(never.calls.length, 3);
    assert.match(never.stderr, /blob unknown to registry\n$/);
  } finally {
    rmSync(folder, { recursive: true, force: true });
  }
  const source = readFileSync('.github/workflows/ci.yaml', 'utf8');
  const registry = source.split('\n').filter(line => /^\s*[^#\s].*\b(docker push|cosign (sign|attest|verify|verify-attestation)) /.test(line));
  assert.equal(registry.length, 5);
  for (const line of registry) assert.match(line, /^\s+bash scripts\/registry-retry\.sh /);
});

test('publication accepts only successful same-repository main push CI and tests its exact image', async () => {
  const yaml = await import('js-yaml');
  const w = yaml.load(readFileSync('.github/workflows/ci.yaml', 'utf8'));
  assertPublisher(w);
  for (const mutate of [
    w => { w.jobs['publish-container'].if = `true || (${w.jobs['publish-container'].if})`; },
    w => { w.on = { workflow_run: { workflows: ['CI'], types: ['completed'], branches: ['main'] } }; },
    w => { w.jobs['publish-container'].steps.find(s => s.uses?.startsWith('actions/checkout@')).with.ref = 'main'; },
    w => { w.jobs['publish-container'].steps.find(s => s.run?.endsWith('queue-evidence.mjs verify')).if = 'false'; },
    w => { w.jobs['publish-container'].steps.find(s => s.run?.endsWith('queue-evidence.mjs confirm'))['continue-on-error'] = true; },
    w => { delete w.jobs['publish-container'].steps.find(s => s.uses?.startsWith('actions/download-artifact@')).with['run-id']; },
    w => { delete w.jobs['publish-container'].steps.findLast(s => s.uses?.startsWith('actions/download-artifact@')).with['run-id']; },
    w => { w.jobs['publish-container'].steps.find(s => s.run?.includes('cosign verify '))['continue-on-error'] = true; },
    w => { w.jobs['publish-container'].steps.find(s => s.run?.includes('node scripts/container-smoke.test.mjs "$PUBLISHED_IMAGE"')).if = 'false'; },
    w => { w.jobs['publish-container'].steps = w.jobs['publish-container'].steps.filter(s => !s.uses?.startsWith('actions/setup-go@')); },
    w => { w.jobs['publish-container'].steps.find(s => s.uses?.startsWith('actions/setup-go@')).with['go-version-file'] = 'other/go.mod'; },
    w => { w.jobs['publish-container'].steps.find(s => s.uses?.startsWith('actions/setup-go@')).if = 'false'; },
    w => { w.jobs['publish-container'].steps.find(s => s.uses?.startsWith('actions/setup-go@'))['continue-on-error'] = true; },
    w => { const steps = w.jobs['publish-container'].steps; const index = steps.findIndex(s => s.uses?.startsWith('actions/setup-go@')); steps.push(steps.splice(index, 1)[0]); },
  ]) {
    const changed = structuredClone(w); mutate(changed); assert.throws(() => assertPublisher(changed));
  }
  const source = readFileSync('.github/workflows/ci.yaml', 'utf8');
  assert.match(source, /cosign attest --yes/);
  assert.match(source, /cosign verify-attestation/);
  assert.match(source, /devantler.public-profile=production-template/);
  assert.match(source, /\.PublicProfile == "production-template"/);
  assert.doesNotMatch(source, /:latest|pull_request_target|secrets\.(?!GITHUB_TOKEN)/);
});
