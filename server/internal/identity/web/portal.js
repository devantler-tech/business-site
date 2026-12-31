// cspell:words assistent Chatten afsendelsen

/* global localStorage */

const theme = document.querySelector('#theme')
if (theme) {
  const apply = (value) => {
    document.documentElement.dataset.theme = value
  }
  let value = 'auto'
  try { value = localStorage.getItem('starlight-theme') || 'auto' } catch {}
  if (!['auto', 'light', 'dark'].includes(value)) value = 'auto'
  theme.value = value
  apply(value)
  theme.addEventListener('change', () => {
    apply(theme.value)
    try { localStorage.setItem('starlight-theme', theme.value) } catch {}
  })
}

const menu = document.querySelector('.workspace-toggle')
if (menu) {
  document.addEventListener('keydown', (event) => {
    if (event.key !== 'Escape' || !menu.open || !menu.getClientRects().length) return
    menu.open = false
    menu.querySelector('summary').focus()
  })
}

// Count Unicode code points like Go and PostgreSQL, not UTF-16 storage units.
// The server remains authoritative, including when JavaScript is unavailable.
function requestCharacterError (value, limit, lang) {
  if (Array.from(value).length <= limit) return ''
  return lang === 'da' ? `Brug højst ${limit} tegn.` : `Use up to ${limit} characters.`
}

for (const field of document.querySelectorAll('[data-character-limit]')) {
  const check = () => field.setCustomValidity(requestCharacterError(field.value, Number(field.dataset.characterLimit), document.documentElement.lang))
  field.addEventListener('input', check)
  check()
}

// cspell:words mailudbyder
// Browsers explain letters such as "ø" before the @ in technical words, or not at all.
// The server remains authoritative and gives the same answer.
function emailLetterError (value, lang) {
  if (!/[^ -~][^@]*@/.test(value)) return ''
  return lang === 'da'
    ? 'Vi kan ikke sende til en adresse med bogstaver som æ, ø eller å før @. Brug en anden adresse, eller bed din mailudbyder om en uden dem.'
    : 'We can’t send email to an address with letters such as æ, ø or å before the @. Use another address, or ask your email provider for one without them.'
}

// cspell:words gamil gmai gmaill gmal gmial gnail hotmai hotmal hotmial hotnail iclod iclould icoud mente outllook outlok outloook yaho yahooo
// Only misspellings that belong to no mail service people use here. An exact list
// never questions a correct address that merely looks unusual.
const misspelledMailDomains = {
  'gmail.com': ['gmial.com', 'gmal.com', 'gmai.com', 'gamil.com', 'gnail.com', 'gmaill.com', 'gmail.con', 'gmail.cm', 'gmail.dk'],
  'hotmail.com': ['hotmial.com', 'hotmal.com', 'hotmai.com', 'hotnail.com', 'hotmail.con'],
  'outlook.com': ['outlok.com', 'outloook.com', 'outllook.com', 'outlook.con'],
  'icloud.com': ['iclod.com', 'icoud.com', 'iclould.com', 'icloud.con', 'icloud.dk'],
  'yahoo.com': ['yaho.com', 'yahooo.com', 'yahoo.con']
}

function emailSuggestion (value, lang) {
  const [, name, domain] = /^([^@]+)@([^@]+)$/.exec(value.trim()) ?? []
  if (!domain) return ''
  const meant = Object.keys(misspelledMailDomains).find((correct) => misspelledMailDomains[correct].includes(domain.toLowerCase()))
  if (!meant) return ''
  return lang === 'da' ? `Mente du ${name}@${meant}?` : `Did you mean ${name}@${meant}?`
}

