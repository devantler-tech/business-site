import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { legalPage, type LegalPage } from '../../src/components/business/legal-copy.ts'
import { consentStorageKey, statisticsConsentCopy, statisticsEvent, statisticsEvents, statisticsRetentionMonths, trackerAttributes, visitorStatisticsNotice } from '../../src/components/business/visitor-statistics.ts'

const paragraphs = (page: LegalPage): string[] => page.sections.flatMap(section => section.blocks.filter((block): block is string => typeof block === 'string'))
const controller = readFileSync(new URL('../../src/components/business/statistics-consent.js', import.meta.url), 'utf8')

void test('click events add no attributes while statistics are off', () => {
  assert.deepEqual(statisticsEvent(false, statisticsEvents.offer, { offer: 'website' }), {})
  assert.deepEqual(statisticsEvent(true, statisticsEvents.offer, { offer: 'website' }),
    { 'data-umami-event': 'contact-offer', 'data-umami-event-offer': 'website' })
})

void test('the tracker counts only devantler.tech, honours Do Not Track and sends no query or fragment', () => {
  assert.equal(new URL(trackerAttributes.src).origin, 'https://analytics.platform.devantler.tech')
  assert.equal(trackerAttributes['data-domains'], 'devantler.tech')
  for (const setting of ['data-do-not-track', 'data-exclude-search', 'data-exclude-hash'] as const) assert.equal(trackerAttributes[setting], 'true')
})

void test('the question offers two equal answers in both languages', () => {
  assert.deepEqual([statisticsConsentCopy.en.yes, statisticsConsentCopy.en.no], ['Yes', 'No'])
  assert.deepEqual([statisticsConsentCopy.da.yes, statisticsConsentCopy.da.no], ['Ja', 'Nej'])
})

