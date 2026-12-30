<script lang="ts">
  import OfferInquiry from "#lib/OfferInquiry.svelte";
  import OfferIntro from "#lib/OfferIntro.svelte";
  import OfferLinks from "#lib/OfferLinks.svelte";
  import OfferPrice from "#lib/OfferPrice.svelte";
  import Shell from "#lib/Shell.svelte";
  import "#lib/offer-page.css";
  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
</script>

<Shell locale={data.locale} title={data.offer.title} description={data.offer.description} page="web-apps">
  <main id="main" tabindex="-1" class="container offer-page">
    <OfferIntro offer={data.offer} inquiryHref={data.inquiry.href} locale={data.locale} service="web-apps" more={data.demoHref ? { href: data.demoHref, label: data.offer.demoLabel } : null} />
    <section aria-labelledby="pricing-title" data-web-app-price>
      <h2 id="pricing-title">{data.offer.priceTitle}</h2>
      <p>{data.offer.priceIntro}</p>
      <OfferPrice price={data.price} />
      <h3>{data.offer.scopeTitle}</h3>
      <ul>{#each data.includes as item}<li>{item}</li>{/each}</ul>
      <p>{data.boundary}</p>
      <p><a href={data.pricingHref}>{data.offer.priceLink}</a></p>
    </section>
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
