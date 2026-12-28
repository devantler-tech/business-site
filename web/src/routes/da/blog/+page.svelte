<script lang="ts">
  import JournalArchive from "#lib/JournalArchive.svelte";
  import type { PageProps } from "./$types";
  let { data }: PageProps = $props();
</script>

<JournalArchive {data} locale="da" />