void test('the controller remembers only the answer, under the declared name and period', () => {
  assert.match(controller, new RegExp(`^  const key = '${consentStorageKey}'$`, 'm'))
  assert.match(controller, new RegExp(`^  const months = ${statisticsRetentionMonths}$`, 'm'))
  assert.doesNotMatch(controller, /fetch\(|sendBeacon|XMLHttpRequest|document\.cookie|https?:\/\//, 'the controller itself sends nothing and names no host')
})

void test('the privacy notice describes consent-based statistics exactly when they run', () => {
  for (const locale of ['en', 'da'] as const) {
    const notice = visitorStatisticsNotice[locale]
    const expected: string[] = [notice.storage, ...notice.section.blocks]
    for (const portal of [false, true]) {
      const off = legalPage('privacy', locale, portal, false, false)
      const on = legalPage('privacy', locale, portal, false, true)
      for (const paragraph of expected) {
        assert.ok(!paragraphs(off).includes(paragraph), `${locale}: unreleased statistics text leaked`)
        assert.ok(paragraphs(on).includes(paragraph), `${locale}: released statistics are described`)
      }
      assert.deepEqual(paragraphs(on).filter(paragraph => !expected.includes(paragraph)), paragraphs(off), `${locale}: statistics only add to the notice`)
      const titles = on.sections.map(section => section.title)
      assert.equal(titles[titles.indexOf(locale === 'da' ? 'Når du besøger hjemmesiden' : 'Visiting the website') + 1], notice.section.title, `${locale}: the statistics section follows the visiting section`)
    }
    const cookies = legalPage('privacy', locale, false, false, true).sections.find(section => section.blocks.includes(notice.storage))
    assert.equal(cookies?.title, locale === 'da' ? 'Cookies og lagring på din enhed' : 'Cookies and storage on your device')
    const text = notice.section.blocks.join(' ')
    assert.match(text, locale === 'da' ? /dit samtykke \(databeskyttelsesforordningens artikel 6, stk\. 1, litra a\)/ : /your consent \(GDPR Article 6\(1\)\(a\)\)/)
    assert.match(text, new RegExp(`${statisticsRetentionMonths} (?:months|måneder)`))
    assert.match(text, locale === 'da' ? /aktive database hver dag.*30-dages opbevaringspolitik/ : /live database each day.*30-day retention policy/)
    assert.match(text, locale === 'da' ? /trække dit samtykke tilbage/ : /withdraw your consent/)
    assert.doesNotMatch(text, /legitimate interest|legitime interesse/, `${locale}: consent, not legitimate interest, is the basis`)
    assert.ok(notice.storage.includes(consentStorageKey) && notice.storage.includes(`${statisticsRetentionMonths}`), `${locale}: the stored answer is named with its period`)
  }
})

// The controller against a minimal page: the banner, the two answers, the footer link and the
// inert tracker template. The built page is checked in a browser by check-statistics-consent-browser.mjs.
type Listener = (event: { preventDefault: () => void }) => void

interface FakeElement {
  attributes: Array<{ name: string, value: string }>
  dataset: Record<string, string>
  hidden: boolean
  listeners: Record<string, Listener>
  addEventListener: (type: string, listener: Listener) => void
  setAttribute: (name: string, value: string) => void
  focus: () => void
  querySelector: (selector: string) => FakeElement | null
  querySelectorAll: (selector: string) => FakeElement[]
}

interface StoredAnswer {
  answer: string
  answeredOn: string
}

interface FakePage {
  started: FakeElement[]
  banner: FakeElement
  scroll: (to?: number) => void
  answer: () => unknown
  body: { url: string }
  payload: () => object | false | undefined
  reloads: () => number
  yes: () => void
  no: () => void
  answerElsewhere: (answer: string) => Map<string, string>
  close: () => void
  reopen: () => void
}

function page (stored?: string, restrictions: { asks?: boolean, rejectReads?: boolean, rejectWrites?: boolean, rejectRemoval?: boolean, doNotTrack?: string } = {}, session = new Map<string, string>()): FakePage {
  const storage = new Map<string, string>(stored === undefined ? [] : [[consentStorageKey, stored]])
  const element = (dataset: Record<string, string> = {}, attributes: Record<string, string> = {}): FakeElement => ({
    attributes: Object.entries(attributes).map(([name, value]) => ({ name, value })),
    dataset,
    hidden: true,
    listeners: {},
    addEventListener (type, listener) {
      this.listeners[type] = listener
    },
    setAttribute (name, value) {
      this.attributes.push({ name, value })
    },
    focus () {},
    querySelector: () => null,
    querySelectorAll: () => []
  })
  const source = element({}, { defer: '', ...trackerAttributes })
  const yes = element({ statisticsChoice: 'yes' })
  const no = element({ statisticsChoice: 'no' })
  const banner = element({ statisticsConsent: 'banner', ...(restrictions.asks === false ? {} : { statisticsAsk: '' }) })
  const dismiss = element()
  banner.querySelector = selector => selector === '[data-statistics-close]' ? dismiss : null
  const settings = element()
  const started: FakeElement[] = []
  let reloads = 0
  const selected: Record<string, FakeElement[]> = {
    '[data-statistics-choice]': [yes, no],
    '[data-statistics-settings]': [settings],
    '[data-statistics-consent]': [banner],
    '[data-statistics-consent="banner"]': [banner]
  }
  const document = {
    readyState: 'complete',
    head: { append: (node: FakeElement) => started.push(node) },
    createElement: () => element(),
    addEventListener () {},
    querySelector: (selector: string) => selector === 'template[data-statistics-tracker]' ? { content: { querySelector: () => source } } : selected[selector]?.[0] ?? null,
    querySelectorAll: (selector: string) => selected[selector] ?? []
  }
  const scrolling = new Set<() => void>()
  const window = {
    innerHeight: 800,
    scrollY: 0,
    addEventListener: (_: string, listener: () => void) => scrolling.add(listener),
    removeEventListener: (_: string, listener: () => void) => scrolling.delete(listener),
    navigator: { doNotTrack: restrictions.doNotTrack },
    sessionStorage: {
      getItem: (key: string) => session.get(key) ?? null,
      setItem: (key: string, value: string) => session.set(key, value),
      removeItem: (key: string) => session.delete(key)
    },
    localStorage: {
      getItem (key: string) {
        if (restrictions.rejectReads ?? false) throw new Error('Read refused')
        return storage.get(key) ?? null
      },
      setItem (key: string, value: string) {
        if (restrictions.rejectWrites ?? false) throw new Error('Write refused')
        storage.set(key, value)
      },
      removeItem (key: string) {
        if (restrictions.rejectRemoval ?? false) throw new Error('Removal refused')
        storage.delete(key)
      }
    },
    location: {
      reload: () => {
        reloads++
      }
    },
    devantlerStatisticsBeforeSend: undefined as ((type: string, payload: object) => object | false) | undefined
  }
  vm.runInNewContext(controller, { window, document })
  const click = (target: FakeElement): void => target.listeners.click({ preventDefault () {} })
  const answer = (): unknown => {
    const value = storage.get(consentStorageKey)
    return value === undefined ? undefined : JSON.parse(value) as unknown
  }
  const body = { url: '/' }
  const payload = (): object | false | undefined => window.devantlerStatisticsBeforeSend?.('event', body)
  const scroll = (to = 800): void => {
    window.scrollY = to
    for (const listener of [...scrolling]) listener()
  }
  return {
    started,
    banner,
    scroll,
    answer,
    body,
    payload,
    reloads: () => reloads,
    yes: () => click(yes),
    no: () => click(no),
    answerElsewhere: (answer: string) => storage.set(consentStorageKey, JSON.stringify({ answer, answeredOn: today() })),
    close: () => click(dismiss),
    reopen: () => click(settings)
  }
}
const today = (): string => new Date().toISOString().slice(0, 10)
const monthsAgo = (months: number): string => {
  const date = new Date()
  date.setUTCMonth(date.getUTCMonth() - months)
  return date.toISOString().slice(0, 10)
}
const tracker = (node: FakeElement): Record<string, string> => Object.fromEntries(node.attributes.map(({ name, value }) => [name, value]))

void test('nothing loads before a yes, and a yes loads the reviewed tracker once', () => {
  const visit = page()
  assert.equal(visit.started.length, 0, 'no tracker before an answer')
  assert.equal(visit.payload(), false, 'nothing can be sent before an answer')
  assert.equal(visit.banner.hidden, true, 'nothing covers the page on arrival')
  visit.scroll(799)
  assert.equal(visit.banner.hidden, true, 'nor before one screen down')
  visit.scroll()
  assert.equal(visit.banner.hidden, false, 'a visitor who has not answered is then asked')
  visit.yes()
  visit.yes()
  assert.equal(visit.started.length, 1, 'a yes starts the tracker once')
  assert.deepEqual(tracker(visit.started[0]), { defer: '', ...trackerAttributes })
  assert.deepEqual(visit.answer(), { answer: 'yes', answeredOn: today() }, 'only the answer and its day are stored')
  assert.equal(visit.banner.hidden, true)
  const next = page(JSON.stringify(visit.answer()))
  assert.equal(next.started.length, 1, 'the next page counts without asking again')
  assert.equal(next.banner.hidden, true)
})

void test('a no loads nothing, now or on the next page', () => {
  const visit = page()
  visit.no()
  assert.equal(visit.started.length, 0)
  assert.equal(visit.reloads(), 0, 'nothing was running, so nothing needs stopping')
  assert.deepEqual(visit.answer(), { answer: 'no', answeredOn: today() })
  assert.equal(visit.banner.hidden, true)
  const next = page(JSON.stringify(visit.answer()))
  assert.equal(next.started.length, 0)
  assert.equal(next.banner.hidden, true, 'a no is not asked again on every page')
})

void test('until asking is released the question opens only from the footer, and closing it answers nothing', () => {
  const visit = page(undefined, { asks: false })
  visit.scroll()
  assert.equal(visit.banner.hidden, true, 'scrolling asks nothing')
  visit.reopen()
  assert.equal(visit.banner.hidden, false)
  visit.close()
  assert.equal(visit.banner.hidden, true)
  assert.equal(visit.answer(), undefined)
  visit.reopen()
  visit.yes()
  assert.equal(visit.started.length, 1, 'a yes from the footer still counts')
})

void test('the privacy notice says that pages ask only once they do', () => {
  for (const locale of ['en', 'da'] as const) {
    const { storage, storageWhenAsked } = visitorStatisticsNotice[locale]
    const latent = legalPage('privacy', locale, true, true, true)
    const asking = legalPage('privacy', locale, true, true, true, true)
    assert.ok(paragraphs(latent).includes(storage) && !paragraphs(latent).includes(storageWhenAsked))
    assert.ok(paragraphs(asking).includes(storageWhenAsked) && !paragraphs(asking).includes(storage))
    assert.deepEqual(paragraphs(asking).filter(paragraph => paragraph !== storageWhenAsked), paragraphs(latent).filter(paragraph => paragraph !== storage), `${locale}: nothing else changes`)
    assert.deepEqual(legalPage('privacy', locale, true, true, false, true), legalPage('privacy', locale, true, true, false), `${locale}: without statistics there is nothing to ask`)
    assert.ok(storageWhenAsked.includes(consentStorageKey) && storageWhenAsked.includes(`${statisticsRetentionMonths}`))
  }
})

void test('closing the question counts as a no and is not asked again', () => {
  const visit = page()
  visit.scroll()
  visit.close()
  assert.equal(visit.started.length, 0)
  assert.deepEqual(visit.answer(), { answer: 'no', answeredOn: today() })
  assert.equal(visit.banner.hidden, true)
  visit.scroll(1600)
  assert.equal(visit.banner.hidden, true, 'the same page does not ask twice')
  const next = page(JSON.stringify(visit.answer()))
  next.scroll()
  assert.equal(next.banner.hidden, true, 'nor does the next page')
})

void test('closing a question left open keeps an answer given in another tab', () => {
  const visit = page()
  visit.scroll()
  visit.answerElsewhere('yes')
  visit.close()
  assert.equal((visit.answer() as StoredAnswer).answer, 'yes')
  assert.equal(visit.banner.hidden, true)
})

void test('an answer given from the footer first is not asked for again on the page', () => {
  const visit = page(undefined, { rejectWrites: true })
  visit.reopen()
  visit.yes()
  visit.scroll()
  assert.equal(visit.banner.hidden, true)
  assert.equal(visit.payload(), visit.body, 'the yes still holds for this page')
})

void test('closing the reopened settings keeps the earlier answer', () => {
  for (const answer of ['yes', 'no']) {
    const visit = page(JSON.stringify({ answer, answeredOn: today() }))
    visit.scroll()
    assert.equal(visit.banner.hidden, true, `${answer}: not asked again`)
    visit.reopen()
    assert.equal(visit.banner.hidden, false, 'the question opens from the footer')
    visit.close()
    assert.equal(visit.banner.hidden, true)
    assert.equal((visit.answer() as StoredAnswer).answer, answer)
    assert.equal(visit.reloads(), 0)
  }
})

void test('a visitor is not asked when the answer could not count or be remembered', () => {
  for (const [reason, restrictions] of [['Do Not Track already answers', { doNotTrack: '1' }], ['blocked storage would repeat the question on every page', { rejectReads: true }],
    ['so would storage that cannot be written', { rejectWrites: true }]] as const) {
    const visit = page(undefined, restrictions)
    visit.scroll()
    assert.equal(visit.banner.hidden, true, reason)
    assert.equal(visit.answer(), undefined)
  }
})

void test('withdrawing from the footer link stops a running tracker at once', () => {
  const visit = page(JSON.stringify({ answer: 'yes', answeredOn: today() }))
  assert.equal(visit.started.length, 1)
  visit.reopen()
  assert.equal(visit.banner.hidden, false, 'the footer link reopens the question')
  visit.no()
  assert.equal(visit.reloads(), 1, 'the page reloads without the tracker')
  assert.equal((visit.answer() as StoredAnswer).answer, 'no')
  assert.equal(page(JSON.stringify(visit.answer())).started.length, 0)
})

void test('withdrawal stops a running tracker when saving a no fails', () => {
  const rememberedYes = JSON.stringify({ answer: 'yes', answeredOn: today() })
  const restrictions = { rejectWrites: false }
  const visit = page(rememberedYes, restrictions)
  assert.equal(visit.started.length, 1)
  assert.equal(visit.payload(), visit.body, 'the running tracker can send while consent is valid')

  restrictions.rejectWrites = true
  visit.no()
  assert.equal(visit.reloads(), 0, 'a rejected withdrawal write never reloads the tracker')
  assert.equal(visit.payload(), false, 'the running tracker can no longer send')
  assert.equal(visit.answer(), undefined, 'the previous yes is cleared if possible')
  assert.equal(page().started.length, 0)
})

void test('Do Not Track prevents the tracker from loading even with explicit consent', () => {
  const rememberedYes = JSON.stringify({ answer: 'yes', answeredOn: today() })
  const visit = page(rememberedYes, { doNotTrack: '1' })
  assert.equal(visit.started.length, 0)
  visit.yes()
  assert.equal(visit.started.length, 0)
  assert.equal(visit.payload(), false)
})

void test('when storage becomes read-only, withdrawal stops this page and the old yes is not restored', () => {
  const rememberedYes = JSON.stringify({ answer: 'yes', answeredOn: today() })
  const restrictions = { rejectWrites: false, rejectRemoval: false }
  const visit = page(rememberedYes, restrictions)
  assert.equal(visit.started.length, 1)

  restrictions.rejectWrites = true
  restrictions.rejectRemoval = true
  visit.no()
  assert.equal(visit.reloads(), 0)
  assert.equal(visit.payload(), false)
  const next = page(JSON.stringify(visit.answer()), restrictions)
  assert.equal(next.started.length, 0, 'a later page cannot rely on the old yes')
  assert.equal(next.banner.hidden, true)
})

void test('a refusal remains effective when storage becomes writable again in the same tab', () => {
  const rememberedYes = JSON.stringify({ answer: 'yes', answeredOn: today() })
  const restrictions = { rejectWrites: false, rejectRemoval: false }
  const session = new Map<string, string>()
  const visit = page(rememberedYes, restrictions, session)
  assert.equal(visit.started.length, 1)

  restrictions.rejectWrites = true
  restrictions.rejectRemoval = true
  visit.no()
  assert.equal(visit.payload(), false)
  assert.equal((visit.answer() as StoredAnswer).answer, 'yes', 'the old answer could not be removed')

  const next = page(rememberedYes, {}, session)
  assert.equal(next.started.length, 0, 'writable storage must not restore the old opt-in')
  assert.equal((next.answer() as StoredAnswer).answer, 'no', 'the old answer is repaired when storage recovers')
  next.reopen()
  next.yes()
  assert.equal(next.started.length, 1, 'a fresh explicit consent can enable the tracker')
})

void test('an expired, malformed or future answer starts no tracker and is asked for again', () => {
  for (const stored of [JSON.stringify({ answer: 'yes', answeredOn: monthsAgo(statisticsRetentionMonths) }), JSON.stringify({ answer: 'yes', answeredOn: '2999-01-01' }),
    JSON.stringify({ answer: 'maybe', answeredOn: today() }), JSON.stringify({ answer: 'yes' }), 'yes', '{']) {
    const visit = page(stored)
    assert.equal(visit.started.length, 0, `${stored}: no tracker`)
    visit.scroll()
    assert.equal(visit.banner.hidden, false, `${stored}: asked again`)
  }
  const recent = page(JSON.stringify({ answer: 'yes', answeredOn: monthsAgo(statisticsRetentionMonths - 1) }))
  assert.equal(recent.started.length, 1, 'an answer within the period still counts')
})
