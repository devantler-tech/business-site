// The shared release job calls prepare after generating notes, just before
// creating the tag. A scheduled job may have waited in the runner queue.
export function prepare (options, { env, nextRelease }) {
  if (env.GITHUB_EVENT_NAME !== 'schedule') return
  if (!env.GITHUB_SHA || nextRelease.gitHead !== env.GITHUB_SHA) {
    throw new Error('The tag would point to a different commit than the one admitted.')
  }
}
