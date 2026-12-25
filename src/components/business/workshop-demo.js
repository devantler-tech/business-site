{
  const demo = document.querySelector('[data-workshop-demo]')
  if (demo) {
    // The web app page links here by name; the visitor already asked for the demo.
    if (location.hash === `#${demo.id}`) demo.open = true

    const controls = demo.querySelector('fieldset')
    const attendance = [...controls.querySelectorAll('input[type="radio"]')]
    const roomOption = controls.querySelector('[data-room-option]')
    const room = roomOption.querySelector('input')
    const save = controls.querySelector('button')
    const table = demo.querySelector('table')
    const responseCell = table.querySelector('[data-demo-response]')
    const roomCell = table.querySelector('[data-demo-room]')
    const status = demo.querySelector('[role="status"]')
    const download = demo.querySelector('[data-demo-download]')
    const selected = () => attendance.find(option => option.checked)?.value

    controls.addEventListener('change', () => {
      const current = selected()
      const attending = current === 'attend'
      roomOption.hidden = !attending
      room.disabled = !attending
      if (!attending) room.checked = false
      save.disabled = !current
      status.textContent = ''
    })

    save.addEventListener('click', () => {
      const current = selected()
      if (!current) return
      const attending = current === 'attend'
      const requestedRoom = attending && room.checked
      const attendanceMessage = attending ? demo.dataset.savedAttending : demo.dataset.savedDeclined
      responseCell.textContent = attending ? demo.dataset.attending : demo.dataset.declined
      roomCell.textContent = requestedRoom ? demo.dataset.requested : demo.dataset.none
      status.textContent = requestedRoom ? demo.dataset.savedWithRoom : attendanceMessage
    })

    download.addEventListener('click', () => {
      const rows = Array.from(table.rows, row =>
        Array.from(row.cells, cell => '"' + cell.textContent.trim().replaceAll('"', '""') + '"').join(','))
      const csv = new Blob(['\uFEFF', rows.join('\r\n'), '\r\n'], { type: 'text/csv;charset=utf-8' })
      const url = URL.createObjectURL(csv)
      const link = document.createElement('a')
      link.href = url
      link.download = download.dataset.demoDownload
      link.click()
      setTimeout(() => URL.revokeObjectURL(url), 1000)
    })

    demo.querySelector('[data-demo-fallback]').hidden = true
    controls.hidden = false
    download.hidden = false
  }
}
