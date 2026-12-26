<script lang="ts">
  import Shell from "#lib/Shell.svelte";
  import "#lib/offer-page.css";
  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
</script>

<Shell locale={data.locale} title={data.offer.title} description={data.offer.description} page="integrations">
  <main id="main" tabindex="-1" class="container offer-page">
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
