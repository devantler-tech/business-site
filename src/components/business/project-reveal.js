/* global location */

const languages = document.querySelectorAll('.languages a')
const followHash = () => {
  let id
  try { id = decodeURIComponent(location.hash.slice(1)) } catch { id = '' }
  const target = id ? document.getElementById(id) : null
  // Both languages use the same case ids, so switching keeps the open case. Any other
  // fragment opens the equivalent page from its top.
  const caseId = target?.closest('[data-case]')?.id ?? ''
  for (const link of languages) link.hash = caseId
  const details = target?.closest('details')
  if (details) { details.open = true; target.scrollIntoView() }
}
followHash()
window.addEventListener('hashchange', followHash)

// A closed disclosure can be revisited without changing the address.
window.addEventListener('click', event => {
  if (event.defaultPrevented || event.button !== 0 || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
  const link = event.target?.closest?.('a[href^="#"]')
  if (link?.hash && link.hash === location.hash) followHash()
})
