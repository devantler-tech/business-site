<script lang="ts">
  import { statisticsConsentCopy } from "../../../src/components/business/visitor-statistics";
  // The footer opens the banner. With `ask` (FEATURE_STATISTICS_QUESTION) it also asks a visitor who has not answered. The privacy notice shows the current choice.
  let { locale, variant, ask = false }: { locale: "en" | "da"; variant: "banner" | "settings"; ask?: boolean } = $props();
  let c = $derived(statisticsConsentCopy[locale]);
  let home = $derived(locale === "da" ? "/da/" : "/");
  const statuses = ["yes", "no", "none", "dnt"] as const;
</script>

{#snippet choices()}
  <div class="choices">
    <button type="button" class="choice" data-statistics-choice="yes">{c.yes}</button>
    <button type="button" class="choice" data-statistics-choice="no">{c.no}</button>
  </div>
{/snippet}

{#if variant === "banner"}
  <section class="statistics-consent banner" data-statistics-consent="banner" data-statistics-ask={ask ? "" : undefined} aria-labelledby="statistics-consent-title" tabindex="-1" hidden>
    <div class="container">
      <div class="banner-heading">
        <h2 id="statistics-consent-title">{c.title}</h2>
        <button type="button" class="dismiss" data-statistics-close>{c.close}</button>
      </div>
      <p>{c.text} <a href={`${home}privacy/#statistics`}>{c.more}</a></p>
      {@render choices()}
    </div>
  </section>
{:else}
  <div class="statistics-consent settings" data-statistics-consent="settings" hidden>
    <p aria-live="polite">{#each statuses as status (status)}<span data-statistics-status={status} hidden>{c.status[status]}</span>{/each}</p>
    {@render choices()}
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
  /* Room to scroll the end of the page clear of the question. */
  :global(body:has([data-statistics-ask]:not([hidden]))) { padding-bottom: 20rem; }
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
  @media (max-width: 520px) {
    .banner { padding-block: .625rem; }
    .banner > .container { width: calc(100% - 1.5rem); }
    .banner .dismiss { min-width: 44px; }
    .banner p { margin-top: .125rem; line-height: 1.35; }
    .banner .choices { gap: .5rem; margin-top: .5rem; }
    .banner .choice { flex: 1 1 7rem; }
  }
</style>
