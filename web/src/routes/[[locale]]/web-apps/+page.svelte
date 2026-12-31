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

<Shell locale={data.locale} title={data.offer.title} description={data.offer.description} page="web-apps">
  <main id="main" tabindex="-1" class="container offer-page">
    <OfferIntro offer={data.offer} inquiryHref={data.inquiry.href} locale={data.locale} service="web-apps" structuredData={data.structuredData} more={data.demoHref ? { href: data.demoHref, label: data.offer.demoLabel } : null} />
    <OfferPricing
      title={data.offer.priceTitle} intro={data.offer.priceIntro} price={data.price}
      includesTitle={data.offer.scopeTitle} includes={data.includes} boundary={data.boundary}
      compare={{ href: data.pricingHref, label: data.offer.priceLink }} answers={data.answers}
    />
    <section aria-labelledby="examples-title">
      <h2 id="examples-title">{data.offer.examplesTitle}</h2>
      <ul>{#each data.offer.examples as example}<li><b>{example.title}.</b> {example.text}</li>{/each}</ul>
      <OfferLinks
        guides={data.guides}
        example={data.demoHref ? { href: data.demoHref, title: data.offer.demoLabel, text: data.offer.demoText } : null}
      />
    </section>
    <OfferInquiry inquiry={data.inquiry} />
  </main>
</Shell>
