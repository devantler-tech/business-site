// The made-up connection on /integrations/example/. Everything runs on the page; nothing is sent.

const keep = 4

/** The accounts book an order once, also when the same order arrives again. */
export function openAccounts (book) {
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

function start (example) {
  const words = JSON.parse(example.dataset.integrationExample)
  const [shop, accounts] = [...example.querySelectorAll('tbody')]
  const status = example.querySelector('[role="status"]')
  const money = new Intl.NumberFormat(document.documentElement.lang === 'da' ? 'da-DK' : 'en-GB', { minimumFractionDigits: 2 })
  const pause = () => new Promise(resolve => setTimeout(resolve, 1100))
  let number = 1040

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
  const receive = openAccounts(({ number, total }) => addRow(accounts, [number, money.format(total * 0.8), money.format(total * 0.2)]))

  const place = answers => {
    number += 1
    const { item, total } = words.items[number % words.items.length]
    const order = { number: String(number), total }
    const state = addRow(shop, [order.number, item, '']).cells[2]
    const tell = (step, attempt) => {
      state.textContent = attempt > 1 ? words.again[step] : words.steps[step]
      if (step !== 'sending') status.textContent = (attempt > 1 ? words.arrivedLate : words.told[step]).replace('{order}', order.number)
    }
    deliver(order, { receive, answers, tell, pause })
  }

  const [ordinary, silent] = [...example.querySelectorAll('button')]
  ordinary.addEventListener('click', () => place(() => true))
  silent.addEventListener('click', () => place(attempt => attempt > 1))
  example.querySelector('[data-example-fallback]').hidden = true
  example.querySelector('[data-example-controls]').hidden = false
}

if (typeof document !== 'undefined') {
  for (const example of document.querySelectorAll('[data-integration-example]')) start(example)
}
