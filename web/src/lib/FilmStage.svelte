<script lang="ts">
  import { filmCopy } from "../../../src/components/business/film-copy";
  import filmScript from "../../../src/components/business/film.js?url";
  import daTallAv1 from "../../../src/assets/film/film-da-tall-av1.mp4?url";
  import daTall from "../../../src/assets/film/film-da-tall.mp4?url";
  import daTallPoster from "../../../src/assets/film/poster-da-tall.webp?url";
  import daWideAv1 from "../../../src/assets/film/film-da-wide-av1.mp4?url";
  import daWide from "../../../src/assets/film/film-da-wide.mp4?url";
  import daWidePoster from "../../../src/assets/film/poster-da-wide.webp?url";
  import enTallAv1 from "../../../src/assets/film/film-en-tall-av1.mp4?url";
  import enTall from "../../../src/assets/film/film-en-tall.mp4?url";
  import enTallPoster from "../../../src/assets/film/poster-en-tall.webp?url";
  import enWideAv1 from "../../../src/assets/film/film-en-wide-av1.mp4?url";
  import enWide from "../../../src/assets/film/film-en-wide.mp4?url";
  import enWidePoster from "../../../src/assets/film/poster-en-wide.webp?url";

  let { locale }: { locale: "en" | "da" } = $props();
  const files = {
    en: { tallAv1: enTallAv1, tall: enTall, tallPoster: enTallPoster, wideAv1: enWideAv1, wide: enWide, widePoster: enWidePoster },
    da: { tallAv1: daTallAv1, tall: daTall, tallPoster: daTallPoster, wideAv1: daWideAv1, wide: daWide, widePoster: daWidePoster },
  };
  // Up to 640 pixels the page shows the tall version made for phones.
  const computer = "(min-width: 641px)";
  const av1 = 'video/mp4; codecs="av01.0.08M.10"';
  let film = $derived(files[locale]);
  let t = $derived(filmCopy[locale]);
</script>

<svelte:head><script src={filmScript} defer></script></svelte:head>
<figure class="film" data-film>
  <div class="screen">
    <picture>
      <source media={computer} srcset={film.widePoster} width="1920" height="1080" />
      <img src={film.tallPoster} width="1080" height="1350" alt="" fetchpriority="high" />
    </picture>
    <!-- The film has no sound. Its label and the steps further down say what it shows. -->
    <video muted playsinline controls preload="none" aria-label={t.label}>
      <source media={computer} src={film.wideAv1} type={av1} />
      <source media={computer} src={film.wide} type="video/mp4" />
      <source src={film.tallAv1} type={av1} />
      <source src={film.tall} type="video/mp4" />
    </video>
    <button type="button" hidden data-watch={t.watch} data-play={t.play} data-pause={t.pause}>
      <svg viewBox="0 0 24 24" width="22" height="22" fill="currentColor" aria-hidden="true"><path class="play" d="M8 5.5v13l10.5-6.5z" /><path class="pause" d="M7 5.5h3.5v13H7zM13.5 5.5H17v13h-3.5z" /></svg>
      <span>{t.watch}</span>
    </button>
  </div>
</figure>

<style>
  .film { margin: 0; }
  .screen { position: relative; aspect-ratio: 16 / 9; border-radius: var(--film-corners, 20px); background: #0a130e; overflow: hidden; box-shadow: 0 40px 70px -45px #000000b3; }
  picture, img, video { position: absolute; inset: 0; inline-size: 100%; block-size: 100%; object-fit: cover; }
  /* The still picture is the film's first image, and its last seconds return to it. So nothing jumps at either end. */
  .film:global(.scripted) video { opacity: 0; cursor: pointer; }
  .film:global(.started) video { opacity: 1; }
  button { position: absolute; inset: auto 1rem 1rem auto; display: flex; align-items: center; justify-content: center; gap: .5rem; min-inline-size: 48px; min-block-size: 48px; padding: 0 1.2rem 0 .9rem; border: 1px solid #ffffff4d; border-radius: 24px; background: #0a130ee6; color: #fff; font: inherit; font-size: .88rem; font-weight: 600; white-space: nowrap; cursor: pointer; }
  /* The words invite before the first start. Afterwards the symbol is enough, and a screen reader still hears them. */
  .film:global(:is(.playing, .started)) button { padding: 0; }
  .film:global(:is(.playing, .started)) span { position: absolute; inline-size: 1px; block-size: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
  button[hidden] { display: none; }
  button:hover { background: #146a34; }
  button:focus-visible { outline: 3px solid #39ff14; outline-offset: 3px; }
  .pause, .film:global(.playing) .play { display: none; }
  .film:global(.playing) .pause { display: inline; }
  @media (max-width: 640px) { .screen { aspect-ratio: 4 / 5; } }
</style>