for (const field of document.querySelectorAll('input[type="email"]')) {
  const check = () => field.setCustomValidity(emailLetterError(field.value, document.documentElement.lang))
  // A suggestion only: it never stops the customer from saving the address.
  const hint = document.createElement('p')
  hint.className = 'email-suggestion'
  hint.setAttribute('role', 'status')
  field.after(hint)
  const suggest = () => {
    const text = emailSuggestion(field.value, document.documentElement.lang)
    if (hint.textContent !== text) hint.textContent = text
  }
  field.addEventListener('input', () => {
    check()
    suggest()
  })
  check()
  suggest()
}

// Server-rendered alerts are present at page load, before assistive technology
// starts listening for changes. Make the summary the first stop after an error.
const corrections = document.querySelector('#request-corrections, main [role="alert"]')
if (corrections) {
  corrections.tabIndex = -1
  corrections.focus()
}

// Keep the customer on the form when a problem, question or requested change
// needs details. Use the same localized description as the field itself.
for (const form of document.querySelectorAll('.project-feedback-form')) {
  const { outcome, details } = form.elements
  const hint = form.querySelector('.field-limit')
  if (!hint) continue
  const limit = Number(details.dataset.characterLimit) || details.maxLength
  const check = () => {
    details.required = ['problem', 'question', 'change'].includes(outcome.value)
    const missing = details.required && !details.value.trim()
    const error = missing ? hint.textContent.trim() : requestCharacterError(details.value, limit, document.documentElement.lang)
    details.setCustomValidity(error)
    if (!error) details.removeAttribute('aria-invalid')
  }
  details.addEventListener('invalid', () => details.setAttribute('aria-invalid', 'true'))
  details.addEventListener('input', check)
  outcome.addEventListener('change', check)
  window.addEventListener('pageshow', check)
  check()
}

// The offer review is the answer to a form, so going back to it would ask to
// send that form again. Its place in the history opens the request instead.
const offerReview = /^(.*\/requests\/[^/]+)\/proposal-review$/.exec(document.location?.pathname)
if (offerReview) {
  window.history.replaceState(null, '', `${offerReview[1]}?lang=${document.documentElement.lang}`)
}

const requestOptions = document.querySelector('[data-request-options]')
if (requestOptions) {
  const form = requestOptions.closest('form')
  const { product, project_order: project, request_hosting: hosting, request_pace: pace } = form.elements
  const features = requestOptions.querySelector('.request-features')
  const choices = [...features.querySelectorAll('[data-request-products]')]
  const assessment = form.querySelector('#request-assessment')
  const productError = document.getElementById('request-product-error')
  const refreshOptions = () => {
    const showAssessment = product.value === 'other'
    const forNewProject = !project?.value && !showAssessment
    assessment.hidden = !showAssessment
    const description = [showAssessment ? assessment.id : '', productError?.id].filter(Boolean).join(' ')
    if (description) product.setAttribute('aria-describedby', description)
    else product.removeAttribute('aria-describedby')
    requestOptions.hidden = !forNewProject
    hosting.disabled = !forNewProject
    pace.disabled = !forNewProject || hosting.value !== 'include'
    pace.closest('.request-pace').hidden = pace.disabled
    for (const choice of choices) {
      choice.hidden = !forNewProject || !choice.dataset.requestProducts.split(' ').includes(product.value)
      choice.querySelector('input').disabled = choice.hidden
    }
    features.hidden = choices.every((choice) => choice.hidden)
  }
  // Only a new selection supplies a default. Keep the customer's own choice
  // on validation errors, browser history and later changes to other fields.
  project?.addEventListener('change', () => {
    const suggested = project.selectedOptions[0]?.dataset.projectProduct
    if (suggested) product.value = suggested
    refreshOptions()
  })
  for (const field of [product, hosting]) field.addEventListener('change', refreshOptions)
  window.addEventListener('pageshow', refreshOptions)
  refreshOptions()
}

