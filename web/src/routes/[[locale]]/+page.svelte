<script lang="ts">
  import CustomerScope from "#lib/CustomerScope.svelte";
  import FilmStage from "#lib/FilmStage.svelte";
  import Shell from "#lib/Shell.svelte";
  import { statisticsEvent, statisticsEvents, type StatisticsEvent } from "../../../../src/components/business/visitor-statistics";
  import { withdrawalCopy, linkedInUrl } from "../../../../src/components/business/business-copy";
  import { homeStructuredData } from "../../../../src/components/business/structured-data";
  import { journalConfig, journalFeedPath } from "../../../../src/components/business/journal-config.js";
  import coachingOriginal from "../../../../src/assets/ascoaching-homepage.jpg?url";
  import { lowerFirst } from "../../../../src/components/business/business-copy";
  import copyScript from "#lib/copy-address.js?url";
  import sharingImage from "virtual:business-sharing";
  import type { load } from "./+page.server";
  let { data }: { data: ReturnType<typeof load> } = $props();
  let t = $derived(data.home);
  let portal = $derived(data.portal);
  let withdrawal = $derived(withdrawalCopy[data.locale]);
  // Click events for contact and sign-in links; no attributes while statistics are off.
  const track = (name: StatisticsEvent, details: Record<string, string> = {}) => statisticsEvent(data.statistics, name, details);
  let home = $derived(data.locale === "da" ? "/da/" : "/");
  const format = (value: number) => new Intl.NumberFormat(data.locale === "da" ? "da-DK" : "en-GB").format(value);
  // "DKK 6,000" in English, "6.000 kr." in Danish.
  const money = (value: number) => data.locale === "en" ? `${t.currency} ${format(value)}` : `${format(value)} ${t.currency}`;
  // The same offers and answers the page shows, as schema.org data for search engines.
  // The logo is the stable /favicon.png route, not a content-hashed asset that changes per build.
  const stableLogo = "/favicon.png";
  let structuredData = $derived(homeStructuredData({
    locale: data.locale, description: data.description, catalogue: t.servicesTitle,
    offers: t.offers.map(({ id, title, description, setup, monthly }) => ({ id, title, description, setup, monthly })),
    faq: data.faq?.entries, email: data.email, logo: stableLogo, image: sharingImage ?? stableLogo, founderSameAs: [linkedInUrl],
  }));
</script>

