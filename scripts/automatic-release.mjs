import { execFileSync } from 'node:child_process'
import { mkdtempSync } from 'node:fs'
import { join } from 'node:path'
import { prepare } from './check-runtime-tag.mjs'

// cspell:words commitish
const repo = 'devantler-tech/business-site'
const env = process.env
const source = env.GITHUB_SHA
const git = (...args) => execFileSync('git', args, { encoding: 'utf8' }).trim()

function automatic () {
  if (env.GITHUB_EVENT_NAME !== 'schedule') return {}
  if (env.GITHUB_ACTIONS !== 'true' || env.GITHUB_REPOSITORY !== repo || env.GITHUB_REF !== 'refs/heads/main' ||
      env.GITHUB_WORKFLOW_REF !== `${repo}/.github/workflows/auto-release-runtime.yaml@refs/heads/main` ||
      !env.GITHUB_TOKEN || !/^[0-9a-f]{40}$/.test(source) ||
      git('rev-parse', 'HEAD') !== source || git('rev-parse', 'refs/heads/main') !== source) {
    throw new Error('Expected the automatic release caller and its admitted main checkout.')
  }

  // semantic-release probes HEAD:main before any plugin runs. A later merge
  // would turn that probe into a successful no-op. Give Git a private copy of
  // the admitted main and its tags. Only the Releases API writes to GitHub.
  const mirror = mkdtempSync(join(env.RUNNER_TEMP, 'release-'))
  const repositoryUrl = `release://github.com/${repo}.git`
  env.GIT_ALLOW_PROTOCOL = 'file'
  git('clone', '--quiet', '--bare', '--single-branch', '--branch', 'main', '.', mirror)
  git('config', '--local', `url.${mirror}.insteadOf`, repositoryUrl)
  return { repositoryUrl, publish, addChannel: [] }
}

async function api (path, body) {
  const response = await fetch(`https://api.github.com/repos/${repo}/${path}`, {
    method: body ? 'POST' : 'GET',
    headers: { Authorization: `Bearer ${env.GITHUB_TOKEN}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    redirect: 'error',
    signal: AbortSignal.timeout(30000)
  })
  if (response.status === 404 && path.startsWith('git/ref/tags/')) return
  if (body && [403, 404].includes(response.status)) {
    throw new Error(`GitHub refused to release ${source} (HTTP ${response.status}). ` +
      'Check whether workflow files changed on main. The next poll will retry after fresh admission.')
  }
  if (response.status !== (body ? 201 : 200)) throw new Error(`Release request failed for ${path} (HTTP ${response.status}).`)
  return response.json()
}

async function publish (options, context) {
  const { gitTag: tag, gitHead, notes } = context.nextRelease
  if (!/^v(0|[1-9]\d{0,14})(\.(0|[1-9]\d{0,14})){2}$/.test(tag) ||
      gitHead !== source || git('rev-parse', 'HEAD') !== source || git('rev-parse', 'refs/tags/' + tag) !== source) {
    throw new Error('Expected a stable version of the admitted commit.')
  }
  const comparison = await api(`compare/${source}...main?per_page=1`)
  if (!['ahead', 'identical'].includes(comparison.status) ||
      comparison.base_commit?.sha !== source || comparison.merge_base_commit?.sha !== source) {
    throw new Error('The admitted commit is no longer on main.')
  }

  // GitHub ignores target_commitish if a tag already exists. Never adopt a
  // different commit or move a tag. Check the actual ref again after creation.
  const ref = `git/ref/tags/${tag}`
  function exact (value) {
    return value?.ref === `refs/tags/${tag}` && value.object?.type === 'commit' && value.object.sha === source
  }
  const existing = await api(ref)
  if (existing !== undefined && !exact(existing)) throw new Error(`Conflicting release tag ${tag}.`)
  prepare(options, context)
  const release = existing ? await api(`releases/tags/${tag}`) : await api('releases', {
    tag_name: tag, target_commitish: source, name: tag, body: notes, draft: false, prerelease: false
  })
  if (release.tag_name !== tag || release.draft !== false || release.prerelease !== false ||
      !release.published_at || ![185060876, 296234498].includes(release.author?.id) || !exact(await api(ref))) {
    throw new Error(`Could not confirm a published ${tag} for the admitted commit.`)
  }
  return { name: 'GitHub release', url: release.html_url, id: release.id }
}

export default automatic()
