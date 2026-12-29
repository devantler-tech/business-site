<script lang="ts">
  import OfferInquiry from "#lib/OfferInquiry.svelte";
  import OfferIntro from "#lib/OfferIntro.svelte";
  import OfferPrice from "#lib/OfferPrice.svelte";
  import Shell from "#lib/Shell.svelte";
  import "#lib/offer-page.css";
  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
</script>

<Shell locale={data.locale} title={data.offer.title} description={data.offer.description} page="websites/coaches-and-therapists">
  <main id="main" tabindex="-1" class="container offer-page">
    <OfferIntro offer={data.offer} inquiryHref={data.inquiry.href} />
    <section aria-labelledby="needs-title">
      <h2 id="needs-title">{data.offer.needsTitle}</h2>
      <p>{data.offer.needsIntro}</p>
      <ol>{#each data.offer.needs as need (need.question)}<li><b>{need.question}</b> {need.advice}</li>{/each}</ol>
    </section>
    <section aria-labelledby="example-title">
      <h2 id="example-title">AS Coaching og Vaner</h2>
      <p>{data.offer.exampleIntro}</p>
      <ol>{#each data.offer.needs as need (need.question)}<li>{need.example}</li>{/each}</ol>
      <p><enhanced:img class="shot" src="../../../../../../src/assets/ascoaching-homepage.jpg?w=320;480;640" alt={data.offer.imageAlt} sizes="(max-width: 520px) 90vw, 480px" loading="lazy" /></p>
      <p class="actions"><a href="https://ascoachingogvaner.dk/">{data.offer.visit}</a><a href={data.caseHref}>{data.offer.caseLink}</a></p>
    </section>
    <section aria-labelledby="booking-title">
      <h2 id="booking-title">{data.offer.bookingTitle}</h2>
      {#each data.offer.booking as text (text)}<p>{text}</p>{/each}
    </section>
    <section aria-labelledby="health-title">
      <h2 id="health-title">{data.offer.healthTitle}</h2>
      {#each data.offer.health as text (text)}<p>{text}</p>{/each}
    </section>
    <section aria-labelledby="scope-title" data-website-scope>
      <h2 id="scope-title">{data.offer.scopeTitle}</h2>
      <ul>{#each data.includes as item (item)}<li>{item}</li>{/each}</ul>
      <p>{data.boundary}</p>
    </section>
    <section aria-labelledby="pricing-title">
      <h2 id="pricing-title">{data.offer.priceTitle}</h2>
      <div data-website-price><OfferPrice price={data.price} /></div>
      <p data-website-more>{data.offer.moreText} <a href={data.websitesHref}>{data.offer.websiteLink}</a></p>
    </section>
    <OfferInquiry inquiry={data.inquiry} />
  </main>
</Shell>

<style>
  .shot { width: 100%; max-width: 30rem; height: auto; border: 1px solid var(--line); border-radius: 6px; }
</style>
