<script lang="ts">
  import OfferInquiry from "#lib/OfferInquiry.svelte";
  import OfferIntro from "#lib/OfferIntro.svelte";
  import OfferLinks from "#lib/OfferLinks.svelte";
  import Shell from "#lib/Shell.svelte";
  import "#lib/offer-page.css";
  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
</script>

<Shell locale={data.locale} title={data.offer.title} description={data.offer.description} page="integrations">
  <main id="main" tabindex="-1" class="container offer-page">
    <OfferIntro offer={data.offer} inquiryHref={data.inquiry.href} locale={data.locale} service="integrations" more={data.exampleHref ? { href: data.exampleHref, label: data.offer.exampleLabel } : null} />
    <section aria-labelledby="scope-title">
      <h2 id="scope-title">{data.offer.scopeTitle}</h2>
      <p>{data.offer.scope}</p>
      <OfferLinks guides={data.guides} example={data.example} />
    </section>
    <section aria-labelledby="numina-title">
      <h2 id="numina-title">{data.offer.numinaTitle}</h2>
      {#each data.offer.numina as text (text)}<p>{text}</p>{/each}
    </section>
    <section aria-labelledby="pricing-title">
      <h2 id="pricing-title">{data.offer.priceTitle}</h2>
      <p>{data.offer.priceBody}</p>
      <p><a href={data.pricingHref}>{data.offer.priceLink}</a></p>
    </section>
    <OfferInquiry inquiry={data.inquiry} />
  </main>
</Shell>
