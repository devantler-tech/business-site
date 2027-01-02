<script lang="ts">
  import { workshopCase } from "../../../src/components/business/workshop-case";
  import { serviceVisualCopy } from "../../../src/components/business/service-visual-copy";
  import type { Service } from "../../../src/components/business/service-navigation";

  // One picture for each service. They only decorate: the text beside them says the same.
  let { service, locale, eager = false }: { service: Service; locale: "en" | "da"; eager?: boolean } = $props();
  let app = $derived(workshopCase[locale]);
  let t = $derived(serviceVisualCopy[locale][service === "hosting" ? "hosting" : "integrations"]);
</script>

<div class="stage {service}" aria-hidden="true">
  {#if service === "websites"}
    <div class="window">
      <div class="bar"><i></i><i></i><i></i></div>
      <enhanced:img src="../../../src/assets/ascoaching-homepage.jpg?w=640;1100;1600" alt="" sizes="(max-width: 900px) 90vw, 620px" loading={eager ? "eager" : "lazy"} />
    </div>
    <div class="phone"><enhanced:img src="../../../src/assets/ascoaching-phone.jpg?w=240;480" alt="" sizes="170px" loading={eager ? "eager" : "lazy"} /></div>
  {:else if service === "web-apps"}
    <div class="window">
      <div class="bar"><i></i><i></i><i></i></div>
      <div class="list">
        <p><span>{app.organiser}</span><span class="csv">CSV ↓</span></p>
        <div class="row head"><span>{app.participant}</span><span>{app.response}</span><span>{app.room}</span></div>
        <div class="row"><span>{app.sampleA}</span><span class="yes">{app.attending}</span><span>{app.requested}</span></div>
        <div class="row"><span>{app.sampleB}</span><span class="no">{app.declined}</span><span>{app.none}</span></div>
        <div class="row new"><span>{app.sampleC}</span><span class="yes">{app.attending}</span><span>{app.requested}</span></div>
      </div>
    </div>
    <div class="phone form">
      <b>{app.question}</b>
      <span class="choice on">{app.attend}</span>
      <span class="choice">{app.decline}</span>
      <span class="save">{app.save}</span>
    </div>
  {:else}
    <div class="flow">
      <div class="card"><small>{t.from}</small><b>{t.thing}</b><i></i><i></i><i class="short"></i><span class="file">{t.kind}</span></div>
      <div class="wire"><i></i></div>
      <div class="hub"><svg viewBox="0 0 24 24" width="30" height="30" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M9 8H6a4 4 0 0 0 0 8h3M15 8h3a4 4 0 0 1 0 8h-3M8.5 12h7" /></svg></div>
      <div class="wire"><i></i></div>
      <div class="card"><small>{t.to}</small><b>{t.result}</b><i></i><i></i><i class="short"></i><span class="ready">✓ {t.ready}</span></div>
    </div>
  {/if}
</div>

<style>
  /* Always dark, so the picture looks the same on a light and a dark page. */
  .stage {
    position: relative;
    display: grid;
    place-items: center;
    aspect-ratio: 4 / 3;
    padding: 8%;
    border-radius: 24px;
    background: radial-gradient(120% 110% at 85% 0%, #1c6b3a 0%, #0f2e1c 45%, #0a130e 100%);
    color: #eef6f0;
    overflow: hidden;
    container-type: inline-size;
    font-size: 1rem;
    line-height: 1.4;
  }
  .stage p, .stage b, .stage small { margin: 0; color: inherit; }
  .window { inline-size: 100%; border-radius: 12px; background: #fff; overflow: hidden; box-shadow: 0 30px 60px -20px #000c, 0 0 0 1px #ffffff1f; }
  .bar { display: flex; gap: 6px; padding: 9px 12px; background: #e6ebe7; }
  .bar i { inline-size: 9px; block-size: 9px; border-radius: 50%; background: #b6c2b9; }
  .window :global(picture), .phone :global(picture) { display: block; }
  .window :global(img), .phone :global(img) { display: block; inline-size: 100%; block-size: auto; }
  /* The large window runs out of the picture, so the phone in front of it covers none of its words. */
  .websites { justify-items: start; }
  .websites .window { inline-size: 104%; margin-left: 15%; }
  .phone { position: absolute; inset: auto auto 7% 5%; inline-size: 23%; border: 5px solid #0b0f0d; border-radius: 20px; background: #fff; overflow: hidden; box-shadow: 0 24px 44px -12px #000d, 0 0 0 1px #ffffff2e; }
  .list { padding: 1.1rem 1.25rem 2.5rem; color: #152b1c; font-size: clamp(.62rem, 2.6cqi, .95rem); }
  .list p { display: flex; justify-content: space-between; align-items: center; margin-bottom: .7em; font-size: 1.15em; font-weight: 600; }
  .row { display: grid; inline-size: 66%; grid-template-columns: 1.2fr 1.1fr 1fr; gap: .5em; padding-block: .62em; border-top: 1px solid #dfe8e1; }
  .row.head { color: #53655a; font-size: .85em; border: 0; }
  .row.new { inline-size: calc(66% + 1.2em); margin-inline: -.6em; padding-inline: .6em; border-radius: 8px; background: #e3f2e7; }
  .yes { color: #146a34; font-weight: 600; }
  .no { color: #53655a; }
  .csv { padding: .35em .9em; border-radius: 99px; background: #146a34; color: #fff; font-size: .85em; }
  .phone.form { display: grid; gap: .55em; inset: auto 6% 9% auto; inline-size: 32%; padding: 1.1em .8em 1em; color: #152b1c; font-size: clamp(.6rem, 2.4cqi, .85rem); }
  .form b { padding-bottom: .2em; font-size: 1.2em; font-weight: 600; }
  .choice { padding: .5em .7em; border: 1px solid #c4d5c8; border-radius: 8px; }
  .choice.on { border-color: #146a34; background: #e3f2e7; font-weight: 600; }
  .save { padding: .55em .7em; border-radius: 8px; background: #146a34; color: #fff; font-weight: 600; text-align: center; }
  .web-apps .window { margin-bottom: 8%; }
  :is(.integrations, .hosting) { padding-inline: 6%; }
  .flow { display: grid; grid-template-columns: minmax(0, 1fr) 9% auto 9% minmax(0, 1fr); align-items: center; inline-size: 100%; font-size: clamp(.62rem, 2.7cqi, 1.1rem); }
  .card { display: grid; gap: .4em; justify-items: start; padding: 1.4em 1.1em; border-radius: 14px; background: #fff; color: #152b1c; box-shadow: 0 24px 44px -16px #000c; }
  .card small { font-size: .85em; color: #53655a; }
  .card b { font-size: 1.1em; font-weight: 600; }
  .card i { inline-size: 100%; block-size: .45em; margin-top: .55em; border-radius: 99px; background: #dfe8e1; }
  .card i.short { inline-size: 55%; }
  .file, .ready { margin-top: 1em; padding: .2em .7em; border-radius: 99px; background: #e3f2e7; color: #146a34; font-size: .85em; font-weight: 600; }
  .hub { display: grid; place-items: center; inline-size: 13cqi; block-size: 13cqi; max-inline-size: 72px; max-block-size: 72px; border-radius: 50%; background: #39ff14; color: #08220d; box-shadow: 0 0 0 10px #39ff1424; }
  .wire { position: relative; block-size: 2px; background: #ffffff40; }
  .wire i { position: absolute; inset: -3px auto auto 0; inline-size: 8px; block-size: 8px; border-radius: 50%; background: #39ff14; animation: pass 2.8s ease-in-out infinite; }
  .wire:nth-of-type(4) i { animation-delay: 1.1s; }
  @keyframes pass { 0% { left: 0; opacity: 0; } 15% { opacity: 1; } 45% { opacity: 1; } 60%, 100% { left: calc(100% - 8px); opacity: 0; } }
</style>
