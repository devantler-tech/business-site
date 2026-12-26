// Visitor statistics only after an explicit yes (visitor-statistics.ts). This controller loads
// nothing and sends nothing by itself. The footer opens the question. Only when the page allows it
// (data-statistics-ask, FEATURE_STATISTICS_QUESTION) does it also ask a visitor who has not answered
// and has scrolled one screen down; Yes, No and Close all end that question, and Close counts as a no.
// Before a yes the tracker element stays inert in its
// <template>; after a yes it is copied into the page. A saved withdrawal reloads the page.
// The tracker checks consent again before every send, including when a withdrawal cannot be saved.
(() => {
  // Kept equal to consentStorageKey and statisticsRetentionMonths by a test.
  const key = 'devantler-statistics-consent'
  const tabKey = 'devantler-statistics-withdrawn'
  const probeKey = `${key}-test`
  const months = 12
  const answers = ['yes', 'no']

  /** The remembered answer, or null when there is none, it is malformed or it is older than allowed. */
  const read = () => {
    let stored = null
    try { stored = JSON.parse(window.localStorage.getItem(key) ?? 'null') } catch { return null }
    if (!stored || !answers.includes(stored.answer) || typeof stored.answeredOn !== 'string' || !/^\d{4}-\d{2}-\d{2}$/.test(stored.answeredOn)) return null
    const answered = new Date(`${stored.answeredOn}T00:00:00Z`)
    const expires = new Date(answered)
    expires.setUTCMonth(expires.getUTCMonth() + months)
    if (Number.isNaN(answered.getTime()) || answered.getTime() > Date.now() || expires.getTime() <= Date.now()) {
      try { window.localStorage.removeItem(key) } catch { /* Storage may be disabled. */ }
      return null
    }
    return { answer: stored.answer, answeredOn: stored.answeredOn }
  }

  const save = (answer) => {
    try { window.localStorage.setItem(key, JSON.stringify(answer)); return true } catch { return false }
  }
  const tabRefused = () => {
    try { return window.sessionStorage.getItem(tabKey) === 'yes' } catch { return false }
  }
  const setTabRefusal = (refused) => {
    try {
      if (refused) window.sessionStorage.setItem(tabKey, 'yes')
      else if (tabRefused()) window.sessionStorage.removeItem(tabKey)
    } catch { /* The in-page refusal still applies. */ }
  }

  // When storage is unavailable an explicit answer lasts for this page only. A remembered yes
  // also needs writable storage so a later page cannot revive an opt-in the browser could not clear.
  let inPage = null
  let canRestoreYes = false
  const currentAnswer = () => {
    if (inPage !== null) return inPage
    if (tabRefused()) return 'no'
    const saved = read()?.answer ?? null
    return saved === 'yes' && !canRestoreYes ? null : saved
  }
  const remember = (answer) => {
    inPage = answer
    const saved = save({ answer, answeredOn: new Date().toISOString().slice(0, 10) })
    canRestoreYes = saved && answer === 'yes'
    let cleared = saved
    if (!saved && answer === 'no') {
      try {
        window.localStorage.removeItem(key)
        cleared = true
      } catch { /* Preserve the refusal across navigation in this tab when possible. */ }
    }
    setTabRefusal(answer === 'no' && !cleared)
    if (saved && !tabRefused()) inPage = null
    return saved
  }
  const doNotTrack = () => [window.navigator?.doNotTrack, window.doNotTrack].some(value => value === '1' || value === 'yes')
  const canSend = () => currentAnswer() === 'yes' && !doNotTrack()
  window.devantlerStatisticsBeforeSend = (_, payload) => canSend() ? payload : false

  let running = false
  const start = () => {
    if (running || !canSend()) return
    const element = document.querySelector('template[data-statistics-tracker]')?.content.querySelector('script')
    if (!element) return
    const tracker = document.createElement('script')
    for (const { name, value } of element.attributes) tracker.setAttribute(name, value)
    document.head.append(tracker)
    running = true
  }

  // Ask only when a yes would count and the answer can be saved; otherwise every page would ask.
  const unanswered = () => {
    if (inPage !== null || doNotTrack() || tabRefused() || read() !== null) return false
    try {
      window.localStorage.getItem(key)
      window.localStorage.setItem(probeKey, '')
      window.localStorage.removeItem(probeKey)
      return true
    } catch { return false }
  }

  let asking = false
  let opener = null
  const show = () => {
    const answer = currentAnswer()
    const statusKey = answer === 'yes' && doNotTrack() ? 'dnt' : answer ?? 'none'
    for (const panel of document.querySelectorAll('[data-statistics-consent]')) {
      panel.hidden = panel.dataset.statisticsConsent === 'banner' && !opener && !asking
      for (const status of panel.querySelectorAll('[data-statistics-status]')) status.hidden = status.dataset.statisticsStatus !== statusKey
    }
  }
  const close = () => {
    const link = opener
    opener = null
    asking = false
    show()
    link?.focus()
  }
  const choose = (answer) => {
    const saved = remember(answer)
    if (answer === 'yes') start()
    else if (running && saved) { window.location.reload(); return }
    close()
  }

  // An answer given in another tab since the question appeared stays as it is.
  const dismiss = () => {
    if (asking && unanswered()) choose('no')
    else close()
  }

  // The tracker template is in the body, so start only once the page is parsed.
  const bind = () => {
    const saved = read()
    if (saved?.answer === 'yes') {
      if (tabRefused()) remember('no')
      else if (save(saved)) {
        canRestoreYes = true
        start()
      }
    }
    for (const button of document.querySelectorAll('[data-statistics-choice]')) {
      button.addEventListener('click', () => choose(button.dataset.statisticsChoice === 'yes' ? 'yes' : 'no'))
    }
    const banner = document.querySelector('[data-statistics-consent="banner"]')
    banner?.querySelector('[data-statistics-close]')?.addEventListener('click', dismiss)
    banner?.addEventListener('keydown', (event) => {
      if (event.key === 'Escape') dismiss()
    })
    for (const link of document.querySelectorAll('[data-statistics-settings]')) {
      // Without this controller, or on the privacy page itself, the link opens the privacy settings.
      if (!banner) continue
      link.addEventListener('click', (event) => {
        event.preventDefault()
        opener = link
        show()
        banner.focus()
      })
    }
    // Ask one screen down, so the question never covers the contact button a visitor arrives at.
    // Focus stays where it is, so a visitor who is reading or typing is not interrupted.
    const ask = () => {
      if (window.scrollY < window.innerHeight) return
      window.removeEventListener('scroll', ask)
      asking = unanswered()
      show()
    }
    if (banner?.dataset.statisticsAsk !== undefined) {
      window.addEventListener('scroll', ask, { passive: true })
      ask()
    }
    show()
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', bind, { once: true })
  else bind()
})()