const offerEditor = document.querySelector('.offer-editor')
if (offerEditor) {
  const { service_kind: service, delivery_days: delivery, one_time_dkk: setup, monthly_dkk: monthly, monthly_terms: hostingTerms, already_runs: running } = offerEditor.elements
  const appointment = offerEditor.querySelector('[data-offer-appointment]')
  const updates = offerEditor.querySelector('[data-offer-updates]')
  const processing = offerEditor.querySelector('#processing-schedule')
  const refreshOffer = () => {
    const paidConsultation = service.value === 'appointment'
    delivery.closest('[data-offer-delivery]').hidden = paidConsultation
    delivery.disabled = paidConsultation
    running.disabled = paidConsultation
    appointment.hidden = !paidConsultation
    appointment.disabled = !paidConsultation
    for (const field of appointment.querySelectorAll('input, textarea')) {
      field.required = paidConsultation
    }
    hostingTerms.required = monthly.valueAsNumber > 0
    if (processing) {
      const hideProcessing = paidConsultation || !(monthly.valueAsNumber > 0)
      processing.hidden = hideProcessing && !processing.querySelector('[aria-invalid="true"]')
      processing.disabled = processing.hidden
    }
    if (updates) {
      updates.hidden = paidConsultation || !(setup.valueAsNumber > 0 && monthly.valueAsNumber === 0)
      for (const field of updates.querySelectorAll('input, select, textarea')) {
        field.disabled = updates.hidden
      }
    }
  }
  service.addEventListener('change', refreshOffer)
  setup.addEventListener('input', refreshOffer)
  monthly.addEventListener('input', refreshOffer)
  window.addEventListener('pageshow', refreshOffer)
  offerEditor.addEventListener('invalid', (event) => {
    const field = event.target
    const terms = field.closest('details:not([open])')
    if (!terms) return
    terms.open = true
    const firstInvalid = [...offerEditor.elements].find((input) => input.willValidate && !input.validity.valid)
    if (field !== firstInvalid) return
    // WebKit can skip focus during native validation when the field was hidden.
    window.requestAnimationFrame(() => {
      if (field.validity.valid || document.activeElement === field) return
      field.focus()
      field.reportValidity()
    })
  }, true)
  refreshOffer()
}

const bookingForm = document.querySelector('.booking-action')?.closest('form')
if (bookingForm) {
  const selection = bookingForm.querySelector('#booking-selected-time')
  const refreshSelection = () => {
    const time = bookingForm.querySelector('input[name="start"]:checked')
    selection.textContent = time?.getAttribute('aria-label') ?? ''
    selection.hidden = selection.textContent === ''
  }
  bookingForm.addEventListener('change', refreshSelection)
  window.addEventListener('pageshow', refreshSelection)
  refreshSelection()
}

// A form waits for every box it requires, and says so. The server refuses one without
// them, also when JavaScript is unavailable.
for (const form of document.querySelectorAll('[data-consent]')) {
  const submit = form.querySelector('button[type="submit"]')
  const consents = [...form.querySelectorAll('input[type="checkbox"][required]')]
  if (consents.length === 0) continue
  const hint = form.querySelector('[data-consent-hint]')
  const refreshConsent = () => {
    submit.disabled = !consents.every((consent) => consent.checked)
    hint.hidden = !submit.disabled
  }
  form.addEventListener('change', refreshConsent)
  window.addEventListener('pageshow', refreshConsent)
  refreshConsent()
}

const hostingRestriction = document.querySelector('[data-hosting-restriction]')
if (hostingRestriction) {
  const outcome = hostingRestriction.form.elements.namedItem('outcome')
  const refreshRestriction = () => {
    const restrict = outcome.value === 'restriction'
    hostingRestriction.hidden = !restrict
    hostingRestriction.disabled = !restrict
    for (const field of hostingRestriction.querySelectorAll('textarea')) {
      field.required = restrict
    }
  }
  outcome.addEventListener('change', refreshRestriction)
  window.addEventListener('pageshow', refreshRestriction)
  refreshRestriction()
}

