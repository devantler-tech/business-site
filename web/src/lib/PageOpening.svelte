<script lang="ts">
  import "#lib/supporting.css";
  // The heading and introduction at the top of About and Projects.
  let { title, intro }: { title: string; intro: string } = $props();
</script>

<div class="opening"><h1>{title}</h1><p>{intro}</p></div>

<style>
  .opening { max-width: 820px; padding-bottom: 3rem; }
  h1 { font-size: clamp(2.3rem, 5vw, 4rem); }
  .opening p { font-size: 1.2rem; margin-top: 1.5rem; max-width: 650px; }
</style>
