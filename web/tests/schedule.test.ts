import test from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { pathToFileURL } from 'node:url'
import { danishPosts, readJournal, scheduledMoments } from '../../src/data/journal.mjs'
import { coachPageFrom, isVisible, launchOffered, launchOfferEnds, netPricesFrom, openForProjectsFrom, parseMoment, siteMoment, websiteCheckFrom } from '../../src/data/schedule.mjs'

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
    const check = Date.parse(websiteCheckFrom)
    const coaches = Date.parse(coachPageFrom)
    const ended = Date.parse(launchOfferEnds)
    const moments = (...times: number[]): string[] => times.map(time => new Date(time).toISOString().replace('.000Z', 'Z'))
    assert.deepEqual(scheduledMoments(folder, open - 1), moments(open, check, coaches, ended, from))
    assert.deepEqual(scheduledMoments(folder, open), moments(check, coaches, ended, from), 'a moment that has come is part of the ordinary site')
    assert.deepEqual(scheduledMoments(folder, from), [])
  })
})

test('a build made after the moment includes the post without any tidying up', () => {
  withPosts({ old: post('Old', '2026-01-01'), later: post('Later', '2026-01-02', 'visibleFrom: "2026-01-02T09:00:00+01:00"\n') }, folder => {
    assert.deepEqual(readJournal(folder, Date.parse('2026-01-02T08:00:00Z')).map(item => item.title), ['Later', 'Old'])
    assert.ok(Math.abs(siteMoment(undefined) - Date.now()) < 1000, 'an ordinary build shows the site as it is now')
  })
})

/** Run a check against a folder of Danish versions and the English posts they belong to. */
function withDanish (danish: Record<string, string>, english: Record<string, string>, check: (danish: URL, english: URL) => void): void {
  withPosts(danish, folder => withPosts(english, posts => check(folder, posts)))
}
const danishPost = (extra = ''): string => `---\ntitle: Senere\ndescription: En beskrivelse.\ncoverAlt: Illustration af en løsning\n${extra}---\n\nTekst.\n`

test('a Danish version appears together with its English post', () => {
  withDanish({ later: danishPost() }, { later: post('Later', '2100-01-01', `visibleFrom: ${moment}\n`) }, (danish, english) => {
    const from = Date.parse('2100-01-01T08:00:00Z')
    assert.deepEqual(danishPosts(from - 1, danish, english), [])
    const [version, ...others] = danishPosts(from, danish, english)
    const [original] = readJournal(english, from)
    assert.equal(others.length, 0)
    assert.deepEqual([version.title, version.href, version.dateLabel], ['Senere', 'https://devantler.tech/da/blog/later/', '1. jan. 2100'])
    assert.deepEqual([version.date, version.cover, version.authors], [original.date, original.cover, original.authors])
  })
})

test('the newest Danish version comes first', () => {
  const titled = (title: string): string => danishPost().replace('Senere', title)
  withDanish({ a: titled('Old'), b: titled('New') }, { a: post('Old', '2026-01-01'), b: post('New', '2026-01-02') }, (danish, english) => {
    assert.deepEqual(danishPosts(Date.parse('2026-02-01T00:00:00Z'), danish, english).map(item => item.title), ['New', 'Old'])
  })
})

test('the build stops at a Danish version that does not follow an English post', () => {
  const english = { old: post('Old', '2026-01-01'), unfinished: post('Unfinished', '2026-01-01', 'draft: true\n') }
  const reject = (danish: Record<string, string>, failure: RegExp): void => withDanish(danish, english, (folder, posts) => assert.throws(() => danishPosts(undefined, folder, posts), failure))
  reject({ missing: danishPost() }, /Danish Journal missing: the English post is missing or a draft/)
  reject({ unfinished: danishPost() }, /Danish Journal unfinished: the English post is missing or a draft/)
  reject({ old: danishPost('visibleFrom: "2026-01-01T09:00:00+01:00"\n') }, /visibleFrom comes from the English post/)
  reject({ old: '---\ntitle: Uden resten\n---\n\nTekst.\n' }, /Danish cover text must be nonempty text/)
  reject({ old: 'Tekst uden oplysninger.\n' }, /malformed YAML/)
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
  assert.equal(isVisible(openForProjectsFrom, Date.parse('2027-01-14T15:59:59Z')), false)
  assert.equal(isVisible(openForProjectsFrom, Date.parse('2027-01-14T16:00:00Z')), true)
  assert.equal(isVisible(netPricesFrom, Date.parse('2027-01-26T05:59:59Z')), false, 'the prices without VAT wait for the readings of 20 and 22 January')
  assert.equal(isVisible(netPricesFrom, Date.parse('2027-01-26T06:00:00Z')), true)
  assert.equal(launchOffered(Date.parse('2027-03-31T21:59:59Z')), true, 'the last second of 31 March in Denmark')
  assert.equal(launchOffered(Date.parse('2027-03-31T22:00:00Z')), false)
})