<svelte:head>
  <link rel="alternate" type="application/rss+xml" href={journalFeedPath[data.danishJournal ? "da" : "en"]}
    title={data.locale === "en" ? journalConfig.title : `${journalConfig.title} (${data.danishJournal ? "dansk" : "engelsk"})`} />
  {@html `<script type="application/ld+json">${structuredData}</script>`}
  {#if data.contactEmail}<script type="module" src={copyScript}></script>{/if}
</svelte:head>

<Shell locale={data.locale} title={data.title} description={data.description} page="home">
  <main id="main" tabindex="-1">
    <section class="hero-scene" aria-labelledby="hero-title">
      <div class="hero-art" aria-hidden="true">
        <enhanced:img src="../../../../src/assets/matrix.png?w=640;1280;1920" alt="" sizes="100vw" />
      </div>
      <div class="hero container">
        <div class="hero-copy">
          <p class="eyebrow">{t.eyebrow}</p>
          <h1 id="hero-title">{#each t.headline.split("\n") as line}<span>{line}</span>{/each}</h1>
          <p class="hero-intro">{t.intro}</p>
          <div class="actions"><a class="button" href="#contact" {...track(statisticsEvents.contact, { location: "hero" })}>{t.primary}<span aria-hidden="true">↗</span></a><a class="text-link" href="#services">{t.secondary}<span aria-hidden="true">↓</span></a></div>
          <p class="availability"><span aria-hidden="true"></span>{t.availability}</p>
        </div>
        <!-- The portrait lies over a corner of the film and makes room while it plays. -->
        <div class="stage">
          <FilmStage locale={data.locale} />
          <aside class="developer" aria-labelledby="developer-name">
            <enhanced:img src="../../../../src/assets/profile.jpg?w=132;264;396" alt="Nikolai Emil Damm" sizes="132px" />
            <div>
              <h2 id="developer-name">Nikolai Emil Damm</h2><p>{t.developerRole}</p>
              <p class="developer-note">{t.developerNote}</p>
              <a class="text-link" href={`${home}about/`}>{t.profile}</a>
            </div>
          </aside>
        </div>
      </div>
    </section>
    <!-- The film and the three steps tell the same story, so it can be watched or read. -->
    <section id="process" class="section container process" aria-labelledby="process-title">
      <div class="section-heading"><h2 id="process-title">{t.film.title}</h2><p>{t.film.text}</p></div>
      <ol>{#each t.steps as step}<li><h3>{step.title}</h3><p>{step.text}</p></li>{/each}</ol>
      <p class="film-note">{t.film.note}</p>
    </section>
    <div class="promise container"><ul>{#each t.promise as item}<li>{item}</li>{/each}</ul></div>
    <section id="quality" data-client-quality data-engineering-quality class="quality container" aria-labelledby="quality-title">
      <div class="section-heading"><p class="eyebrow">{t.qualityEyebrow}</p><h2 id="quality-title">{t.qualityTitle}</h2><p>{t.qualityIntro}</p></div>
      <div class="quality-columns">{#each t.quality as item}<article><h3>{item.title}</h3><p>{item.text}</p></article>{/each}</div>
      <p class="quality-scope">{t.qualityScope}</p>
    </section>
    <section id="services" class="section container" aria-labelledby="services-title">
      <div class="section-heading"><h2 id="services-title">{t.servicesTitle}</h2><p>{t.servicesIntro}</p></div>
      <div class="offers">{#each t.offers as offer}<article class="offer" id={offer.id === "service" && t.integrationOffer ? "offer-service" : offer.id === "app" && t.webAppOffer ? "offer-web-app" : undefined} data-offer={offer.id} data-setup={offer.setup} data-monthly={offer.monthly}>
        <h3>{offer.title}</h3><p class="offer-description">{offer.description}</p>
        <div class="price"><span class="price-label">{t.starting}</span>
          <!-- Each label comes first, then its amount, then the amount without VAT, then what it costs afterwards: the order a screen reader reads. CSS shows the amount on top. -->
          <div class="price-pair"><p class="normal-price"><span>{t.normalLabel}{#if t.vatMarker}, <span class="vat-marker">{t.vatMarker}</span>{/if}</span><b>{money(offer.setup)}</b>{#if offer.net}<span class="net-price">{offer.net.setup}</span>{/if}</p>
            {#if t.launchOffered}<p class="launch-price" data-launch-setup={offer.launchSetup}><span>{t.launchLabel}{#if t.vatMarker}, <span class="vat-marker">{t.vatMarker}</span>{/if}</span><strong>{money(offer.launchSetup)}</strong>{#if offer.net}<span class="net-price">{offer.net.launch}</span>{/if}<span class="launch-after">{t.launchAfter} {money(offer.setup)}{" "}{#if t.vatMarker}(<span class="vat-marker">{t.vatMarker}</span>){/if}</span></p>{/if}</div></div>
        <p class="hosting-price">{t.monthly} <b>{money(offer.monthly)}</b> {t.perMonth}{" "}{#if t.vatMarker}<span class="vat-marker"> {t.vatMarker}</span>{/if}{t.hostingExcluded}{#if offer.net}<span class="net-price">{offer.net.monthly}</span>{/if}</p>
        <ul>{#each offer.includes as item}<li>{item}</li>{/each}</ul>
        <p class="boundary">{offer.boundary}</p><a class="text-link" href="#contact" {...track(statisticsEvents.offer, { offer: offer.id })}>{t.contactAbout} {lowerFirst(offer.title)}<span aria-hidden="true">↗</span></a>
        {#if offer.id === "website" && t.websiteOffer}
          <a class="text-link" href={`${home}websites/`}>{t.websiteOffer}</a>
        {:else if offer.id === "website" && data.websiteQuestions}
          <a class="text-link" href="#faq">{data.websiteQuestions}<span aria-hidden="true">↓</span></a>
        {/if}
        {#if offer.id === "service" && t.integrationOffer}
          <a class="text-link" href={data.locale === "da" ? "/da/integrations/" : "/integrations/"}>{t.integrationOffer}</a>
        {/if}
        {#if offer.id === "app" && t.webAppOffer}
          <a class="text-link" href={`${home}web-apps/`}>{t.webAppOffer}</a>
        {/if}
      </article>{/each}
      <article class="offer" data-offer="other">
        <h3>{t.otherRequest.title}</h3><p class="offer-description">{t.otherRequest.description}</p>
        <p class="assessment">{t.otherRequest.assessment}</p>
        <ul>{#each t.otherRequest.includes as item}<li>{item}</li>{/each}</ul>
        <p class="boundary">{t.otherRequest.boundary}</p><a class="text-link" href="#contact" {...track(statisticsEvents.otherRequest)}>{t.otherRequest.action}<span aria-hidden="true">↗</span></a>
      </article></div>
      {#if t.launchOffered}<p class="launch-note" data-launch-offer>{t.launchNote}</p>{/if}
      <p class="price-note">{t.priceNote}</p>
      <!-- The terms page only exists in a build with company details. -->
      {#if data.companyEnabled}<p class="price-note" data-withdrawal>{withdrawal.text} <a href={`${home}terms/#withdrawal`}>{withdrawal.link}</a>.</p>{/if}
      {#if t.addons}<div class="addons" data-addons><h3>{t.addons.title}</h3><p>{t.addons.intro}</p><ul>{#each t.addons.items as addon}<li data-addon={addon.id} data-price={addon.price}><b>{addon.title}</b>: {data.locale === "en" ? `${t.currency} ` : ""}{format(addon.price)}{data.locale === "da" ? ` ${t.currency}` : ""}{addon.monthly ? ` ${t.addons.perMonth}` : ""}{addon.each ? ` ${t.addons.each}` : ""}<br><span>{addon.description}</span></li>{/each}</ul></div>{/if}
      <div class="scope-notes">
        <div>
          <h3>{t.hostingTitle}</h3>
          {#each t.hostingText as paragraph (paragraph)}
            <p>{paragraph}</p>
          {/each}
          <p class="hosting-location" data-hosting-location>{t.hostingLocation}</p>
          {#if t.hostingOffer}<p data-hosting-offer>{t.hostingOffer.text} <a href={`${home}hosting/`}>{t.hostingOffer.link}</a></p>{/if}
        </div>
        <div><h3>{t.fitTitle}</h3><p>{t.fitText}</p></div>
      </div>
    </section>
    <section id="work" class="work-band" aria-labelledby="work-title">
      <div class="container section">
        <div class="section-heading"><h2 id="work-title">{t.work.heading}</h2><p>{t.work.intro}</p></div>
        <article class="work-example" data-work-example="coaching" data-compact-work>
          <div>
            <p class="eyebrow">{t.work.kind}</p><h3>AS - Coaching, vaner og ro</h3><p class="description">{t.work.text}</p>
            {#if t.workCase}
              <a class="text-link" href={`${home}projects/#${t.workCase.anchor}`}>{t.workCase.label}<span aria-hidden="true">→</span></a>
            {/if}
          </div>
          <a class="work-preview" href={coachingOriginal} target="_blank" rel="noopener">
            <enhanced:img src="../../../../src/assets/ascoaching-homepage.jpg?w=160;240;320;480" alt={t.workPreviewAlt} sizes="(max-width: 520px) 96px, 240px" loading="lazy" />
            <span>{t.workPreviewAction}<span aria-hidden="true">↗</span></span>
          </a>
          <a class="text-link visit" href="https://ascoachingogvaner.dk/">{t.workVisitAction}<span aria-hidden="true">↗</span></a>
        </article>
        <div id="products" class="portfolio-bridge"><p>{t.portfolioBridge}</p><a class="text-link" href={`${home}projects/`}>{t.portfolioLink}<span aria-hidden="true">↗</span></a></div>
      </div>
    </section>
    {#if data.faq}
      <section id="faq" class="section container faq" aria-labelledby="faq-title">
        <div class="section-heading"><h2 id="faq-title">{data.faq.title}</h2></div>
        <div class="faq-list">{#each data.faq.entries as entry (entry.id)}<article data-faq={entry.id}><h3>{entry.question}</h3><p>{entry.answer}</p></article>{/each}</div>
      </section>
    {/if}
    <section id="contact" class="contact-band" aria-labelledby="contact-title">
      <div class="container">
        <h2 id="contact-title">{t.contactTitle}</h2><p>{t.contactText}</p>
        <CustomerScope locale={data.locale} heading="h3" />
        <p>{portal.contactFirst}</p>
        <div class="actions"><a class="button" href={data.inquiryUrl} {...track(statisticsEvents.email, { location: "contact" })}>{t.contactAction}<span aria-hidden="true">↗</span></a>{#if data.companyEnabled}<a class="text-link" href={linkedInUrl} {...track(statisticsEvents.linkedIn)}>{t.contactAlternative}<span aria-hidden="true">↗</span></a>{/if}{#if portal.signUp}<a class="text-link" href={portal.signUp.href}>{portal.signUp.label}</a>{/if}</div>
        {#if data.contactEmail}
          <p class="contact-address">{data.contactEmail}</p>
          <div class="copy-address" data-copy-address hidden>
            <button type="button" class="text-link" data-address={data.contactEmail} data-copied={t.addressCopied} data-failed={t.addressCopyFailed}>{t.copyAddress}</button>
            <span role="status"></span>
          </div>
        {/if}
        <p class="contact-note">{t.contactNote}</p>
        <aside class="client-access" aria-labelledby="client-access-title">
          <div><h3 id="client-access-title">{portal.heading}</h3><p>{portal.instructions}</p></div>
          <a class="text-link" href={portal.href} {...track(statisticsEvents.login, { location: "contact" })}>{portal.login}</a>
        </aside>
      </div>
    </section>
  </main>
</Shell>

<style>
  .vat-marker { font-size: .8rem; }
  h2 { font-size: clamp(1.8rem, 3vw, 2.65rem); }
  h3 { font-size: 1.3rem; letter-spacing: -.025em; }
  .hero-scene { position: relative; isolation: isolate; overflow: hidden; background: var(--canvas); }
  .hero-art { position: absolute; inset: 0; z-index: -2; opacity: var(--art-opacity); }
  .hero-art :global(img) { width: 100%; height: 100%; object-fit: cover; }
  .hero-scene::before { content: ''; position: absolute; inset: 0; z-index: -1; background: linear-gradient(90deg, var(--hero-shield) 10%, transparent 90%), linear-gradient(0deg, var(--canvas), transparent 30%); }
  .hero { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1.35fr); gap: 3.5rem; padding-block: 4rem 3rem; align-items: center; }
  .eyebrow { font-size: .8rem; font-weight: 600; color: var(--accent); margin-bottom: 1.2rem; }
  h1 { font-size: clamp(2.3rem, 3.2vw, 2.85rem); line-height: 1.1; }
  h1 span { display: block; }
  .hero > * { min-width: 0; }
  .hero-intro { max-width: 550px; font-size: 1.1rem; margin-top: 1.6rem; }
  .actions { display: flex; align-items: center; gap: 1.7rem; flex-wrap: wrap; margin-top: 2rem; }
  .button { display: inline-flex; align-items: center; justify-content: center; gap: 1.5rem; min-height: 48px; padding: .85rem 1.25rem; background: var(--accent); border: 1px solid var(--accent); border-radius: 6px; color: var(--accent-ink); font-size: .92rem; font-weight: 600; text-decoration: none; }
  .button:hover { background: var(--accent-hover); border-color: var(--accent-hover); color: var(--accent-ink); }
  .text-link { display: inline-flex; align-items: center; gap: .7rem; min-height: 44px; font-size: .9rem; font-weight: 600; color: var(--accent); text-decoration: none; }
  .text-link:hover { text-decoration: underline; }
  .availability { display: flex; align-items: center; gap: .6rem; font-size: .8rem; margin-top: 1.25rem; }
  .availability span { width: 6px; height: 6px; background: var(--accent); border-radius: 50%; }
  /* On a wide window the film reaches past the text column, up to the edge of the window. */
  .stage { --overlap: 5.5rem; margin-inline-end: calc(-1 * clamp(0rem, 50vw - 580px - 2.5rem, 8rem)); }
  .developer { position: relative; display: grid; grid-template-columns: 132px minmax(0, 1fr); gap: 1.1rem; align-items: start; margin: calc(-1 * var(--overlap)) 0 0 -2.2rem; pointer-events: none; }
  .developer :global(img) { display: block; box-sizing: content-box; width: 132px; height: auto; aspect-ratio: 5 / 6; object-fit: cover; border: 5px solid var(--canvas); border-radius: 18px; transform-origin: 100% 100%; transition: transform .5s cubic-bezier(.3, .7, .2, 1); }
  .stage :global(.film.playing + .developer img) { transform: scale(.46); }
  .developer > div { margin: calc(var(--overlap) + .9rem) 0 0 10px; pointer-events: auto; }
  .developer h2 { font-size: 1.1rem; }
  /* This small text lies on the background picture, where the muted colour is too faint. */
  .developer p { font-size: .8rem; margin-top: .25rem; color: var(--ink); }
  .developer .text-link { font-size: .85rem; }
  .promise ul { display: flex; justify-content: space-between; gap: 1rem; padding: 1.1rem 1.5rem; margin: 0; border-radius: 16px; background: var(--paper); list-style: none; font-size: .85rem; color: var(--muted); }
  .section { padding-block: 5rem; }
  .section-heading { max-width: 730px; margin-bottom: 2.5rem; }
  .section-heading p { margin-top: 1rem; }
  .quality { padding-block: 4rem; }
  .quality-columns { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 1.25rem; }
  .quality-columns article, .scope-notes > div { padding: 1.65rem; border-radius: 16px; background: var(--paper); }
  .quality-columns h3 { font-size: 1.2rem; }
  .quality-columns p { margin-top: .8rem; font-size: .95rem; }
  .quality-scope { max-width: 860px; font-size: .8rem; margin-top: 2rem; }
  .offers { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 1.25rem; }
  .offer { display: flex; flex-direction: column; border: 1px solid var(--line); border-radius: 16px; padding: 1.65rem; background: var(--card); }
  .offer-description { font-size: .9rem; margin-top: .8rem; min-height: 4.5em; }
  .assessment { margin-top: 1.5rem; padding-bottom: 1.3rem; border-bottom: 1px solid var(--line); color: var(--ink); font-size: 1.2rem; font-weight: 600; }
  .price { display: flex; flex-direction: column; margin-top: 1.5rem; }
  .price > span { font-size: .8rem; color: var(--muted); }
  /* Normal and launch prices side by side at the same size; each label sits under its amount and the amount without VAT. */
  .price-pair { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: .5rem 1.25rem; max-width: 32rem; margin-top: .35rem; }
  .normal-price, .launch-price { display: flex; flex-direction: column-reverse; justify-content: flex-end; margin: 0; }
  .price-pair b, .price-pair strong { order: 2; }
  .price-pair .net-price { order: 1; }
  .launch-price .launch-after { order: -1; }
  .hosting-price .net-price { display: block; }
  .price-pair b, .price-pair strong { font-size: clamp(1.3rem, 5.6vw, 2rem); font-weight: 600; letter-spacing: -.05em; line-height: 1.2; white-space: nowrap; }
  .price-pair b { color: var(--price-normal); }
  .price-pair strong { color: var(--accent); }
  .price-pair > p > span { font-size: .74rem; color: var(--muted); max-width: 14rem; }
  .price-pair .vat-marker { font-size: inherit; }
  .hosting-price { margin-top: .9rem; font-size: .8rem; border-bottom: 1px solid var(--line); padding-bottom: 1.3rem; }
  .offer ul { padding-left: 1.1rem; font-size: .86rem; margin-block: 1.35rem; }
  .offer li { padding-left: .15rem; margin-block: .45rem; }
  .offer li::marker { color: var(--accent); }
  .boundary { font-size: .79rem; margin-bottom: 1rem; }
  .offer .text-link { margin-top: auto; }
  .launch-note { font-size: .9rem; margin-top: 1.5rem; max-width: 1000px; padding: 1rem 1.25rem; border: 1px solid var(--accent); border-radius: 8px; }
  .price-note { font-size: .8rem; margin-top: 1.3rem; max-width: 1000px; }
  .addons { margin-top: 2.5rem; }
  .addons h3 { font-size: 1.2rem; }
  .addons > p { font-size: .9rem; margin-top: .6rem; max-width: 1000px; }
  .addons ul { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: .9rem 2.5rem; margin-top: 1.2rem; padding: 0; list-style: none; }
  .addons li { font-size: .9rem; }
  .addons li span { font-size: .85rem; }
  .scope-notes { display: grid; grid-template-columns: 1fr 1fr; gap: 1.25rem; margin-top: 3rem; }
  .scope-notes h3 { font-size: 1.2rem; }
  .scope-notes p { font-size: .9rem; margin-top: .9rem; }
  .work-band { background: var(--paper); }
  .work-example { display: grid; grid-template-columns: minmax(0, 1fr) 240px; gap: 0 2rem; margin-top: 1.5rem; padding: 1.65rem; border-radius: 16px; background: var(--card); }
  .work-example .eyebrow { margin-bottom: .6rem; }
  .description { font-size: .9rem; margin-top: 1rem; max-width: 640px; }
  .work-preview { grid-column: 2; grid-row: 1 / span 2; color: var(--muted); font-size: .8rem; text-decoration: none; cursor: zoom-in; }
  .work-preview :global(img) { display: block; width: 100%; height: auto; border: 1px solid var(--line); border-radius: 8px; }
  .work-preview > span { display: flex; align-items: center; gap: .5rem; min-height: 44px; }
  .work-preview:hover > span { color: var(--accent); text-decoration: underline; }
  .visit { grid-column: 1; grid-row: 2; justify-self: start; align-self: start; margin-top: .5rem; }
  .portfolio-bridge { display: flex; align-items: center; justify-content: space-between; gap: 1rem 3rem; padding-top: 1.5rem; scroll-margin-top: 1.5rem; }
  .portfolio-bridge p { max-width: 650px; font-size: .9rem; }
  .portfolio-bridge a { flex-shrink: 0; }
  .process ol { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 3rem; list-style: none; counter-reset: steps; margin: 0; padding: 0; }
  .film-note { margin-top: 2rem; font-size: .8rem; }
  .process li { counter-increment: steps; }
  .process li::before { content: counter(steps); display: block; color: var(--accent); font-weight: 600; margin-bottom: .5rem; }
  .process li h3 { margin: 0; font-size: 1.05rem; font-weight: 600; }
  .process li p { font-size: .9rem; margin-top: .5rem; }
  .faq-list { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 2.5rem 3rem; }
  .faq h3 { font-size: 1.1rem; }
  .faq p { font-size: .9rem; margin-top: .8rem; }
  .contact-band { background: var(--contact); padding-block: 4.5rem; }
  .contact-band h2 { max-width: 700px; }
  .contact-band p { max-width: 650px; margin-top: 1.3rem; }
  .contact-band .contact-address { margin-top: .75rem; overflow-wrap: anywhere; }
  .copy-address { display: flex; align-items: center; flex-wrap: wrap; gap: 0 1rem; font-size: .9rem; }
  .copy-address[hidden] { display: none; }
  .copy-address button { padding: 0; background: none; border: 0; font-family: inherit; cursor: pointer; }
  .contact-band .contact-note { font-size: .75rem; max-width: 700px; }
  .client-access { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: .75rem 2rem; max-width: 700px; margin-top: 2rem; padding: 1.25rem 1.5rem; border-radius: 16px; background: var(--card); }
  .client-access h3 { font-size: 1.1rem; }
  .client-access p { margin-top: .4rem; font-size: .9rem; }
  @media (prefers-reduced-motion: reduce) { .developer :global(img) { transition: none; } }
  @media (max-width: 1050px) { .hero { gap: 2.5rem; } .developer { margin-left: -1rem; } .offers { gap: .75rem; } .offer { padding: 1.2rem; } }
  /* Too narrow for two columns: the film stands between the headline and the description, and all of it fits
     the first screen of a phone. The name beside the portrait takes over from the greeting. */
  @media (max-width: 900px) {
    .hero { grid-template-columns: minmax(0, 1fr); gap: 0; padding-block: 1.25rem 2rem; reading-flow: grid-order; }
    .hero-copy { display: contents; }
    .stage { order: 1; margin-block-start: 1rem; }
    .hero-intro, .actions, .availability { order: 2; }
    .hero .eyebrow, .developer-note, .developer .text-link { display: none; }
  }
  @media (max-width: 760px) {
    .hero-scene::before { background: linear-gradient(90deg, var(--hero-shield), transparent 170%), linear-gradient(0deg, var(--canvas), transparent 35%); }
    .stage { --overlap: 4rem; }
    .developer { grid-template-columns: 104px minmax(0, 1fr); }
    .developer :global(img) { width: 104px; }
    h1 { font-size: clamp(2.2rem, 8vw, 3.4rem); }
    .promise ul { flex-direction: column; gap: .5rem; }
    .section { padding-block: 3rem; }
    .offers, .scope-notes, .quality-columns, .process ol, .addons ul, .faq-list { grid-template-columns: 1fr; gap: 1.5rem; }
    .portfolio-bridge { flex-direction: column; align-items: flex-start; gap: .5rem; }
    .quality { padding-block: 2.5rem; }
    .offer { padding: 1.5rem; }
    .offer-description { min-height: 0; }
    .scope-notes { margin-top: 2rem; }
    .contact-band { padding-block: 3rem; }
  }
  /* On the smallest phones the portrait stays below the film's button. */
  @media (max-width: 380px) { .stage { --overlap: .75rem; } .stage :global(.film.playing + .developer img) { transform: none; } }
  @media (max-width: 520px) { .work-example { grid-template-columns: minmax(0, 1fr) 96px; gap: 0 1rem; } .work-example h3 { font-size: 1.1rem; } .work-preview > span { font-size: .7rem; } }
</style>
