<script lang="ts">
  let { title, includes, boundary }: { title: string; includes: readonly string[]; boundary: string } = $props();
</script>

<section aria-labelledby="scope-title" data-website-scope>
  <h2 id="scope-title">{title}</h2>
  <ul>{#each includes as item (item)}<li>{item}</li>{/each}</ul>
  <p>{boundary}</p>
</section>
