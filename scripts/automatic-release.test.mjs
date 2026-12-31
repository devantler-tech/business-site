import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'

// cspell:words commitish
const config = JSON.parse(readFileSync(new URL('../.releaserc', import.meta.url)))
const repo = 'devantler-tech/business-site'
const git = (...args) => execFileSync('git', args, { encoding: 'utf8' }).trim()

function checkout (t) {
  const directory = mkdtempSync(join(tmpdir(), 'admitted-'))
  const cwd = process.cwd()
  const env = process.env
  t.after(() => {
    process.chdir(cwd)
    process.env = env
    rmSync(directory, { recursive: true, force: true })
  })
  process.chdir(directory)
  process.env = {
    PATH: env.PATH, HOME: directory, RUNNER_TEMP: directory, GIT_ALLOW_PROTOCOL: 'file',
    GITHUB_ACTIONS: 'true', GITHUB_EVENT_NAME: 'schedule', GITHUB_REPOSITORY: repo,
    GITHUB_REF: 'refs/heads/main', GITHUB_TOKEN: 'fixture',
    GITHUB_WORKFLOW_REF: `${repo}/.github/workflows/auto-release-runtime.yaml@refs/heads/main`
  }
  git('init', '-q', '-b', 'main', 'upstream')
  const commit = subject => git('-C', 'upstream', '-c', 'user.name=Test', '-c', 'user.email=test@example.invalid',
    'commit', '--allow-empty', '-qm', subject)
  commit('chore: base')
  git('-C', 'upstream', 'tag', 'v2.4.0')
  commit('feat: add invoices')
  git('clone', '-q', 'upstream', 'admitted')
  commit('docs: explain invoices')
  process.chdir('admitted')
  process.env.GITHUB_SHA = git('rev-parse', 'HEAD')
  return process.env.GITHUB_SHA
}

let loads = 0
async function extension () {
  if (!config.extends) return {}
  const url = new URL('../' + config.extends, import.meta.url)
  url.search = String(++loads)
  return (await import(url)).default
}

test('a later merge cannot suppress the release of the admitted commit', async t => {
  const sha = checkout(t)
  const tip = git('-C', '../upstream', 'rev-parse', 'main')
  assert.notEqual(tip, sha)
  const { repositoryUrl = 'origin' } = await extension()
  // semantic-release 25.0.9 returns success without tagging when this probe fails.
  const probe = spawnSync('git', ['push', '--dry-run', '--no-verify', '--', repositoryUrl, 'HEAD:main'])
  assert.equal(probe.status, 0, probe.stderr.toString())
  assert.equal(git('ls-remote', '--heads', repositoryUrl, 'main'), sha + '\trefs/heads/main')
  assert.equal(git('ls-remote', '--heads', 'origin', 'main'), tip + '\trefs/heads/main')
  assert.equal(git('tag', '--merged', 'HEAD'), 'v2.4.0')
})

test('only the automatic caller can use the private mirror', async t => {
  checkout(t)
  const env = process.env
  for (const [key, value] of Object.entries({
    GITHUB_SHA: git('rev-parse', 'v2.4.0'), GITHUB_REPOSITORY: 'outside/site',
    GITHUB_REF: 'refs/heads/other', GITHUB_WORKFLOW_REF: 'unrelated', GITHUB_TOKEN: ''
  })) {
    process.env = { ...env, [key]: value }
    await assert.rejects(extension, /automatic release caller/)
  }
  process.env = { ...env, GITHUB_EVENT_NAME: 'workflow_dispatch' }
  assert.deepEqual(await extension(), {})
})

