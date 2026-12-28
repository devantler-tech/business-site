<script lang="ts">
  import { withdrawalCopy } from "../../../src/components/business/business-copy";
  import Shell from "./Shell.svelte";
  import StatisticsConsent from "./StatisticsConsent.svelte";
  import type { LegalKind, LegalPage } from "../../../src/components/business/legal-copy";
  import { visitorStatisticsNotice } from "../../../src/components/business/visitor-statistics";
  // The portal reads the processing agreement from the one <main> that carries its version (#912).
  let { locale, kind, copy, statistics = false, guide = null }: { locale: "en" | "da"; kind: LegalKind; copy: LegalPage; statistics?: boolean; guide?: { href: string; title: string } | null } = $props();
</script>

<Shell {locale} title={copy.title} description={copy.description} page={kind}>
  <main id="main" tabindex="-1" class="container legal-page" data-legal-page={copy.version ? undefined : kind} data-processing-agreement={copy.version} data-offer-profile={copy.offerProfile}>
    <h1>{copy.title}</h1>
    <p class="intro">{copy.intro}</p>
    {#each copy.sections as section}
      <!-- The statistics section carries the settings that change or withdraw the answer. -->
      {@const statisticsSection = statistics && section.title === visitorStatisticsNotice[locale].section.title}
      <section id={statisticsSection ? "statistics" : section.title === withdrawalCopy[locale].section ? "withdrawal" : undefined}>
        <h2>{section.title}</h2>
        {#each section.blocks as block}
          {#if typeof block === "string"}<p>{block}</p>
          {:else if "list" in block}<ul>{#each block.list as item}<li>{item}</li>{/each}</ul>
          {:else}<ul class="links" role="list">{#each block.links as link}<li><a href={link.href}>{link.label}</a></li>{/each}</ul>{/if}
        {/each}
        {#if statisticsSection}<StatisticsConsent {locale} variant="settings" />{/if}
      </section>
    {/each}
    {#if guide}<p class="guide"><a href={guide.href}>{guide.title}</a></p>{/if}
    <p class="updated">{copy.updated}</p>
  </main>
</Shell>

<style>
  .legal-page { padding-block: 4rem; max-width: 760px; }
  h1 { font-size: clamp(2.3rem, 5vw, 4rem); overflow-wrap: anywhere; }
  .intro { margin-top: 1.5rem; font-size: 1.15rem; }
  section { margin-top: 2.5rem; padding-top: 1.5rem; border-top: 1px solid var(--line); }
  h2 { font-size: 1.35rem; overflow-wrap: anywhere; }
  section > * + * { margin-top: 1rem; }
  p, li { overflow-wrap: anywhere; }
  li + li { margin-top: .4rem; }
  ul { padding-left: 1.25rem; }
  ul.links { list-style: none; padding-left: 0; }
  a { display: inline-flex; align-items: center; min-height: 44px; color: var(--accent); text-underline-offset: .2em; }
  .guide { margin-top: 2.5rem; }
  .updated { margin-top: 3rem; color: var(--muted); }
  @media (max-width: 600px) { .legal-page { padding-block: 2.5rem; } }
</style>
