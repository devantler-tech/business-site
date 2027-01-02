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

// A private person doesn't see the company's fields. Something wrong in a field that nobody
// sees would keep the form from being sent.
for (const introduction of document.querySelectorAll('.request-introduction')) {
  const kind = introduction.querySelector('select')
  const match = () => {
    for (const field of introduction.querySelectorAll('.introduction-company input')) field.disabled = kind.value === 'private'
  }
  kind.addEventListener('change', match)
  window.addEventListener('pageshow', match)
  match()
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

const workspaceClose = document.querySelector('[data-workspace-close]')
const workspaceCloseDialog = document.querySelector('#close-workspace-dialog')
if (workspaceClose && typeof workspaceCloseDialog?.showModal === 'function') {
  const cancel = workspaceCloseDialog.querySelector('[data-workspace-cancel]')
  const typed = workspaceCloseDialog.querySelector('[data-match]')
  const clearConfirmation = () => {
    typed.value = ''
    typed.dispatchEvent(new Event('input', { bubbles: true }))
  }
  workspaceClose.setAttribute('aria-haspopup', 'dialog')
  workspaceClose.addEventListener('click', (event) => {
    if (event.defaultPrevented || event.button !== 0 || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
    event.preventDefault()
    clearConfirmation()
    workspaceCloseDialog.showModal()
    cancel.focus()
  })
  cancel.addEventListener('click', () => workspaceCloseDialog.close())
  workspaceCloseDialog.addEventListener('close', () => {
    // A previous close event can arrive after the dialog reopens.
    if (workspaceCloseDialog.open) return
    clearConfirmation()
    workspaceClose.focus()
  })
}

const memberRemovalDialog = document.querySelector('#remove-member-dialog')
if (typeof memberRemovalDialog?.showModal === 'function') {
  const memberSubject = memberRemovalDialog.querySelector('[name="subject"]')
  const memberTarget = memberRemovalDialog.querySelector('[data-member-removal-target]')
  const removeMember = memberRemovalDialog.querySelector('button[type="submit"]')
  const keepMember = memberRemovalDialog.querySelector('[data-member-removal-cancel]')
  let opener = null
  for (const link of document.querySelectorAll('[data-member-removal]')) {
    link.setAttribute('aria-haspopup', 'dialog')
    link.addEventListener('click', (event) => {
      if (event.defaultPrevented || event.button !== 0 || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
      event.preventDefault()
      opener = link
      memberSubject.value = link.dataset.memberRemoval
      memberTarget.textContent = link.dataset.memberName
      removeMember.disabled = false
      memberRemovalDialog.showModal()
      keepMember.focus()
    })
  }
  keepMember.addEventListener('click', () => memberRemovalDialog.close())
  memberRemovalDialog.addEventListener('close', () => {
    if (memberRemovalDialog.open) return
    memberSubject.value = ''
    memberTarget.textContent = ''
    removeMember.disabled = true
    opener?.focus()
    opener = null
  })
}

// Show at once that a form is on its way, and send it only once.
for (const form of document.querySelectorAll('form')) {
  if (form.closest?.('#support-panel')) continue
  let sending = null
  const refreshSending = () => {
    if (sending) sending.ariaBusy = null
    sending = null
  }
  form.addEventListener('submit', (event) => {
    if (event.defaultPrevented || !event.submitter) return
    if (sending) {
      event.preventDefault()
      return
    }
    sending = event.submitter
    sending.ariaBusy = 'true'
    // A download leaves the page open.
    window.setTimeout(refreshSending, 8000)
  })
  window.addEventListener('pageshow', refreshSending)
}

// Ask before text that was never saved is lost. The browser words the question itself.
// A form the server refused comes back with the text, but nothing of it is saved.
for (const form of document.querySelectorAll('form[method="post"]')) {
  const texts = [...form.querySelectorAll('textarea')]
  if (texts.length === 0) continue
  const refused = form.matches('[data-unsaved="true"], :has([aria-invalid="true"])') && texts.some((text) => text.value.trim())
  let sent = false
  const ask = (event) => {
    // The question of another form can stop this one from being sent.
    if (sent) {
      sent = false
      return
    }
    if (refused || [...form.elements].some((field) => 'defaultValue' in field && field.value !== field.defaultValue)) event.preventDefault()
  }
  // Listen only once there is something to lose, so other pages stay quick to go back to.
  const listen = () => {
    sent = false
    window.addEventListener('beforeunload', ask)
  }
  form.addEventListener('input', listen)
  form.addEventListener('submit', (event) => { if (!event.defaultPrevented) sent = true })
  if (refused) listen()
}

// The server shows the question on the same page. Without JavaScript it is an ordinary form.
const deleteDialog = document.querySelector('[data-delete-dialog]')
if (typeof deleteDialog?.showModal === 'function') {
  const cancel = deleteDialog.querySelector('[data-delete-cancel]')
  deleteDialog.removeAttribute('open')
  deleteDialog.showModal()
  cancel.addEventListener('click', (event) => {
    event.preventDefault()
    deleteDialog.close()
  })
  // Reloading or going back must not ask again.
  deleteDialog.addEventListener('close', () => {
    window.history.replaceState(null, '', cancel.href)
    const projects = deleteDialog.querySelectorAll('[name="project"]')
    document.querySelector(`[data-delete-link="${projects.length === 1 ? projects[0].value : ''}"]`)?.focus()
  })
}

const accountDeleteLink = document.querySelector('[data-customer-account-delete]')
const accountDeleteDialog = document.querySelector('#customer-account-delete-dialog')
if (accountDeleteLink && typeof accountDeleteDialog?.showModal === 'function') {
  const form = accountDeleteDialog.querySelector('form')
  const cancel = accountDeleteDialog.querySelector('[data-customer-account-delete-cancel]')
  const resetConfirmation = () => {
    form.reset()
    form.dispatchEvent(new Event('input'))
  }
  accountDeleteLink.setAttribute('aria-haspopup', 'dialog')
  accountDeleteLink.addEventListener('click', (event) => {
    if (event.defaultPrevented || event.button !== 0 || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
    event.preventDefault()
    resetConfirmation()
    accountDeleteDialog.hidden = false
    accountDeleteDialog.showModal()
    cancel.focus()
  })
  cancel.addEventListener('click', () => accountDeleteDialog.close())
  accountDeleteDialog.addEventListener('close', () => {
    // The browser may deliver this after the user has reopened the dialog.
    if (accountDeleteDialog.open) return
    accountDeleteDialog.hidden = true
    resetConfirmation()
    accountDeleteLink.focus()
  })
}

// A deletion waits until the text it asks for is typed and the rest of its form is filled in.
for (const typed of document.querySelectorAll('[data-match]')) {
  const submit = typed.form.querySelector('button[type="submit"]')
  const tidy = (text) => text.trim().replace(/\s+/g, ' ')
  const refreshMatch = () => {
    submit.disabled = tidy(typed.value) !== tidy(typed.dataset.match) || typed.form.matches(':invalid')
  }
  typed.form.addEventListener('input', refreshMatch)
  window.addEventListener('pageshow', refreshMatch)
  refreshMatch()
}

// Closing or deleting several projects waits until one is selected.
for (const form of document.querySelectorAll('[data-selection]')) {
  const boxes = [...form.elements].filter((field) => field.type === 'checkbox')
  const submit = form.querySelector('button[type="submit"]')
  const refreshSelected = () => { submit.disabled = !boxes.some((box) => box.checked) }
  for (const box of boxes) box.addEventListener('change', refreshSelected)
  window.addEventListener('pageshow', refreshSelected)
  refreshSelected()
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

// Both the floating panel and the no-JavaScript page use the same portal
// conversation. Only the server knows which Mattermost channel to use.
// cspell:words chatten henter
const chatLog = document.querySelector('#chat-log')
if (chatLog) {
  const panel = chatLog.closest('#support-panel')
  const widget = panel?.closest('.support-chat')
  const launcher = widget?.querySelector('.support-launcher')
  const form = document.querySelector('.chat-composer')
  const input = form.elements.namedItem('message')
  const send = form.querySelector('button[type="submit"]')
  const status = panel?.querySelector('[role="status"]')
  const da = document.documentElement.lang === 'da'
  const headers = { 'X-Chat-Workspace': chatLog.dataset.binding }
  const endpoint = widget?.dataset.endpoint ?? window.location.href
  const choice = document.querySelector('#assistant-choice')
  let pending
  let timer
  let revision = 0
  let sending = false
  let failed = false
  let opener = launcher

  const clearChat = () => {
    revision++
    window.clearTimeout(timer)
    chatLog.replaceChildren()
  }
  const closeChat = () => {
    clearChat()
    panel.hidden = true
    launcher.setAttribute('aria-expanded', 'false')
    if (opener?.getClientRects().length) opener.focus()
    else launcher.focus()
  }
  const stale = () => {
    clearChat()
    input.value = ''
    input.disabled = send.disabled = true
    chatLog.textContent = da ? 'Åbn chatten igen fra dit aktuelle arbejdsområde.' : 'Reopen chat from your current workspace.'
    if (status) status.textContent = ''
  }
  const refresh = async () => {
    window.clearTimeout(timer)
    if (panel?.hidden || document.hidden || input.disabled || sending) return
    const current = ++revision
    try {
      const response = await window.fetch(endpoint, { headers, cache: 'no-store', redirect: 'error' })
      if (current !== revision) return
      if ([401, 403, 404, 409].includes(response.status)) return stale()
      if (!response.ok) throw new Error()
      const doc = new window.DOMParser().parseFromString(await response.text(), 'text/html')
      if (current !== revision) return
      const next = doc.querySelector('#chat-log')
      if (!next || next.dataset.binding !== chatLog.dataset.binding) return stale()
      if (next.querySelector('[role="alert"]')) throw new Error()
      if (status && !failed) status.textContent = ''
      chatLog.dataset.thinking = next.dataset.thinking
      if (next.innerHTML === chatLog.innerHTML) return
      const atEnd = chatLog.scrollHeight - chatLog.scrollTop - chatLog.clientHeight < 48
      chatLog.replaceChildren(...next.childNodes)
      if (atEnd) chatLog.scrollTop = chatLog.scrollHeight
    } catch {
      if (current !== revision) return
      chatLog.textContent = da ? 'Chatten er ikke tilgængelig. Prøver igen…' : 'Chat unavailable. Retrying…'
    } finally {
      if (current === revision) timer = window.setTimeout(refresh, chatLog.dataset.thinking === 'true' ? 1000 : 10000)
    }
  }
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) clearChat()
    else refresh()
  })
  window.addEventListener('pagehide', () => {
    clearChat()
    input.value = ''
    if (panel) {
      panel.hidden = true
      launcher.setAttribute('aria-expanded', 'false')
    }
  })
  window.addEventListener('pageshow', event => {
    if (event.persisted) refresh()
  })

  if (!panel) {
    chatLog.scrollTop = chatLog.scrollHeight
    timer = window.setTimeout(refresh, chatLog.dataset.thinking === 'true' ? 1000 : 10000)
  } else {
    const arrange = () => {
      if (!input.value) input.value = da ? 'Jeg vil gerne aftale en samtale om ' : 'I’d like to arrange a call about '
      input.focus()
    }
    const openChat = (source) => {
      opener = source
      panel.hidden = false
      launcher.setAttribute('aria-expanded', 'true')
      if (input.disabled) return stale()
      if (!failed) status.textContent = da ? 'Henter beskeder…' : 'Loading messages…'
      if (source.hasAttribute('data-call')) arrange()
      else input.focus()
      refresh()
    }
    for (const link of document.querySelectorAll('a[data-open-chat]')) {
      link.addEventListener('click', event => {
        if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey || input.disabled) return
        event.preventDefault()
        if (menu) menu.open = false
        openChat(link)
      })
    }
    launcher.hidden = false
    launcher.addEventListener('click', () => panel.hidden ? openChat(launcher) : closeChat())
    panel.querySelector('[data-close]').addEventListener('click', closeChat)
    panel.querySelector('[data-call]').addEventListener('click', arrange)
    document.addEventListener('keydown', event => {
      if (event.key === 'Escape' && !panel.hidden) closeChat()
    })
    const submit = async event => {
      event.preventDefault()
      const action = event.target === choice ? event.submitter?.value : ''
      const text = input.value
      if (sending || input.disabled || (event.target === choice ? !action : !text.trim())) return
      sending = true
      send.disabled = true
      revision++
      window.clearTimeout(timer)
      try {
        const body = new URLSearchParams(new FormData(form))
        if (action) {
          body.delete('message')
          body.set('action', action)
          body.set('ref', choice.elements.namedItem('ref').value)
        }
        // A manual retry of an interrupted request keeps its original receipt.
        const key = action ? action + ':' + body.get('ref') : 'message:' + text
        if (pending?.key !== key) pending = { key, nonce: crypto.randomUUID() }
        body.set('nonce', pending.nonce)
        const response = await window.fetch(form.action, { method: 'POST', headers, body, redirect: 'error' })
        if ([401, 403, 404, 409].includes(response.status)) return stale()
        if (response.status !== 204) throw new Error()
        pending = undefined
        if (!action && input.value === text) input.value = ''
        failed = false
        status.textContent = ''
        if (!panel.hidden) input.focus()
      } catch {
        // Never retry an ambiguous send automatically.
        failed = true
        status.textContent = da ? 'Tjek samtalen, før du sender igen.' : 'Check the conversation before sending again.'
      } finally {
        sending = false
        send.disabled = input.disabled
        refresh()
      }
    }
    form.addEventListener('submit', submit)
    choice.addEventListener('submit', submit)
  }
}

// The post reference stays in the URL fragment. Without JS the link still opens the archive.
for (const post of document.querySelectorAll('#announcements [data-anchor]')) {
  post.id = post.dataset.anchor
  if (document.location.hash === '#' + post.id) post.focus()
}

// Save only the opaque dismissal key. The archive remains available in the menu.
for (const banner of document.querySelectorAll('.announcement-banner')) {
  const button = banner.querySelector('button')
  const key = 'announcement:' + banner.dataset.dismiss
  try {
    if (window.localStorage.getItem(key)) {
      banner.remove()
      continue
    }
  } catch {
    // When storage is disabled the close button still works for this page.
  }
  button.hidden = false
  button.addEventListener('click', () => {
    const next = banner.nextElementSibling?.querySelector('a') ?? document.querySelector('#main')
    banner.remove()
    next?.focus({ preventScroll: true })
    try {
      window.localStorage.setItem(key, '1')
    } catch {
      // Storage is optional.
    }
  })
}
