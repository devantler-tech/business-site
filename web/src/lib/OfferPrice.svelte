<script lang="ts">
  import type { PublishedPrice } from "./offer-page.server";

  let { price }: { price: PublishedPrice } = $props();
</script>

<h3>{price.starting}</h3>
<dl>
  <div><dt>{price.normalLabel}, {price.vatMarker}</dt><dd>{price.normal}</dd></div>
  {#if price.launchOffered}<div><dt>{price.launchLabel}, {price.vatMarker}</dt><dd>{price.launch}</dd></div>{/if}
</dl>
<p>{price.hostingLabel} <b>{price.hosting}</b> {price.vatMarker}{price.hostingExcluded}</p>
{#if price.hostingBasis}<p>{price.hostingBasis}</p>{/if}
{#if price.launchOffered}<p class="note">{price.launchNote}</p>{/if}

<style>
  .note { color: var(--muted); font-size: .86rem; }
</style>
