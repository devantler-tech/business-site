/* global HTMLButtonElement */

/**
 * Copy the visible contact address and say whether it worked.
 * @param {{dataset:{address?:string,copied?:string,failed?:string},disabled:boolean}} button
 * @param {{textContent:string|null}} status
 * @param {{writeText:(text:string)=>Promise<void>}} clipboard
 */
export async function copyAddress (button, status, clipboard) {
  button.disabled = true
  status.textContent = ''
  try {
    if (!button.dataset.address) throw new Error('No address to copy')
    await clipboard.writeText(button.dataset.address)
    status.textContent = button.dataset.copied ?? ''
  } catch { status.textContent = button.dataset.failed ?? '' } finally { button.disabled = false }
}

// The control stays hidden without JavaScript or clipboard access; the address itself is always visible.
if (typeof document !== 'undefined' && globalThis.navigator?.clipboard) {
  const control = document.querySelector('[data-copy-address]')
  const button = control?.querySelector('button')
  const status = control?.querySelector('[role="status"]')
  if (control && button instanceof HTMLButtonElement && status) {
    button.addEventListener('click', () => { copyAddress(button, status, globalThis.navigator.clipboard) })
    control.removeAttribute('hidden')
  }
}
