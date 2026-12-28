<script lang="ts">
  import OfferIntro from "#lib/OfferIntro.svelte";
  import OfferPrice from "#lib/OfferPrice.svelte";
  import Shell from "#lib/Shell.svelte";
  import "#lib/offer-page.css";
  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
</script>

{#snippet answers(entries: PageProps["data"]["costAnswers"])}
  {#each entries as entry (entry.id)}<h3>{entry.question}</h3><p>{entry.answer}</p>{/each}
{/snippet}

<Shell locale={data.locale} title={data.offer.title} description={data.offer.description} page="websites">
  <main id="main" tabindex="-1" class="container offer-page">
    <OfferIntro offer={data.offer} inquiryHref={data.inquiryHref} />
    <section aria-labelledby="scope-title" data-website-scope>
      <h2 id="scope-title">{data.offer.scopeTitle}</h2>
      <ul>{#each data.includes as item (item)}<li>{item}</li>{/each}</ul>
      <p>{data.boundary}</p>
    </section>
    <section aria-labelledby="pricing-title">
      <h2 id="pricing-title">{data.offer.priceTitle}</h2>
      <p>{data.offer.priceIntro}</p>
      <div data-website-price><OfferPrice price={data.price} /></div>
      <div data-website-answers>{@render answers(data.costAnswers)}</div>
      <p><a href={data.pricingHref}>{data.offer.priceLink}</a></p>
      {#if data.costGuide}<p><a href={data.costGuide.href}>{data.costGuide.title}</a></p>{/if}
    </section>
    <section aria-labelledby="ready-title">
      <h2 id="ready-title">{data.offer.readyTitle}</h2>
      {@render answers(data.readyAnswers)}
      {#if data.guide}<p><a href={data.guide.href}>{data.guide.title}</a></p>{/if}
    </section>
    <section aria-labelledby="process-title">
      <h2 id="process-title">{data.processTitle}</h2>
      <ol>{#each data.steps as step (step.title)}<li><b>{step.title}.</b> {step.text}</li>{/each}</ol>
    </section>
    {#if data.example}
      <section aria-labelledby="example-title">
        <h2 id="example-title">{data.offer.exampleTitle}</h2>
        <p>{data.example.text}</p>
        <p class="actions"><a href="https://ascoachingogvaner.dk/">{data.example.visit}</a><a href={data.example.href}>{data.example.label}</a></p>
      </section>
    {/if}
    <section aria-labelledby="closing-title">
      <h2 id="closing-title">{data.offer.closingTitle}</h2>
      <p>{data.offer.closing}</p>
      <p><a class="inquiry" href={data.inquiryHref}>{data.offer.inquiryLabel}</a></p>
    </section>
  </main>
</Shell>