const workspaceCreate = document.querySelector('[data-workspace-create]')
const workspaceDialog = document.querySelector('#create-workspace-dialog')
if (workspaceCreate && typeof workspaceDialog?.showModal === 'function') {
  workspaceCreate.setAttribute('aria-haspopup', 'dialog')
  workspaceCreate.form.addEventListener('submit', (event) => {
    event.preventDefault()
    workspaceDialog.showModal()
    workspaceDialog.querySelector('[name="display_name"]').focus()
  })
  workspaceDialog.querySelector('[data-workspace-cancel]').addEventListener('click', () => workspaceDialog.close())
  workspaceDialog.addEventListener('close', () => workspaceCreate.focus())
}

// cspell:words øjeblik gøres billedet billede formatet
// A photo from a phone is often 20 times larger than a website needs, and it says where it was
// taken. Drawing it again makes it small before it is sent. The server remains authoritative.
/* global createImageBitmap, DataTransfer */
async function smallerPicture (file, side) {
  const opened = await createImageBitmap(file)
  const scale = Math.min(1, side / Math.max(opened.width, opened.height))
  const canvas = document.createElement('canvas')
  canvas.width = Math.max(1, Math.round(opened.width * scale))
  canvas.height = Math.max(1, Math.round(opened.height * scale))
  const page = canvas.getContext('2d')
  page.fillStyle = 'white'
  page.fillRect(0, 0, canvas.width, canvas.height)
  page.drawImage(opened, 0, 0, canvas.width, canvas.height)
  opened.close()
  const picture = await new Promise((resolve) => canvas.toBlob(resolve, 'image/jpeg', 0.9))
  const sent = new DataTransfer()
  sent.items.add(new File([picture], file.name, { type: 'image/jpeg' }))
  return sent.files
}

for (const field of document.querySelectorAll('input[type="file"][data-picture-side]')) {
  const say = (danish, english) => field.setCustomValidity(document.documentElement.lang === 'da' ? danish : english)
  field.addEventListener('change', async () => {
    const [file] = field.files
    if (!file) return say('', '')
    // The form can't be sent until the picture is ready.
    say('Vent et øjeblik, mens billedet gøres mindre.', 'Wait a moment while the picture is made smaller.')
    try {
      const smaller = await smallerPicture(file, Number(field.dataset.pictureSide))
      if (field.files[0] !== file) return
      field.files = smaller
      say('', '')
    } catch {
      if (field.files[0] === file) say('Vælg et billede i formatet JPEG eller PNG.', 'Choose a JPEG or PNG picture.')
    }
  })
}

// Copying needs JavaScript, so the button is only shown when it works. The text can be selected without it.
for (const button of document.querySelectorAll('button[data-copy]')) {
  button.hidden = !navigator.clipboard
  button.addEventListener('click', async () => {
    await navigator.clipboard.writeText(document.getElementById(button.dataset.copy).value)
    button.textContent = button.dataset.copied
    button.removeAttribute('aria-label')
  })
}