test('a later main is allowed but only the admitted stable release can be published, once', async t => {
  const sha = checkout(t)
  const tip = git('-C', '../upstream', 'rev-parse', 'HEAD')
  const { publish } = await extension()
  const tag = 'v2.5.0'
  git('tag', tag, sha)
  const nextRelease = { gitTag: tag, gitHead: sha, notes: 'Add invoices' }
  const run = (change = {}) => publish({}, { env: process.env, nextRelease: { ...nextRelease, ...change }, logger: console })
  const comparison = { status: 'ahead', base_commit: { sha }, merge_base_commit: { sha } }
  const release = {
    id: 123, tag_name: tag, draft: false, prerelease: false,
    published_at: '2026-07-14T12:00Z', author: { id: 185060876 }
  }
  const writes = []
  let remoteTag
  t.mock.method(Date, 'now', () => Date.parse('2026-07-14T12:00Z'))
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    assert.equal(options.headers.Authorization, 'Bearer fixture')
    assert.equal(options.redirect, 'error')
    const root = `https://api.github.com/repos/${repo}/`
    switch (`${options.method} ${url}`) {
      case `GET ${root}compare/${sha}...main?per_page=1`: return Response.json(comparison)
      case `GET ${root}git/ref/tags/${tag}`:
        return remoteTag ? Response.json(remoteTag) : new Response(null, { status: 404 })
      case `POST ${root}releases`:
        writes.push(JSON.parse(options.body))
        remoteTag = { ref: 'refs/tags/' + tag, object: { type: 'commit', sha } }
        return Response.json(release, { status: 201 })
      case `GET ${root}releases/tags/${tag}`: return Response.json(release)
      default: assert.fail('Unexpected request ' + url)
    }
  })

  await assert.rejects(run({ gitHead: tip }), /stable version/)
  await assert.rejects(run({ gitTag: tag + '-preview' }), /stable version/)
  comparison.status = 'diverged'
  await assert.rejects(run(), /no longer on main/)
  comparison.status = 'ahead'
  comparison.merge_base_commit.sha = tip
  await assert.rejects(run(), /no longer on main/)
  comparison.merge_base_commit.sha = sha
  assert.deepEqual(writes, [])
  assert.equal((await run()).id, release.id)
  comparison.status = 'identical'
  assert.equal((await run()).id, release.id)
  release.draft = true
  await assert.rejects(run(), /Could not confirm/)
  remoteTag.object.sha = tip
  await assert.rejects(run(), /Conflicting release tag/)
  assert.deepEqual(writes, [{
    tag_name: tag, target_commitish: sha, name: tag, body: nextRelease.notes, draft: false, prerelease: false
  }])
})

test('an automatic release during the nightly backup only checks the source at prepare', async t => {
  const sha = checkout(t)
  const { prepare } = await import(new URL('../' + config.prepare, import.meta.url))
  t.mock.method(Date, 'now', () => Date.parse('2026-07-14T01:30Z'))
  t.mock.method(process, 'exit', () => { throw new Error('Deferred') })
  const run = gitHead => prepare({}, { env: process.env, nextRelease: { gitHead }, logger: console })
  assert.doesNotThrow(() => run(sha))
  assert.throws(() => run('other'), /different commit/)
})

test('a refused release never falls back to the newer main commit', async t => {
  const sha = checkout(t)
  const { publish } = await extension()
  git('tag', 'v2.5.0')
  const nextRelease = { gitTag: 'v2.5.0', gitHead: sha }
  t.mock.method(Date, 'now', () => Date.parse('2026-07-14T12:00Z'))
  for (const status of [403, 404]) {
    const calls = []
    const mock = t.mock.method(globalThis, 'fetch', async (url, options) => {
      if (options.method === 'POST') {
        calls.push(JSON.parse(options.body).target_commitish)
        return new Response(null, { status })
      }
      if (url.includes('/compare/')) return Response.json({ status: 'ahead', base_commit: { sha }, merge_base_commit: { sha } })
      return new Response(null, { status: 404 })
    })
    await assert.rejects(publish({}, { env: process.env, nextRelease, logger: console }), /workflow files.*retry/)
    assert.deepEqual(calls, [sha])
    mock.mock.restore()
  }
})
