const theme = document.querySelector('#theme');
if (theme) {
  const apply = (value) => {
    document.documentElement.dataset.theme = value;
  };
  let value = 'auto';
  try { value = localStorage.getItem('starlight-theme') || 'auto'; } catch {}
  if (!['auto', 'light', 'dark'].includes(value)) value = 'auto';
  theme.value = value;
  apply(value);
  theme.addEventListener('change', () => {
    apply(theme.value);
    try { localStorage.setItem('starlight-theme', theme.value); } catch {}
  });
}

// Count Unicode code points like Go and PostgreSQL, not UTF-16 storage units.
// The server remains authoritative, including when JavaScript is unavailable.
function requestCharacterError(value, limit, lang) {
  if (Array.from(value).length <= limit) return '';
  return lang === 'da' ? `Brug højst ${limit} tegn.` : `Use up to ${limit} characters.`;
}

for (const field of document.querySelectorAll('[data-character-limit]')) {
  const check = () => field.setCustomValidity(requestCharacterError(field.value, Number(field.dataset.characterLimit), document.documentElement.lang));
  field.addEventListener('input', check);
  check();
}

const requestOptions = document.querySelector('[data-request-options]');
if (requestOptions) {
  const form = requestOptions.closest('form');
  const { product, project_order: project, request_hosting: hosting, request_pace: pace } = form.elements;
  const features = requestOptions.querySelector('.request-features');
  const choices = [...features.querySelectorAll('[data-request-products]')];
  const assessment = form.querySelector('#request-assessment');
  const refreshOptions = () => {
    const showAssessment = product.value === 'other';
    const forNewProject = !project?.value && !showAssessment;
    assessment.hidden = !showAssessment;
    if (showAssessment) product.setAttribute('aria-describedby', assessment.id);
    else product.removeAttribute('aria-describedby');
    requestOptions.hidden = !forNewProject;
    hosting.disabled = !forNewProject;
    pace.disabled = !forNewProject || hosting.value !== 'include';
    pace.closest('.request-pace').hidden = pace.disabled;
    for (const choice of choices) {
      choice.hidden = !forNewProject || !choice.dataset.requestProducts.split(' ').includes(product.value);
      choice.querySelector('input').disabled = choice.hidden;
    }
    features.hidden = choices.every((choice) => choice.hidden);
  };
  for (const field of [product, project, hosting]) field?.addEventListener('change', refreshOptions);
  window.addEventListener('pageshow', refreshOptions);
  refreshOptions();
}

const offerEditor = document.querySelector('.offer-editor');
if (offerEditor) {
  const { service_kind: service, delivery_days: delivery, one_time_dkk: setup, monthly_dkk: monthly, monthly_terms: hostingTerms } = offerEditor.elements;
  const appointment = offerEditor.querySelector('[data-offer-appointment]');
  const updates = offerEditor.querySelector('[data-offer-updates]');
  const refreshOffer = () => {
    const paidConsultation = service.value === 'appointment';
    delivery.closest('[data-offer-delivery]').hidden = paidConsultation;
    delivery.disabled = paidConsultation;
    appointment.hidden = !paidConsultation;
    appointment.disabled = !paidConsultation;
    for (const field of appointment.querySelectorAll('input, textarea')) {
      field.required = paidConsultation;
    }
    hostingTerms.required = monthly.valueAsNumber > 0;
    if (updates) {
      updates.hidden = paidConsultation || !(setup.valueAsNumber > 0 && monthly.valueAsNumber === 0);
      for (const field of updates.querySelectorAll('input, select, textarea')) {
        field.disabled = updates.hidden;
      }
    }
  };
  service.addEventListener('change', refreshOffer);
  setup.addEventListener('input', refreshOffer);
  monthly.addEventListener('input', refreshOffer);
  window.addEventListener('pageshow', refreshOffer);
  offerEditor.addEventListener('invalid', (event) => {
    const terms = event.target.closest('details');
    if (terms) terms.open = true;
  }, true);
  refreshOffer();
}

const bookingForm = document.querySelector('.booking-calendar')?.closest('form');
if (bookingForm) {
  const compact = window.matchMedia('(width < 52rem)');
  const days = [...bookingForm.querySelectorAll('.booking-day')].map((card) => ({
    card, heading: card.querySelector('h2'), slots: [...card.querySelectorAll('input[name="start"]')],
  }));
  const selected = days.find((day) => day.card.dataset.selected === 'true');
  const dayLinks = bookingForm.querySelectorAll('.booking-day-navigation > [aria-current]');
  const reserve = bookingForm.querySelector('.booking-action');
  const selection = bookingForm.querySelector('#booking-selected-time');
  const refreshCalendar = () => {
    const active = compact.matches
      ? days.find((day) => day.slots.some((slot) => slot.checked)) ?? selected
      : selected;
    for (const [index, day] of days.entries()) {
      const current = day === active;
      day.card.hidden = compact.matches && !current;
      day.card.dataset.selected = String(current);
      dayLinks[index].setAttribute('aria-current', current ? 'date' : 'false');
      if (current) {
        day.heading.id = 'booking-selected-day';
        day.heading.tabIndex = -1;
      } else {
        day.heading.removeAttribute('id');
        day.heading.removeAttribute('tabindex');
      }
      for (const slot of day.slots) slot.disabled = day.card.hidden;
    }
    reserve.hidden = compact.matches && active.slots.length === 0;
    const time = bookingForm.querySelector('input[name="start"]:checked');
    selection.textContent = time?.getAttribute('aria-label') ?? '';
    selection.hidden = selection.textContent === '';
  };
  bookingForm.addEventListener('change', refreshCalendar);
  compact.addEventListener('change', refreshCalendar);
  window.addEventListener('pageshow', refreshCalendar);
  refreshCalendar();
}

const workspaceCreate = document.querySelector('[data-workspace-create]');
const workspaceDialog = document.querySelector('#create-workspace-dialog');
if (workspaceCreate && typeof workspaceDialog?.showModal === 'function') {
  workspaceCreate.setAttribute('aria-haspopup', 'dialog');
  workspaceCreate.form.addEventListener('submit', (event) => {
    event.preventDefault();
    workspaceDialog.showModal();
    workspaceDialog.querySelector('[name="display_name"]').focus();
  });
  workspaceDialog.querySelector('[data-workspace-cancel]').addEventListener('click', () => workspaceDialog.close());
  workspaceDialog.addEventListener('close', () => workspaceCreate.focus());
}
