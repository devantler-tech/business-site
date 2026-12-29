<script lang="ts">
  type Link = { href: string; title: string };

  let { guides, example }: {
    guides: readonly Link[];
    example?: (Link & { text?: string }) | null;
  } = $props();
</script>

{#if example}
  {#if example.text !== undefined}<p>{example.text}</p>{/if}
  <p><a href={example.href}>{example.title}</a></p>
{/if}
{#each guides as guide (guide.href)}<p><a href={guide.href}>{guide.title}</a></p>{/each}
