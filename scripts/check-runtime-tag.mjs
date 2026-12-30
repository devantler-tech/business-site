// The shared release job calls prepare after generating notes, just before
// creating the tag. A scheduled job may have waited in the runner queue.
export function prepare (options, { env, nextRelease, logger }) {
  if (env.GITHUB_EVENT_NAME !== 'schedule') return
  if (!env.GITHUB_SHA || nextRelease.gitHead !== env.GITHUB_SHA) {
    throw new Error('The tag would point to a different commit than the one admitted.')
  }

  const time = new Intl.DateTimeFormat('en-GB', {
    timeZone: 'Europe/Copenhagen',
    hourCycle: 'h23',
    hour: '2-digit',
    minute: '2-digit'
  }).format(Date.now())
  if (time >= '03:00' && time < '05:30') {
    logger.log('Production backup in Copenhagen. A later poll will retry the release.')
    // Returning would let semantic-release create the tag. End this CLI run
    // successfully so the next poll still sees the entire unreleased range.
    process.exit(0)
  }
}
