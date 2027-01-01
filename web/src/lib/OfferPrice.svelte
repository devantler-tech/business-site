<script lang="ts">
  import type { PublishedPrice } from "./offer-page.server";

  let { price }: { price: PublishedPrice } = $props();
</script>

<h3>{price.starting}</h3>
<dl>
  <div><dt>{price.normalLabel}, {price.vatMarker}</dt><dd>{price.normal}</dd>{#if price.net}<dd class="net-price">{price.net.setup}</dd>{/if}</div>
  {#if price.launchOffered}<div><dt>{price.launchLabel}, {price.vatMarker}</dt><dd>{price.launch}</dd>{#if price.net}<dd class="net-price">{price.net.launch}</dd>{/if}</div>{/if}
</dl>
<p>{price.hostingLabel} <b>{price.hosting}</b> {price.vatMarker}{price.hostingExcluded}{#if price.net}<span class="net-price">{price.net.monthly}</span>{/if}</p>
{#if price.hostingBasis}<p>{price.hostingBasis}</p>{/if}
{#if price.launchOffered}<p class="note">{price.launchNote}</p>{/if}

<style>
  dt { margin-bottom: auto; }
  .net-price { display: block; color: var(--muted); font-size: .86rem; font-weight: 400; }
  .note { color: var(--muted); font-size: .86rem; }
</style>
