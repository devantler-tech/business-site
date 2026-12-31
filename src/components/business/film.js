// Plays the film on the home page after a click. Without this script the browser's own controls stay.
(() => {
  const stage = document.querySelector('[data-film]')
  const video = stage?.querySelector('video')
  const button = stage?.querySelector('button')
  if (!video || !button || !('IntersectionObserver' in window)) return
  const label = button.querySelector('span')
  let wanted = false
  let visible = true

  const show = () => {
    stage.classList.toggle('playing', !video.paused)
    const words = stage.classList.contains('started') ? button.dataset.play : button.dataset.watch
    label.textContent = video.paused ? words : button.dataset.pause
  }
  const update = () => {
    // Scrolling past before the film has loaded also ends here. Only a browser that refuses to start it is final.
    if (wanted && visible) video.play().catch(error => { if (error.name !== 'AbortError') wanted = false; show() })
    else video.pause()
  }
  const toggle = () => { wanted = video.paused; update() }
  button.addEventListener('click', toggle)
  video.addEventListener('click', toggle)
  for (const name of ['play', 'pause']) video.addEventListener(name, show)
  video.addEventListener('playing', () => stage.classList.add('started'))
  // The film ends on its first picture and waits there for the next visitor.
  video.addEventListener('ended', () => { wanted = false; stage.classList.remove('started'); show() })
  // A turned phone or a resized window gets the film that fits its new shape.
  window.matchMedia('(min-width: 641px)').addEventListener('change', () => {
    stage.classList.remove('started')
    video.load()
    update()
  })
  new window.IntersectionObserver(([entry]) => { visible = entry.isIntersecting; update() }, { threshold: 0.35 }).observe(video)
  video.controls = false
  button.hidden = false
  stage.classList.add('scripted')
  show()
})()
