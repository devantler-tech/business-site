// The made-up connection on /integrations/example/. Everything runs on the page; nothing is sent.

/** @typedef {{ number: string, total: number }} Order */
/** @typedef {'sending' | 'waiting' | 'done'} Step */

const keep = 4

/**
 * The accounts book an order once, also when the same order arrives again.
 * @template {{ number: string }} T
 * @param {(order: T) => void} book
 * @returns {(order: T) => void}
 */
export function openAccounts (book) {
  /** @type {Set<string>} */
  const known = new Set()
  return order => {
    if (known.has(order.number)) return
    known.add(order.number)
    book(order)
  }
}

/**
 * Send one order until the accounts have it. `answers(attempt)` says whether they answer that attempt,
 * `tell` hears each step and `pause` waits between two steps.
 * @param {Order} order
 * @param {{ receive: (order: Order) => void, answers: (attempt: number) => boolean, tell: (step: Step, attempt: number) => void, pause: () => Promise<void> }} accounts
 */
export async function deliver (order, { receive, answers, tell, pause }) {
  for (let attempt = 1; ; attempt++) {
    tell('sending', attempt)
    await pause()
    if (answers(attempt)) {
      receive(order)
      tell('done', attempt)
      return
    }
    tell('waiting', attempt)
    await pause()
  }
}

/** @param {HTMLElement} example */
function start (example) {
  const words = JSON.parse(example.dataset.integrationExample ?? '')
  const [shop, accounts] = example.querySelectorAll('tbody')
  const [ordinary, silent] = example.querySelectorAll('button')
  const [status, fallback, controls] = ['[role="status"]', '[data-example-fallback]', '[data-example-controls]'].map(part => /** @type {HTMLElement} */ (example.querySelector(part)))
  const money = new Intl.NumberFormat(document.documentElement.lang === 'da' ? 'da-DK' : 'en-GB', { minimumFractionDigits: 2 })
  /** @returns {Promise<void>} */
  const pause = () => new Promise(resolve => setTimeout(resolve, 1100))
  let number = 1040

  /** @param {HTMLTableSectionElement} body @param {string[]} cells */
  const addRow = (body, cells) => {
    const row = body.insertRow()
    const heading = document.createElement('th')
    heading.scope = 'row'
    row.append(heading)
    for (const cell of cells.slice(1)) row.insertCell().textContent = cell
    heading.textContent = cells[0]
    if (body.rows.length > keep) body.deleteRow(0)
    return row
  }
  // Prices include 25% VAT, so a fifth of the total is VAT.
  const receive = openAccounts(/** @param {Order} order */ ({ number, total }) => addRow(accounts, [number, money.format(total * 0.8), money.format(total * 0.2)]))

  /** @param {(attempt: number) => boolean} answers */
  const place = answers => {
    number += 1
    const { item, total } = words.items[number % words.items.length]
    const order = { number: String(number), total }
    const state = addRow(shop, [order.number, item, '']).cells[2]
    /** @param {Step} step @param {number} attempt */
    const tell = (step, attempt) => {
      state.textContent = attempt > 1 ? words.again[step] : words.steps[step]
      if (step !== 'sending') status.textContent = (attempt > 1 ? words.arrivedLate : words.told[step]).replace('{order}', order.number)
    }
    deliver(order, { receive, answers, tell, pause })
  }

  ordinary.addEventListener('click', () => place(() => true))
  silent.addEventListener('click', () => place(attempt => attempt > 1))
  fallback.hidden = true
  controls.hidden = false
}

if (typeof document !== 'undefined') {
  for (const example of /** @type {NodeListOf<HTMLElement>} */ (document.querySelectorAll('[data-integration-example]'))) start(example)
}
