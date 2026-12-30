// Plays the film on the home page while it is in view. Without this script the browser's own controls stay.
(() => {
  const stage = document.querySelector('[data-film]')
  const video = stage?.querySelector('video')
  const button = stage?.querySelector('button')
  if (!video || !button || !('IntersectionObserver' in window)) return
  // Someone who has asked for less movement or less data starts the film themselves.
  let wanted = !window.matchMedia('(prefers-reduced-motion: reduce)').matches && navigator.connection?.saveData !== true
  let visible = false

  const show = () => {
    stage.classList.toggle('playing', !video.paused)
    button.setAttribute('aria-label', video.paused ? button.dataset.play : button.dataset.pause)
  }
  const update = () => {
    // Scrolling past before the film has loaded also ends here. Only a browser that refuses to start it is final.
    if (wanted && visible) video.play().catch(error => { if (error.name !== 'AbortError') wanted = false; show() })
    else video.pause()
  }
  button.addEventListener('click', () => { wanted = video.paused; visible = true; update() })
  for (const name of ['play', 'pause']) video.addEventListener(name, show)
  video.addEventListener('playing', () => stage.classList.add('started'))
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
