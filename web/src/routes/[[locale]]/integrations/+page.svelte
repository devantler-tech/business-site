<script lang="ts">
  import OfferInquiry from "#lib/OfferInquiry.svelte";
  import OfferIntro from "#lib/OfferIntro.svelte";
  import OfferLinks from "#lib/OfferLinks.svelte";
  import OfferPricing from "#lib/OfferPricing.svelte";
  import Shell from "#lib/Shell.svelte";
  import "#lib/offer-page.css";
  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
</script>

<Shell locale={data.locale} title={data.offer.title} description={data.offer.description} page="integrations">
  <main id="main" tabindex="-1" class="container offer-page">
    <OfferIntro offer={data.offer} inquiryHref={data.inquiry.href} locale={data.locale} service="integrations" structuredData={data.structuredData} more={data.exampleHref ? { href: data.exampleHref, label: data.offer.exampleLabel } : null} />
    <OfferPricing
      title={data.offer.priceTitle} intro={data.offer.priceIntro} price={data.price}
      includesTitle={data.offer.includesTitle} includes={data.includes} boundary={data.boundary}
      compare={{ href: data.pricingHref, label: data.offer.priceLink }} answers={data.answers}
    />
    <section aria-labelledby="scope-title">
      <h2 id="scope-title">{data.offer.scopeTitle}</h2>
      <p>{data.offer.scope}</p>
      <OfferLinks guides={data.guides} example={data.example} />
    </section>
    <section aria-labelledby="numina-title">
      <h2 id="numina-title">{data.offer.numinaTitle}</h2>
      {#each data.offer.numina as text (text)}<p>{text}</p>{/each}
    </section>
    <OfferInquiry inquiry={data.inquiry} />
  </main>
</Shell>
