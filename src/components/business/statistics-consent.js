// Visitor statistics only after an explicit yes (visitor-statistics.ts). This controller loads
// nothing and sends nothing by itself. Before a yes the tracker element stays inert in its
// <template>; after a yes it is copied into the page. A no, or a later withdrawal, reloads the
// page so a tracker that is already running stops at once.
(() => {
  // Kept equal to consentStorageKey and statisticsRetentionMonths by a test.
  const key = 'devantler-statistics-consent';
  const months = 12;
  const answers = ['yes', 'no'];

  /** The remembered answer, or null when there is none, it is malformed or it is older than allowed. */
  const read = () => {
    let stored = null;
    try { stored = JSON.parse(window.localStorage.getItem(key) ?? 'null'); } catch { return null; }
    if (!stored || !answers.includes(stored.answer) || typeof stored.answeredOn !== 'string' || !/^\d{4}-\d{2}-\d{2}$/.test(stored.answeredOn)) return null;
    const answered = new Date(`${stored.answeredOn}T00:00:00Z`);
    const expires = new Date(answered);
    expires.setUTCMonth(expires.getUTCMonth() + months);
    if (Number.isNaN(answered.getTime()) || answered.getTime() > Date.now() || expires.getTime() <= Date.now()) {
      try { window.localStorage.removeItem(key); } catch { /* Storage may be disabled. */ }
      return null;
    }
    return stored.answer;
  };
  // When storage is unavailable the answer lasts for this page only.
  let inPage = null;
  const remember = (answer) => {
    try { window.localStorage.setItem(key, JSON.stringify({ answer, answeredOn: new Date().toISOString().slice(0, 10) })); inPage = null; } catch { inPage = answer; }
  };

  let running = false;
  const start = () => {
    if (running) return;
    const element = document.querySelector('template[data-statistics-tracker]')?.content.querySelector('script');
    if (!element) return;
    const tracker = document.createElement('script');
    for (const { name, value } of element.attributes) tracker.setAttribute(name, value);
    document.head.append(tracker);
    running = true;
  };

  let opener = null;
  const show = () => {
    const answer = inPage ?? read();
    for (const panel of document.querySelectorAll('[data-statistics-consent]')) {
      // The banner asks until there is an answer, or when reopened; the privacy page always shows its settings.
      panel.hidden = panel.dataset.statisticsConsent === 'banner' && answer !== null && panel.dataset.open !== 'true';
      for (const status of panel.querySelectorAll('[data-statistics-status]')) status.hidden = status.dataset.statisticsStatus !== (answer ?? 'none');
    }
  };
  const choose = (answer) => {
    remember(answer);
    if (answer === 'yes') start();
    else if (running) { window.location.reload(); return; }
    for (const panel of document.querySelectorAll('[data-statistics-consent="banner"]')) delete panel.dataset.open;
    show();
    if (opener) { opener.focus(); opener = null; }
  };

  // The tracker template is in the body, so start only once the page is parsed.
  const bind = () => {
    if (read() === 'yes') start();
    for (const button of document.querySelectorAll('[data-statistics-choice]')) {
      button.addEventListener('click', () => choose(button.dataset.statisticsChoice === 'yes' ? 'yes' : 'no'));
    }
    const banner = document.querySelector('[data-statistics-consent="banner"]');
    for (const link of document.querySelectorAll('[data-statistics-settings]')) {
      // Without this controller, or on the privacy page itself, the link opens the privacy settings.
      if (!banner) continue;
      link.addEventListener('click', (event) => {
        event.preventDefault();
        opener = link;
        banner.dataset.open = 'true';
        show();
        banner.focus();
      });
    }
    show();
  };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', bind, { once: true });
  else bind();
})();
