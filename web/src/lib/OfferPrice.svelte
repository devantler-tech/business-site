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
{#if price.launchOffered}<p class="note">{price.launchNote}</p>{/if}

<style>
  dl { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 16rem), 1fr)); gap: 1rem; max-width: 65ch; margin-top: 1rem; }
  dl > div { display: flex; flex-direction: column; justify-content: space-between; gap: .4rem; border: 1px solid var(--line); border-radius: 6px; padding: 1rem; background: var(--card); }
  dt { color: var(--muted); font-size: .86rem; }
  dd { margin: 0; font-size: 1.6rem; font-weight: 650; }
  .note { color: var(--muted); font-size: .86rem; }
</style>
