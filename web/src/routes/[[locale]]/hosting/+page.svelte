<script lang="ts">
  import OfferInquiry from "#lib/OfferInquiry.svelte";
  import OfferIntro from "#lib/OfferIntro.svelte";
  import OfferLinks from "#lib/OfferLinks.svelte";
  import Shell from "#lib/Shell.svelte";
  import "#lib/offer-page.css";
  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
</script>

<Shell locale={data.locale} title={data.offer.title} description={data.offer.description} page="hosting">
  <main id="main" tabindex="-1" class="container offer-page">
    <OfferIntro offer={data.offer} inquiryHref={data.inquiry.href} locale={data.locale} service="hosting" more={{ href: "#pricing-title", label: data.offer.priceTitle }} />
    <section aria-labelledby="fit-title">
      <h2 id="fit-title">{data.offer.fitTitle}</h2>
      <ul>{#each data.offer.fit as item (item)}<li>{item}</li>{/each}</ul>
      <p>{data.offer.fitLimit}</p>
      <p>{data.offer.newText} <a href={data.websitesHref}>{data.offer.newLink}</a></p>
    </section>
    <section aria-labelledby="handover-title">
      <h2 id="handover-title">{data.offer.handoverTitle}</h2>
      <ul>{#each data.offer.handover as item (item.title)}<li><b>{item.title}.</b> {item.text}</li>{/each}</ul>
      <p>{data.offer.handoverSafety}</p>
    </section>
    <section aria-labelledby="steps-title">
      <h2 id="steps-title">{data.offer.stepsTitle}</h2>
      <ol>{#each data.offer.steps as step (step.title)}<li><b>{step.title}.</b> {step.text}</li>{/each}</ol>
    </section>
    <section aria-labelledby="pricing-title" data-hosting-price>
      <h2 id="pricing-title">{data.offer.priceTitle}</h2>
      <h3>{data.offer.oneTimeTitle}</h3>
      <p>{data.offer.oneTime}</p>
      <h3>{data.offer.monthlyTitle}</h3>
      <dl>{#each data.prices as price (price.id)}<div><dt>{price.kind}, {data.vatMarker}</dt><dd>{price.amount} <small>{data.perMonth}</small></dd></div>{/each}</dl>
      <p>{data.basis}</p>
      <p>{data.covers}</p>
      <p>{data.approval}</p>
      <p>{data.location}</p>
      <p class="actions"><a href={data.pricingHref}>{data.offer.priceLink}</a><a href={data.termsHref}>{data.offer.termsLink}</a></p>
    </section>
    <section aria-labelledby="old-title">
      <h2 id="old-title">{data.offer.oldTitle}</h2>
      {#each data.offer.old as text (text)}<p>{text}</p>{/each}
      <OfferLinks guides={data.guides} />
    </section>
    <section aria-labelledby="answers-title" data-hosting-answers>
      <h2 id="answers-title">{data.offer.answersTitle}</h2>
      {#each data.answers as entry (entry.id)}<h3>{entry.question}</h3><p>{entry.answer}</p>{/each}
    </section>
    <OfferInquiry inquiry={data.inquiry} />
  </main>
</Shell>
