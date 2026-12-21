<script lang="ts">
  import { statisticsConsentCopy } from "../../../src/components/business/visitor-statistics";
  // The footer opens the banner on request. The privacy notice shows the current choice.
  let { locale, variant }: { locale: "en" | "da"; variant: "banner" | "settings" } = $props();
  let c = $derived(statisticsConsentCopy[locale]);
  let home = $derived(locale === "da" ? "/da/" : "/");
  const statuses = ["yes", "no", "none", "dnt"] as const;
</script>

{#if variant === "banner"}
  <section class="statistics-consent banner" data-statistics-consent="banner" aria-labelledby="statistics-consent-title" tabindex="-1" hidden>
    <div class="container">
      <div class="banner-heading">
        <h2 id="statistics-consent-title">{c.title}</h2>
        <button type="button" class="dismiss" data-statistics-close>{c.close}</button>
      </div>
      <p>{c.text} <a href={`${home}privacy/#statistics`}>{c.more}</a></p>
      <div class="choices">
        <button type="button" class="choice" data-statistics-choice="yes">{c.yes}</button>
        <button type="button" class="choice" data-statistics-choice="no">{c.no}</button>
      </div>
    </div>
  </section>
{:else}
  <div class="statistics-consent settings" data-statistics-consent="settings" hidden>
    <p aria-live="polite">{#each statuses as status (status)}<span data-statistics-status={status} hidden>{c.status[status]}</span>{/each}</p>
    <div class="choices">
      <button type="button" class="choice" data-statistics-choice="yes">{c.yes}</button>
      <button type="button" class="choice" data-statistics-choice="no">{c.no}</button>
    </div>
  </div>
{/if}

<style>
  .banner {
    position: fixed;
    inset: auto 0 0 0;
    z-index: 20;
    padding-block: 1.25rem;
    background: var(--canvas);
    border-top: 1px solid var(--line);
    box-shadow: 0 -8px 24px rgb(0 0 0 / 25%);
  }
  .banner:focus { outline: 2px solid var(--accent); outline-offset: -2px; }
  .banner h2 { font-size: 1.1rem; }
  .banner-heading { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .5rem; }
  .dismiss {
    min-height: 44px;
    background: transparent;
    border: 0;
    color: var(--ink);
    font: inherit;
    text-decoration: underline;
    text-underline-offset: .2em;
    cursor: pointer;
  }
  .banner p { margin-top: .5rem; max-width: 70ch; }
  .banner a { color: var(--accent); text-underline-offset: .2em; }
  .settings > * + * { margin-top: 1rem; }
  .choices { display: flex; flex-wrap: wrap; gap: .75rem; margin-top: 1rem; }
  /* Both answers are equal: same size, colour and weight, neither pre-selected. */
  .choice {
    min-width: 7rem;
    min-height: 48px;
    padding: .7rem 1.25rem;
    background: transparent;
    border: 1px solid var(--accent);
    border-radius: 6px;
    color: var(--ink);
    font: inherit;
    font-size: .95rem;
    font-weight: 600;
    cursor: pointer;
  }
  .choice:hover { border-color: var(--accent-hover); }
  .choice:focus-visible, .dismiss:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
</style>
