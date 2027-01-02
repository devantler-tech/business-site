<script lang="ts">
  import CustomerScope from "#lib/CustomerScope.svelte";
  import PageOpening from "#lib/PageOpening.svelte";
  import ServiceVisual from "#lib/ServiceVisual.svelte";
  import Shell from "#lib/Shell.svelte";
  import WorkshopDemo from "#lib/WorkshopDemo.svelte";
  import revealScript from "../../../../../src/components/business/project-reveal.js?url";
  import workshopScript from "../../../../../src/components/business/workshop-demo.js?url";
  import desktop from "../../../../../src/assets/ksail-desktop.png?enhanced";
  import type { load } from "./+page.server";
  let { data }: { data: ReturnType<typeof load> } = $props();
  let home = $derived(data.locale === "da" ? "/da/" : "/");
  let ksail = $derived(data.products.find(product => product.repository === "ksail"));
  let tools = $derived(data.products.filter(product => product.repository !== "ksail"));
</script>

{#snippet anchors(ids: readonly string[])}
  {#each ids as id (id)}<span class="legacy-anchor" {id} aria-hidden="true"></span>{/each}
{/snippet}

<svelte:head>
  <script src={revealScript} defer></script>
  {#if data.workshop}<script src={workshopScript} defer></script>{/if}
</svelte:head>
<Shell locale={data.locale} title={data.title} description={data.description} page="projects">
  <main id="main" tabindex="-1" class="container projects-page">
    <PageOpening title={data.title} intro={data.text.pageIntro} />
    <div data-client-portfolio data-featured-portfolio>
      <section aria-labelledby="family-title">
        {@render anchors(["-self-hosted-personal-apps", "️-platform---"])}
        <div class="section-heading"><h2 id="family-title">{data.text.work}</h2><p>{data.text.intro}</p></div>
        <article class="example" id={data.caseStudy?.anchor} data-case={data.caseStudy ? "" : undefined} data-example="websites">
          <ServiceVisual service="websites" locale={data.locale} />
          <div>
            <p class="kind">{data.work.kind}</p>
            <h3>AS - Coaching, vaner og ro</h3>
            <p>{data.work.text}</p>
            {#if data.caseStudy}<p>{data.caseStudy.detail}</p>{/if}
            <p class="actions"><a class="button" href="https://ascoachingogvaner.dk/">{data.workVisitAction}<span aria-hidden="true">↗</span></a><a href={data.serviceLinks.websites}>{data.text.services.websites}<span aria-hidden="true">→</span></a></p>
            {#if data.caseStudy}<p class="ask"><a href={data.caseStudy.inquiryUrl}>{data.caseStudy.inquiryLabel}</a></p>{/if}
          </div>
        </article>
        {#if data.workshop}
          <article class="example" id="workshop-web-app" data-case data-example="web-apps">
            <ServiceVisual service="web-apps" locale={data.locale} />
            <div>
              <p class="kind">{data.workshop.copy.kind}</p>
              <h3>{data.workshop.copy.title}</h3>
              <p>{data.workshop.copy.detail}</p>
              <p class="actions"><a class="button" href="#workshop-demo">{data.workshop.copy.tryDemo}<span aria-hidden="true">↓</span></a><a href={data.serviceLinks["web-apps"]}>{data.text.services["web-apps"]}<span aria-hidden="true">→</span></a></p>
              <p class="ask"><a href={data.workshop.inquiryUrl}>{data.workshop.copy.inquiryLabel}</a></p>
            </div>
            <WorkshopDemo copy={data.workshop.copy} />
          </article>
        {/if}
        {#if data.bookkeeper}
          <article class="example" id="bookkeeper-integration" data-case data-example="integrations">
            <ServiceVisual service="integrations" locale={data.locale} />
            <div>
              <p class="kind">{data.bookkeeper.kind}</p>
              <h3>{data.bookkeeper.title}</h3>
              <p>{data.bookkeeper.detail}</p>
              <p class="actions"><a class="button" href={data.bookkeeper.url}>{data.bookkeeper.sourceLabel}<span aria-hidden="true">↗</span></a><a href={data.serviceLinks.integrations}>{data.text.services.integrations}<span aria-hidden="true">→</span></a></p>
              <p class="ask"><a href={data.bookkeeper.inquiryUrl}>{data.bookkeeper.inquiryLabel}</a></p>
            </div>
          </article>
        {/if}
        {#if data.caseStudy || data.workshop || data.bookkeeper}
          <p data-project-inquiry-contact>{data.inquiryFallback}</p>
        {/if}
      </section>
      <section aria-labelledby="open-title">
        {@render anchors(["technical-title", "technical-projects", "more-public-products", "engineering-checks", "research", "research-title", "-data-product-", "-exploration-of-state-of-the-art-technology-architectures-and-tools-to-create-future-proof-data-spaces", ...data.hiddenAnchors])}
        <div class="section-heading"><h2 id="open-title">{data.text.tools}</h2><p>{data.text.toolsIntro}</p></div>
        {#if ksail}
          <article class="spotlight" data-public-product="ksail" data-stars={ksail.stars} data-ksail-presentation>
            <div>
              {@render anchors(ksail.anchors)}
              <h3>{ksail.name}</h3>
              <p class="lead">{ksail.description}</p>
              <p class="actions"><a class="button" href="https://ksail.devantler.tech">{data.labels.productVisit}<span aria-hidden="true">↗</span></a><a href="https://github.com/devantler-tech/ksail">{data.text.project}<span class="sr-only">: {ksail.name}</span><span aria-hidden="true">↗</span></a></p>
              <p class="terms">{ksail.terms}</p>
            </div>
            <a class="screen" data-ksail-detail href={desktop.img.src} target="_blank" rel="noopener">
              <enhanced:img src="../../../../../src/assets/ksail-desktop.png?w=640;1100;1600" alt={data.ksail.privacy} sizes="(max-width: 900px) 90vw, 680px" loading="lazy" />
              <span class="sr-only">{data.ksail.detail} ({data.ksail.newTab})</span>
            </a>
            <ol data-ksail-workflow>{#each data.ksail.steps as step (step.title)}<li><h4>{step.title}</h4><p>{step.body}</p></li>{/each}</ol>
          </article>
        {/if}
        <div class="tools">
          {#each tools as product (product.repository)}
            <article data-public-product={product.repository} data-stars={product.stars}>
              {@render anchors(product.anchors)}
              <h3>{product.name}</h3><p>{product.description}</p>
              <p class="actions">
                {#if product.repository === "khoist"}<a href="https://khoist.devantler.tech/">{data.text.khoistDocs}<span aria-hidden="true">↗</span></a>{/if}
                {#if product.repository === "agent-plugins" && data.agentPluginsSetupLabel}
                  <a href="https://github.com/devantler-tech/agent-plugins/blob/main/docs/installation.md">{data.agentPluginsSetupLabel}<span aria-hidden="true">↗</span></a>
                {/if}
                <a href={`https://github.com/devantler-tech/${product.repository}`}>{data.text.project}<span class="sr-only">: {product.name}</span><span aria-hidden="true">↗</span></a>
              </p>
              {#if product.terms}<p class="terms">{product.terms}</p>{/if}
            </article>
          {/each}
        </div>
        <p class="scope">{data.text.reuse}</p>
        <p class="actions">
          <a href="https://github.com/orgs/devantler-tech/repositories">{data.text.wider}<span aria-hidden="true">↗</span></a>
          <a href="/blog/">{data.labels.journal}<span aria-hidden="true">→</span></a>
          {#if data.sponsorship}<a href={data.sponsorship.url} rel="noreferrer">{data.sponsorship.label}<span aria-hidden="true">↗</span></a>{/if}
        </p>
      </section>
    </div>
    <div class="closing"><CustomerScope locale={data.locale} href={`${home}#contact`} label={data.contact} /></div>
  </main>
</Shell>

<style>
  .projects-page { padding-block: clamp(2.5rem, 5vw, 4.5rem); }
  section { padding-block: clamp(1.5rem, 4vw, 3rem); scroll-margin-top: 1.5rem; }
  .legacy-anchor { display: block; scroll-margin-top: 1.5rem; }
  .section-heading { max-width: 710px; margin-bottom: 2rem; }
  .section-heading p { margin-top: .75rem; font-size: 1.05rem; }
  h2 { font-size: clamp(1.8rem, 3vw, 2.65rem); }
  .example { display: grid; grid-template-columns: minmax(0, 1.15fr) minmax(0, 1fr); gap: 2rem 4rem; align-items: center; padding-block: clamp(1.5rem, 4vw, 3rem); scroll-margin-top: 1.5rem; }
  /* Every other picture stands on the right. The reading order stays the same. */
  .example:nth-of-type(even) > :global(.stage) { order: 1; }
  .example > :global(details) { grid-column: 1 / -1; order: 2; }
  .kind { font-size: .85rem; font-weight: 600; color: var(--accent); }
  .example h3 { margin-top: .6rem; font-size: clamp(1.5rem, 2.6vw, 2.1rem); }
  .example p:not(.kind, .actions, .ask) { margin-top: 1rem; }
  .actions { display: flex; flex-wrap: wrap; align-items: center; gap: .75rem 1.75rem; margin-top: 1.5rem; }
  .actions a, .ask a { display: inline-flex; align-items: center; gap: .6rem; min-height: 44px; font-size: .92rem; font-weight: 600; color: var(--accent); text-decoration: none; }
  .actions a:hover, .ask a:hover { text-decoration: underline; }
  .actions .button { min-height: 48px; padding: .7rem 1.2rem; border-radius: 6px; background: var(--accent); color: var(--accent-ink); }
  .actions .button:hover { background: var(--accent-hover); color: var(--accent-ink); text-decoration: none; }
  .ask { margin-top: .35rem; }
  .ask a { font-weight: 400; color: var(--muted); text-decoration: underline; }
  /* Always dark, like the pictures above. */
  .spotlight { --ink: #eef6f0; --muted: #b1c1b6; --accent: #39ff14; --accent-hover: #7aff6e; --accent-ink: #08220d; display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1.5fr); gap: 2.5rem 3rem; align-items: center; padding: clamp(1.5rem, 4vw, 3.5rem); border-radius: 24px; background: radial-gradient(120% 120% at 90% 0%, #174f2c 0%, #0d2316 50%, #0a130e 100%); color: var(--ink); overflow: hidden; }
  .spotlight h3 { font-size: clamp(2.4rem, 4vw, 3.4rem); }
  .lead { margin-top: 1rem; font-size: 1.1rem; }
  .screen { display: block; border-radius: 12px; overflow: hidden; box-shadow: 0 30px 60px -20px #000c, 0 0 0 1px #ffffff24; cursor: zoom-in; }
  .screen :global(img) { display: block; width: 100%; height: auto; }
  .spotlight ol { grid-column: 1 / -1; display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 1.25rem 3rem; margin: 0; padding: 0; list-style: none; }
  .spotlight h4 { margin: 0; font-size: 1rem; font-weight: 600; }
  .spotlight li p { margin-top: .3rem; font-size: .92rem; }
  .terms { margin-top: .5rem; font-size: .8rem; }
  .tools { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 1.25rem; margin-top: 1.25rem; }
  .tools article { padding: 1.75rem; border-radius: 16px; background: var(--paper); }
  .tools h3 { font-size: 1.25rem; overflow-wrap: anywhere; }
  .tools article > p:not(.actions, .terms) { margin-top: .6rem; font-size: .95rem; }
  .tools .actions { margin-top: .75rem; }
  .scope { margin-top: 1.5rem; font-size: .85rem; }
  .closing { margin-top: 1rem; padding: clamp(1.5rem, 4vw, 3.5rem); border-radius: 24px; background: var(--contact); }
  .closing :global(.customer-scope) { margin-block: 0; }
  .closing :global(.contact-link) { text-decoration: none; }
  .closing :global(.customer-scope h2) { font-size: clamp(1.6rem, 2.8vw, 2.2rem); }
  @media (max-width: 900px) {
    .example, .spotlight { grid-template-columns: minmax(0, 1fr); }
    .example:nth-of-type(even) > :global(.stage) { order: 0; }
  }
  @media (max-width: 640px) {
    .tools, .spotlight ol { grid-template-columns: minmax(0, 1fr); }
  }
</style>
