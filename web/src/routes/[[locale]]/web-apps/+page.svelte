<script lang="ts">
  import Shell from "#lib/Shell.svelte";
  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
  let price = $derived(data.price);
</script>

<Shell locale={data.locale} title={data.offer.title} description={data.offer.description} page="web-apps">
  <main id="main" tabindex="-1" class="container web-app-offer">
    <h1>{data.offer.title}</h1>
    <p>{data.offer.intro}</p>
    <p class="actions">
      <a class="inquiry" href={data.inquiryHref}>{data.offer.inquiryLabel}</a>
      {#if data.demoHref}<a href={data.demoHref}>{data.offer.demoLabel}</a>{/if}
    </p>
    <section aria-labelledby="pricing-title" data-web-app-price>
      <h2 id="pricing-title">{data.offer.priceTitle}</h2>
      <p>{data.offer.priceIntro}</p>
      <h3>{price.starting}</h3>
      <dl>
        <div><dt>{price.normalLabel}, {price.vatMarker}</dt><dd>{price.normal}</dd></div>
        <div><dt>{price.launchLabel}, {price.vatMarker}</dt><dd>{price.launch}</dd></div>
      </dl>
      <p>{price.hostingLabel} <b>{price.hosting}</b> {price.vatMarker}{price.hostingExcluded}</p>
      <p class="note">{price.launchNote}</p>
      <h3>{data.offer.scopeTitle}</h3>
      <ul>{#each data.includes as item}<li>{item}</li>{/each}</ul>
      <p>{data.boundary}</p>
      <p><a href={data.pricingHref}>{data.offer.priceLink}</a></p>
    </section>
    <section aria-labelledby="examples-title">
      <h2 id="examples-title">{data.offer.examplesTitle}</h2>
      <ul>{#each data.offer.examples as example}<li><b>{example.title}.</b> {example.text}</li>{/each}</ul>
      {#if data.demoHref}
        <p>{data.offer.demoText}</p>
        <p><a href={data.demoHref}>{data.offer.demoLabel}</a></p>
      {/if}
    </section>
  </main>
</Shell>

<style>
  .web-app-offer { padding-block: clamp(2.5rem, 7vw, 5rem); }
  h1 {
    font-size: clamp(2.3rem, 5vw, 4rem);
    overflow-wrap: anywhere;
  }
  @media (max-width: 24rem) {
    h1 { font-size: clamp(1.75rem, 10vw, 2.3rem); }
  }
  h2 { font-size: clamp(1.5rem, 3vw, 2rem); }
  h3 { font-size: 1.1rem; margin-top: 1.75rem; }
  p, ul { max-width: 65ch; margin-top: 1rem; }
  ul { padding-left: 1.1rem; }
  li { margin-block: .45rem; }
  li::marker { color: var(--accent); }
  section { border-top: 1px solid var(--line); margin-top: 2rem; padding-top: 2rem; }
  dl { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 16rem), 1fr)); gap: 1rem; max-width: 65ch; margin-top: 1rem; }
  dl > div { display: flex; flex-direction: column; justify-content: space-between; gap: .4rem; border: 1px solid var(--line); border-radius: 6px; padding: 1rem; background: var(--card); }
  dt { color: var(--muted); font-size: .86rem; }
  dd { margin: 0; font-size: 1.6rem; font-weight: 650; }
  .note { color: var(--muted); font-size: .86rem; }
  .actions { display: flex; flex-wrap: wrap; align-items: center; gap: 1rem 1.5rem; }
  .inquiry { display: inline-block; padding: 0.6rem 1rem; border: 1px solid currentColor; border-radius: 0.5rem; font-weight: 600; }
</style>