// One shared, workspace-bound conversation. Keep message bodies out of browser storage.
const supportChat = document.querySelector('.support-chat')
if (supportChat) {
  const panel = supportChat.querySelector('#support-panel')
  const toggle = supportChat.querySelector('.support-launcher')
  const form = panel.querySelector('form')
  const input = form.elements.namedItem('text')
  const history = panel.querySelector('[role="log"]')
  const status = panel.querySelector('[role="status"]')
  const choices = panel.querySelector('.support-choices')
  const stop = panel.querySelector('[data-answer="stop"]')
  const da = document.documentElement.lang === 'da'
  const labels = { customer: da ? 'Arbejdsområde' : 'Workspace', owner: 'Nikolai', assistant: da ? 'AI-assistent' : 'AI assistant' }
  const headers = { 'X-Chat-Workspace': supportChat.dataset.workspace }
  let offer = ''
  let last = ''
  let timer
  let pending
  let sending = false
  let revision = 0

  const clearChat = () => {
    revision++
    clearTimeout(timer)
    history.replaceChildren()
    last = offer = ''
    choices.hidden = stop.hidden = true
  }
  const closeChat = () => {
    clearChat()
    panel.hidden = true
    toggle.setAttribute('aria-expanded', 'false')
    toggle.focus()
  }
  const refresh = async () => {
    if (panel.hidden || sending) return
    const current = ++revision
    clearTimeout(timer)
    try {
      const response = await window.fetch(supportChat.dataset.endpoint, { headers, cache: 'no-store', redirect: 'error' })
      if (!response.ok) throw new Error()
      const state = await response.json()
      if (current !== revision || panel.hidden) return
      const next = JSON.stringify(state.lines)
      if (next !== last) {
        const atEnd = !last || history.scrollHeight - history.scrollTop - history.clientHeight < 48
        const rows = state.lines.map(({ from, text }) => {
          const row = document.createElement('p')
          row.className = 'support-' + from
          const who = document.createElement('strong')
          who.textContent = labels[from]
          row.append(who, document.createTextNode(text))
          return row
        })
        history.replaceChildren(...rows)
        if (atEnd) history.scrollTop = history.scrollHeight
        last = next
      }
      offer = state.offer || ''
      choices.hidden = !offer
      stop.hidden = !state.agent
      if (!pending) status.textContent = state.agent
        ? (da ? 'AI-hjælp er aktiv.' : 'AI help is active.')
        : ''
    } catch {
      if (current !== revision) return
      history.replaceChildren()
      last = offer = ''
      choices.hidden = stop.hidden = true
      status.textContent = da ? 'Chatten er ikke tilgængelig. Prøver igen…' : 'Chat unavailable. Retrying…'
    } finally {
      if (current === revision && !panel.hidden) timer = setTimeout(refresh, 8000)
    }
  }
  const send = async (action) => {
    if (sending) return
    const text = action === 'message' ? input.value.trim() : ''
    if (action === 'message' && !text) return
    sending = true
    revision++
    clearTimeout(timer)
    const key = JSON.stringify([action, text, action === 'message' ? '' : offer])
    if (pending?.key !== key) pending = { key, nonce: window.crypto.randomUUID() }
    const body = new URLSearchParams({ action, text, offer, nonce: pending.nonce, csrf_token: form.elements.namedItem('csrf_token').value })
    for (const button of panel.querySelectorAll('button:not([data-close])')) button.disabled = true
    try {
      const response = await window.fetch(form.action, { method: 'POST', headers, body, redirect: 'error' })
      if (response.status !== 204) throw new Error()
      if (action === 'message' && input.value.trim() === text) input.value = ''
      pending = null
      status.textContent = ''
      choices.hidden = true
      if (!panel.hidden) input.focus()
    } catch {
      status.textContent = da ? 'Kunne ikke bekræfte afsendelsen. Prøv igen.' : 'Could not confirm delivery. Try again.'
    } finally {
      sending = false
      for (const button of panel.querySelectorAll('button')) button.disabled = false
      void refresh()
    }
  }
  form.addEventListener('submit', (event) => {
    event.preventDefault()
    void send('message')
  })
  for (const button of panel.querySelectorAll('[data-answer]')) {
    button.addEventListener('click', () => { void send(button.dataset.answer) })
  }
  toggle.hidden = false
  toggle.addEventListener('click', () => {
    if (!panel.hidden) return closeChat()
    panel.hidden = false
    toggle.setAttribute('aria-expanded', 'true')
    input.focus()
    void refresh()
  })
  panel.querySelector('[data-close]').addEventListener('click', closeChat)
  panel.addEventListener('keydown', (event) => {
    if (event.key === 'Escape') closeChat()
  })
  window.addEventListener('pagehide', () => {
    clearChat()
    input.value = ''
    pending = null
    panel.hidden = true
    toggle.setAttribute('aria-expanded', 'false')
  })
}
