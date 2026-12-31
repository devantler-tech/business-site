<script lang="ts">
  import Shell from "#lib/Shell.svelte";
  import "#lib/offer-page.css";
  import exampleScript from "../../../../../../src/components/business/integration-example.js?url";
  import type { PageProps } from "./$types";

  let { data }: PageProps = $props();
  let copy = $derived(data.copy);
</script>

<svelte:head><script src={exampleScript} type="module"></script></svelte:head>

<Shell locale={data.locale} title={copy.title} description={copy.description} page="integrations/example">
  <main id="main" tabindex="-1" class="container offer-page">
    <h1>{copy.title}</h1>
    <p>{copy.intro}</p>
    <p>{copy.note}</p>
    <div class="example" data-integration-example={JSON.stringify(copy.script)}>
      <p data-example-fallback>{copy.fallback}</p>
      <div class="controls" data-example-controls hidden>
        <button type="button">{copy.order}</button>
        <button type="button">{copy.orderSilent}</button>
      </div>
      <p class="told" role="status"></p>
      <div class="systems">
        <table>
          <caption>{copy.shop}</caption>
          <thead><tr><th scope="col">{copy.columns.order}</th><th scope="col">{copy.columns.item}</th><th scope="col">{copy.columns.state}</th></tr></thead>
          <tbody></tbody>
        </table>
        <table>
          <caption>{copy.accounts}</caption>
          <thead><tr><th scope="col">{copy.columns.order}</th><th scope="col">{copy.columns.net}</th><th scope="col">{copy.columns.vat}</th></tr></thead>
          <tbody></tbody>
        </table>
      </div>
    </div>
    <h2>{copy.realTitle}</h2>
    <p>{copy.real}</p>
    <p class="actions"><a class="inquiry" href={data.inquiry.href}>{data.inquiry.label}</a><a href={data.priceHref}>{copy.price}</a></p>
  </main>
</Shell>

<style>
  .example { margin-block: 2rem 3rem; }
  .controls { display: flex; flex-wrap: wrap; gap: .75rem; }
  button { min-height: 44px; padding: .55rem 1rem; font: inherit; font-weight: 650; color: var(--accent); background: transparent; border: 1px solid currentColor; border-radius: 6px; cursor: pointer; }
  button:focus-visible { outline: 3px solid var(--accent); outline-offset: 3px; }
  .told { min-height: 3.2em; margin-block-end: 1.5rem; }
  .systems { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 1.5rem; align-items: start; }
  table { inline-size: 100%; min-block-size: 9rem; padding: 1.25rem; border-collapse: separate; border-spacing: 0; background: var(--card); border: 1px solid var(--line); border-radius: 16px; font-size: .95rem; }
  caption { padding-block-end: .5rem; font-weight: 650; text-align: start; }
  thead { color: var(--muted); font-size: .85rem; }
  .systems :global(:is(th, td)) { padding: .5rem .5rem .5rem 0; text-align: start; vertical-align: top; overflow-wrap: anywhere; border-block-end: 1px solid var(--line); }
  .systems :global(tr > :first-child) { white-space: nowrap; }
  [hidden] { display: none; }
  @media (max-width: 760px) { .systems { grid-template-columns: minmax(0, 1fr); } }
</style>
