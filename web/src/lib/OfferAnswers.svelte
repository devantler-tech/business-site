<script lang="ts">
  import type { FaqEntry } from "../../../src/components/business/faq-copy";

  let { title, entries }: { title: string; entries: readonly FaqEntry[] } = $props();
</script>

<section aria-labelledby="answers-title" data-offer-answers>
  <h2 id="answers-title">{title}</h2>
  {#each entries as entry (entry.id)}<h3>{entry.question}</h3><p>{entry.answer}</p>{/each}
</section>
