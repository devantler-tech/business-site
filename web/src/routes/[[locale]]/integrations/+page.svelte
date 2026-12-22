<script lang="ts">
  import Shell from "#lib/Shell.svelte";
  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
</script>

<Shell locale={data.locale} title={data.offer.title} description={data.offer.description} page="integrations">
  <main id="main" tabindex="-1" class="container integration-offer">
    <h1>{data.offer.title}</h1>
    <p>{data.offer.intro}</p>
    <p><a class="inquiry" href={data.inquiryHref}>{data.offer.inquiryLabel}</a></p>
    <section aria-labelledby="scope-title">
      <h2 id="scope-title">{data.offer.scopeTitle}</h2>
      <p>{data.offer.scope}</p>
      {#if data.exampleHref}
        <p><a href={data.exampleHref}>{data.offer.exampleLabel}</a></p>
      {/if}
    </section>
    <section aria-labelledby="pricing-title">
      <h2 id="pricing-title">{data.offer.priceTitle}</h2>
      <p>{data.offer.priceBody}</p>
      <p><a href={data.pricingHref}>{data.offer.priceLink}</a></p>
    </section>
  </main>
</Shell>

<style>
  .integration-offer { padding-block: clamp(2.5rem, 7vw, 5rem); }
  h1 {
    font-size: clamp(2.3rem, 5vw, 4rem);
    overflow-wrap: anywhere;
  }
  @media (max-width: 24rem) {
    h1 { font-size: clamp(1.75rem, 10vw, 2.3rem); }
  }
  h2 { font-size: clamp(1.5rem, 3vw, 2rem); }
  p { max-width: 65ch; margin-top: 1rem; }
  section { border-top: 1px solid var(--line); margin-top: 2rem; padding-top: 2rem; }
  .inquiry { display: inline-block; padding: 0.6rem 1rem; border: 1px solid currentColor; border-radius: 0.5rem; font-weight: 600; }
</style>
