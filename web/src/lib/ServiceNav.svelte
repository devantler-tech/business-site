<script lang="ts">
  import { serviceNavigation, type Service } from "../../../src/components/business/service-navigation";

  // Shows a visitor on a service page where they are, and what else there is.
  let { locale, home, services, current, exact }: { locale: "en" | "da"; home: string; services: readonly Service[]; current: Service; exact: boolean } = $props();
  let t = $derived(serviceNavigation[locale]);
</script>

<nav class="service-nav" aria-label={t.label}>
  <ul class="container">
    {#each services as service (service)}
      <li><a href={`${home}${service}/`} aria-current={service === current ? (exact ? "page" : "location") : undefined}>{t.services[service].title}</a></li>
    {/each}
    <li class="prices"><a href={`${home}#services`}>{t.prices.title}</a></li>
  </ul>
</nav>

<style>
  .service-nav { border-bottom: 1px solid var(--line); background: var(--canvas); }
  ul { display: flex; flex-wrap: wrap; gap: 0 1.75rem; padding: 0; list-style: none; margin-block: 0; }
  a { display: inline-flex; align-items: center; min-height: 48px; font-size: .875rem; color: var(--muted); text-decoration: none; border-bottom: 2px solid transparent; }
  a:hover { color: var(--accent); }
  [aria-current] { color: var(--ink); font-weight: 600; border-bottom-color: var(--accent); }
  .prices { margin-left: auto; }
  /* The menu has the prices too, so the bar stays on one line on a phone. */
  @media (max-width: 520px) { ul { gap: 0 1.25rem; } .prices { display: none; } }
</style>
