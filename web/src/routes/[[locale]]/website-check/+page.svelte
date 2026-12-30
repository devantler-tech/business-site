<script lang="ts">
  import OfferInquiry from "#lib/OfferInquiry.svelte";
  import OfferIntro from "#lib/OfferIntro.svelte";
  import Shell from "#lib/Shell.svelte";
  import "#lib/offer-page.css";
  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
</script>

<Shell locale={data.locale} title={data.offer.title} description={data.offer.description} page="website-check">
  <main id="main" tabindex="-1" class="container offer-page">
    <OfferIntro offer={data.offer} inquiryHref={data.inquiry.href} locale={data.locale} service="websites" />
    <section aria-labelledby="look-title">
      <h2 id="look-title">{data.offer.lookTitle}</h2>
      <ul>{#each data.offer.look as item (item)}<li>{item}</li>{/each}</ul>
    </section>
    <section aria-labelledby="answer-title">
      <h2 id="answer-title">{data.offer.answerTitle}</h2>
      <p>{data.offer.answerIntro}</p>
      <ul>{#each data.offer.answer as item (item)}<li>{item}</li>{/each}</ul>
      <p>{data.offer.answerAfter}</p>
    </section>
    <section aria-labelledby="example-title">
      <h2 id="example-title">{data.offer.exampleTitle}</h2>
      <p>{data.offer.example}</p>
    </section>
    <section aria-labelledby="limits-title">
      <h2 id="limits-title">{data.offer.limitsTitle}</h2>
      {#each data.offer.limits as text (text)}<p>{text}</p>{/each}
    </section>
    <section aria-labelledby="privacy-title">
      <h2 id="privacy-title">{data.offer.privacyTitle}</h2>
      <p>{data.offer.privacy} <a href={`${data.home}privacy/`}>{data.offer.privacyLink}</a></p>
    </section>
    <OfferInquiry inquiry={data.inquiry} />
    <p>{data.offer.newWebsite} <a href={`${data.home}websites/`}>{data.offer.newWebsiteLink}</a></p>
  </main>
</Shell>
