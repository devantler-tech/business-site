import assert from 'node:assert/strict'
import test from 'node:test'
import { XMLParser, XMLValidator } from 'fast-xml-parser'
import { danishJournalFeed } from '../../src/data/danish-journal-feed.mjs'

test('the Danish feed is absent with no published Danish articles', () => {
  assert.equal(danishJournalFeed([]), null)
})

test('feed readers see the Danish summaries, publication times and permanent article URLs', () => {
  const posts = [
    { title: 'Hjemmesider & webapps', description: 'En løsning til dig, der vælger mellem "byg selv" og køb.', date: '2027-01-26T06:00:00.000Z', href: 'https://devantler.tech/da/blog/webapps/' },
    { title: 'Sådan får du et overblik', description: 'Overblik over <projektet> og dine ønsker.', date: '2027-01-19T06:00:00.000Z', href: 'https://devantler.tech/da/blog/overblik/' }
  ]
  const xml = danishJournalFeed(posts)
  assert.ok(xml)
  assert.equal(XMLValidator.validate(xml), true)

  const parser = new XMLParser({ ignoreAttributes: false, parseTagValue: false })
  const { rss } = parser.parse(xml)
  assert.equal(rss['@_version'], '2.0')
  assert.equal(rss['@_xmlns:atom'], 'http://www.w3.org/2005/Atom')
  const { channel } = rss
  assert.ok(channel.title)
  assert.ok(channel.description)
  assert.equal(channel.language, 'da')
  assert.equal(channel.link, 'https://devantler.tech/da/blog/')
  assert.deepEqual(channel['atom:link'], {
    '@_rel': 'self',
    '@_type': 'application/rss+xml',
    '@_href': 'https://devantler.tech/da/blog/rss.xml'
  })
  assert.deepEqual(channel.item, posts.map(post => ({
    title: post.title,
    description: post.description,
    link: post.href,
    guid: { '@_isPermaLink': 'true', '#text': post.href },
    pubDate: new Date(post.date).toUTCString()
  })))
})
