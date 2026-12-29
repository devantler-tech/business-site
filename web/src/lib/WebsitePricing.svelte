<script lang="ts">
  import type { Snippet } from "svelte";
  import OfferPrice from "./OfferPrice.svelte";
  import type { PublishedPrice } from "./offer-page.server";

  let { title, intro, price, children }: {
    title: string;
    intro?: string;
    price: PublishedPrice;
    children: Snippet;
  } = $props();
</script>

<section aria-labelledby="pricing-title">
  <h2 id="pricing-title">{title}</h2>
  {#if intro !== undefined}<p>{intro}</p>{/if}
  <div data-website-price><OfferPrice {price} /></div>
  {@render children()}
</section>
