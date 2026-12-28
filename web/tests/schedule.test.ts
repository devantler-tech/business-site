import test from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { pathToFileURL } from 'node:url'
import { readJournal, scheduledMoments } from '../../src/data/journal.mjs'
import { isVisible, launchOffered, launchOfferEnds, openForProjectsFrom, parseMoment, siteMoment } from '../../src/data/schedule.mjs'

const post = (title: string, date: string, extra = ''): string => `---\ntitle: ${title}\ndate: ${date}\nexcerpt: A summary.\ndescription: A description.\nauthors: [devantler]\ntags: [Kubernetes]\ncover:\n  image: ../../../assets/editorial/journal-welcome.webp\n  alt: Illustration of a workshop\n${extra}---\n\nBody.\n`
const moment = '"2100-01-01T09:00:00+01:00"'

/** Run a check against a folder with these posts. */
function withPosts (posts: Record<string, string>, check: (folder: URL) => void): void {
  const dir = mkdtempSync(join(tmpdir(), 'journal-schedule-'))
  try {
    for (const [name, source] of Object.entries(posts)) writeFileSync(join(dir, `${name}.md`), source)
    check(pathToFileURL(`${dir}/`))
  } finally { rmSync(dir, { recursive: true, force: true }) }
}

test('a scheduled post is left out until its exact moment', () => {
  withPosts({ old: post('Old', '2026-01-01'), later: post('Later', '2100-01-01', `visibleFrom: ${moment}\n`) }, folder => {
    const titles = (at?: number): string[] => readJournal(folder, at).map(item => item.title)
    const from = Date.parse('2100-01-01T08:00:00Z')
    assert.deepEqual(titles(), ['Old'], 'a build made before its moment never shows it')
    assert.deepEqual(titles(from - 1), ['Old'])
    assert.deepEqual(titles(from), ['Later', 'Old'])
    assert.deepEqual(readJournal(folder, from).map(item => item.date), ['2100-01-01T08:00:00.000Z', '2026-01-01T00:00:00.000Z'], 'the feed and search data give the moment the post appears')
    const open = Date.parse(openForProjectsFrom)
    const ended = Date.parse(launchOfferEnds)
    const moments = (...times: number[]): string[] => times.map(time => new Date(time).toISOString().replace('.000Z', 'Z'))
    assert.deepEqual(scheduledMoments(folder, open - 1), moments(open, ended, from))
    assert.deepEqual(scheduledMoments(folder, open), moments(ended, from), 'a moment that has come is part of the ordinary site')
    assert.deepEqual(scheduledMoments(folder, from), [])
  })
})

test('a build made after the moment includes the post without any tidying up', () => {
  withPosts({ old: post('Old', '2026-01-01'), later: post('Later', '2026-01-02', 'visibleFrom: "2026-01-02T09:00:00+01:00"\n') }, folder => {
    assert.deepEqual(readJournal(folder, Date.parse('2026-01-02T08:00:00Z')).map(item => item.title), ['Later', 'Old'])
    assert.ok(Math.abs(siteMoment(undefined) - Date.now()) < 1000, 'an ordinary build shows the site as it is now')
  })
})

for (const [name, date, extra] of [
  ['a future date without a time', '2100-01-01', ''],
  ['an unquoted time', '2100-01-01', 'visibleFrom: 2100-01-01T09:00:00+01:00\n'],
  ['an empty time', '2100-01-01', 'visibleFrom:\n'],
  ['a time without an offset', '2100-01-01', 'visibleFrom: "2100-01-01T09:00:00"\n'],
  ['a day without a time', '2100-01-01', 'visibleFrom: "2100-01-01"\n'],
  ['words', '2100-01-01', 'visibleFrom: "New Year"\n'],
  ['another day than the publication date', '2100-01-01', 'visibleFrom: "2099-01-01T09:00:00+01:00"\n']
]) {
  test(`the build stops at ${name}`, () => {
    withPosts({ old: post('Old', '2026-01-01'), later: post('Later', date, extra) }, folder => {
      assert.throws(() => readJournal(folder), /visibleFrom/)
      assert.throws(() => scheduledMoments(folder), /visibleFrom/)
    })
  })
}

test('a moment must be a real date with its own offset', () => {
  assert.equal(parseMoment('2027-01-05T07:00:00+01:00', 'x'), Date.UTC(2027, 0, 5, 6))
  assert.equal(parseMoment('2028-02-29T00:00:00Z', 'x'), Date.UTC(2028, 1, 29))
  for (const value of ['2027-02-29T09:00:00Z', '2027-13-01T09:00:00Z', '2027-00-01T09:00:00Z', '2027-01-00T09:00:00Z', '2027-01-01T24:00:00Z', '2027-01-01T09:00:00+0100', undefined, 5]) assert.throws(() => parseMoment(value, 'x'), /x must be/)
  assert.throws(() => siteMoment('soon'), /PUBLIC_SITE_AT/)
  assert.equal(isVisible(openForProjectsFrom, Date.parse('2027-01-01T07:59:59Z')), false)
  assert.equal(isVisible(openForProjectsFrom, Date.parse('2027-01-01T08:00:00Z')), true)
  assert.equal(launchOffered(Date.parse('2027-03-31T21:59:59Z')), true, 'the last second of 31 March in Denmark')
  assert.equal(launchOffered(Date.parse('2027-03-31T22:00:00Z')), false)
})
