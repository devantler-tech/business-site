<script lang="ts">
  import OfferAnswers from "./OfferAnswers.svelte";
  import OfferPrice from "./OfferPrice.svelte";
  import type { costAnswersOf, PublishedPrice } from "./offer-page.server";

  interface Props {
    title: string;
    intro: string;
    price: PublishedPrice;
    includesTitle: string;
    includes: readonly string[];
    boundary: string;
    compare: { href: string; label: string };
    answers: ReturnType<typeof costAnswersOf>;
  }

  let { title, intro, price, includesTitle, includes, boundary, compare, answers }: Props = $props();
</script>

<section aria-labelledby="pricing-title" data-offer-price>
  <h2 id="pricing-title">{title}</h2>
  <p>{intro}</p>
  <OfferPrice {price} />
  <h3>{includesTitle}</h3>
  <ul>{#each includes as item}<li>{item}</li>{/each}</ul>
  <p>{boundary}</p>
  <p><a href={compare.href}>{compare.label}</a></p>
</section>

{#if answers}<OfferAnswers title={answers.title} entries={answers.entries} />{/if}
