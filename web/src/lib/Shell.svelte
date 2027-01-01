<script lang="ts">
  import "#lib/supporting.css";
  import type { Snippet } from "svelte";
  import { getContext } from "svelte";
  import { businessFrameContext, type BusinessFrame } from "./business-frame";
  import ServiceIcon from "./ServiceIcon.svelte";
  import ServiceNav from "./ServiceNav.svelte";
  import TrustpilotLink from "./TrustpilotLink.svelte";
  import themeScript from "../../../src/components/business/theme.js?url";
  import consentScript from "../../../src/components/business/statistics-consent.js?url";
  import StatisticsConsent from "./StatisticsConsent.svelte";
  import favicon from "../../../public/favicon.png?url";
  import logoDark from "../../../src/assets/brand/devantler-tech-logo-dark.svg?url";
  import logoLight from "../../../src/assets/brand/devantler-tech-logo-light.svg?url";
  import shareEn from "../../../src/assets/brand/share-en.jpg?url";
  import shareDa from "../../../src/assets/brand/share-da.jpg?url";
  import shareWebsitesEn from "../../../src/assets/brand/share-websites-en.jpg?url";
  import shareWebsitesDa from "../../../src/assets/brand/share-websites-da.jpg?url";
  import shareWebAppsEn from "../../../src/assets/brand/share-web-apps-en.jpg?url";
  import shareWebAppsDa from "../../../src/assets/brand/share-web-apps-da.jpg?url";
  import shareIntegrationsEn from "../../../src/assets/brand/share-integrations-en.jpg?url";
  import shareIntegrationsDa from "../../../src/assets/brand/share-integrations-da.jpg?url";
  import { portalCopy } from "../../../src/components/business/portal-copy";
  import { serviceNavigation, type Service } from "../../../src/components/business/service-navigation";
  import { shareCards, type ShareCard } from "../../../src/components/business/share-cards";
  import { statisticsConsentCopy, statisticsEvent, statisticsEvents, trackerAttributes, type StatisticsEvent } from "../../../src/components/business/visitor-statistics";
  let {
    locale,
    title,
    description,
    page = "about",
    journalPage = 1,
    journalSlug = "",
    customSocialMetadata = false,
    listed = true,
    translated = false,
    children,
  }: { locale: "en" | "da"; title: string; description: string; page?: "home" | "about" | "projects" | "integrations" | "integrations/example" | "hosting" | "web-apps" | "websites" | "websites/coaches-and-therapists" | "website-check" | "company" | "privacy" | "terms" | "processing-agreement" | "journal"; journalPage?:number; journalSlug?:string; customSocialMetadata?:boolean; listed?:boolean; translated?:boolean; children: Snippet } = $props();
  const frame = getContext<() => BusinessFrame>(businessFrameContext);
  let business = $derived(frame());
  // Click events for contact and sign-in links; no attributes while statistics are off. The
  // tracker sends them only after a yes, so before it they are inert markup.
  const track = (name: StatisticsEvent, details: Record<string, string> = {}) => statisticsEvent(business.statistics, name, details);
  const words = {
    en: {
      skip: "Skip to content",
      navigation: "Main navigation",
      menu: "Menu",
      practical: "Practical",
      services: "Services & prices",
      projects: "Projects",
      about: "About",
      journal: "Journal",
      contact: "Get in touch",
      appearance: "Appearance",
      system: "System",
      light: "Light",
      dark: "Dark",
      identity: "Nikolai Emil Damm’s one-person software business on Funen, Denmark.",
      shareImage: shareEn,
      shareText: "I build websites and useful software",
      portrait: "Portrait of Nikolai Emil Damm.",
      servicePictures: { websites: shareWebsitesEn, "web-apps": shareWebAppsEn, integrations: shareIntegrationsEn },
    },
    da: {
      skip: "Spring til indhold",
      navigation: "Hovednavigation",
      menu: "Menu",
      practical: "Praktisk",
      services: "Ydelser og priser",
      projects: "Projekter",
      about: "Om virksomheden",
      journal: "Journal (engelsk)",
      contact: "Kontakt",
      appearance: "Udseende",
      system: "System",
      light: "Lys",
      dark: "Mørk",
      identity: "En softwarevirksomhed på Fyn, drevet af Nikolai Emil Damm.",
      shareImage: shareDa,
      shareText: "Jeg bygger hjemmesider og nyttig software",
      portrait: "Portræt af Nikolai Emil Damm.",
      servicePictures: { websites: shareWebsitesDa, "web-apps": shareWebAppsDa, integrations: shareIntegrationsDa },
    },
  };
  let t = $derived(words[locale]);
  let portal = $derived(portalCopy[locale]);
  let home = $derived(locale === "da" ? "/da/" : "/");
  let publishedHome = $derived(`https://devantler.tech${home}`);
  // The Danish list opens with the first Danish post. Until then the menu leads to the English one.
  let danishList = $derived(locale === "da" && business.danishJournal);
  // Journal pages are in English, except the list and the posts that also have a Danish version.
  let englishOnly = $derived(page === "journal" && !translated);
  // The service this page belongs to. The pages for coaches and about the free check are about websites.
  const serviceOf: Partial<Record<typeof page, Service>> = {
    websites: "websites", "websites/coaches-and-therapists": "websites", "website-check": "websites", "web-apps": "web-apps", integrations: "integrations", "integrations/example": "integrations", hosting: "hosting",
  };
  let service = $derived(serviceOf[page]);
  let serviceWords = $derived(serviceNavigation[locale]);
  // A link to a service, or to a page below it, shows that service. The free check sells nothing, so it keeps the general picture.
  const cardOf: Partial<Record<typeof page, ShareCard>> = {
    websites: "websites", "websites/coaches-and-therapists": "websites", "web-apps": "web-apps", integrations: "integrations", "integrations/example": "integrations",
  };
  let card = $derived(cardOf[page]);
  let share = $derived({
    image: card ? t.servicePictures[card] : t.shareImage,
    alt: `Devantler Tech: ${card ? shareCards[locale][card] : t.shareText}. ${t.portrait}`,
  });
  let suffix = $derived(page === "home" ? "" : page === "journal" ? `blog/${journalSlug ? `${journalSlug}/` : journalPage > 1 ? `${journalPage}/` : ""}` : `${page}/`);
</script>

<svelte:head>
  <title>{title} | Devantler Tech</title><meta name="description" content={description} />
  {#if !listed}<meta name="robots" content="noindex" />{/if}
  {#if !customSocialMetadata}
    <meta property="og:title" content={`${title} | Devantler Tech`} /><meta property="og:description" content={description} />
    <meta property="og:type" content="website" /><meta property="og:url" content={`${publishedHome}${suffix}`} />
    <meta property="og:locale" content={locale === "da" ? "da_DK" : "en_GB"} />
    {#if listed && !englishOnly}
      <meta property="og:locale:alternate" content={locale === "da" ? "en_GB" : "da_DK"} />
    {/if}
    <meta property="og:image" content={`https://devantler.tech${share.image}`} /><meta property="og:image:alt" content={share.alt} />
    <meta property="og:image:width" content="1200" /><meta property="og:image:height" content="630" />
    <meta name="twitter:card" content="summary_large_image" />
  {/if}
  <link rel="canonical" href={`${publishedHome}${suffix}`} />
  <link rel="alternate" hreflang="en" href={`https://devantler.tech/${suffix}`} />
  {#if !englishOnly}<link rel="alternate" hreflang="da" href={`https://devantler.tech/da/${suffix}`} />{/if}
  <link rel="alternate" hreflang="x-default" href={`https://devantler.tech/${suffix}`} />
  <link rel="sitemap" href="/sitemap-index.xml" /><link rel="icon" type="image/png" href={favicon} />
  <script src={themeScript}></script>
  <!-- The consent controller is local and sends nothing; it starts the tracker only after a yes. -->
  {#if business.statistics}<script defer src={consentScript}></script>{/if}
</svelte:head>

<a class="skip" href="#main">{t.skip}</a>
{#if business.statistics}
  <!-- The privacy page asks in its own statistics section instead of a banner. -->
  {#if page !== "privacy"}<StatisticsConsent {locale} variant="banner" ask={business.statisticsQuestion} />{/if}
  <!-- Inert until a yes: template content is never fetched or run. Attributes are written out:
       a spread would add inline load handlers to the element. -->
  <template data-statistics-tracker><script defer src={trackerAttributes.src} data-website-id={trackerAttributes["data-website-id"]}
      data-domains={trackerAttributes["data-domains"]} data-do-not-track={trackerAttributes["data-do-not-track"]}
      data-exclude-search={trackerAttributes["data-exclude-search"]} data-exclude-hash={trackerAttributes["data-exclude-hash"]}
      data-before-send={trackerAttributes["data-before-send"]}></script></template>
{/if}
<header>
  <div class="business-header container">
    <a href={home} class="brand" aria-label="Devantler Tech"
      ><img class="brand-logo brand-logo-dark" src={logoDark} alt="" width="573" height="108" /><img
        class="brand-logo brand-logo-light" src={logoLight} alt="" width="573" height="108" /></a
    >
    <button type="button" class="menu-button" popovertarget="site-menu">
      <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true"><path d="M4 7h16M4 12h16M4 17h16" /></svg><span>{t.menu}</span>
    </button>
    <!-- One navigation for every screen: a row on a computer, and a panel the button opens on a phone. The browser's popover opens and closes it without a script. -->
    <nav id="site-menu" popover aria-label={t.navigation}>
      {#if business.services.length > 0}
        <div class="services">
          <button type="button" class="services-button" class:current={service !== undefined} popovertarget="services-menu">{serviceWords.menu}<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6" /></svg></button>
          <ul id="services-menu" popover>
            {#each business.services as item (item)}
              <li><a href={`${home}${item}/`} aria-current={service === item ? (page === item ? "page" : "location") : undefined}><ServiceIcon name={item} /><span><b>{serviceWords.services[item].title}</b><small>{serviceWords.services[item].text}</small></span></a></li>
            {/each}
            <li><a href={`${home}#services`}><ServiceIcon name="prices" /><span><b>{serviceWords.prices.title}</b><small>{serviceWords.prices.text}</small></span></a></li>
          </ul>
        </div>
      {:else}<a href={`${home}#services`}>{t.services}</a>{/if}
      <a href={`${home}projects/`} aria-current={page === "projects" ? "page" : undefined}>{t.projects}</a>
      <a href={`${home}about/`} aria-current={page === "about" ? "page" : undefined}>{t.about}</a>
      <a href={danishList ? "/da/blog/" : "/blog/"} aria-current={page === "journal" ? (journalSlug || journalPage > 1 ? "location" : "page") : undefined}>{danishList ? "Journal" : t.journal}</a>
      <a href={`${home}#contact`} {...track(statisticsEvents.contact, { location: "header" })}>{t.contact}</a>
      <a class="client-login" href={portal.href} {...track(statisticsEvents.login, { location: "header" })}>{portal.login}</a>
      <div id="theme-control" hidden>
        <label class="sr-only" for="theme-select">{t.appearance}</label><select id="theme-select"
          ><option value="auto">{t.system}</option><option value="light">{t.light}</option><option value="dark"
            >{t.dark}</option
          ></select
        >
      </div>
    </nav>
    <div class="languages" role="group" aria-label={locale === "da" ? "Vælg sprog" : "Choose language"}>
      <a href={`/${suffix}`} lang="en" aria-current={locale === "en" ? "page" : undefined}>EN</a><span aria-hidden="true"
        >/</span
      ><a href={`/da/${englishOnly ? "" : suffix}`} lang={englishOnly ? "en" : "da"} aria-label={englishOnly ? "DA (Danish business homepage)" : undefined} aria-current={locale === "da" ? "page" : undefined}>DA</a>
    </div>
  </div>
</header>
{#if service !== undefined && business.services.includes(service)}<ServiceNav {locale} {home} services={business.services} current={service} exact={page === service} />{/if}
{@render children()}
<footer data-business-footer class="container">
  <div><a class="brand" href={home}>Devantler Tech</a>
    <p>{business.footer.identity}</p><p>{business.footer.note}</p>
    {#if business.identity}<p>CVR {business.identity.cvr} · {business.footer.registration}</p><a class="company-email" href={business.inquiryUrl} {...track(statisticsEvents.email, { location: "footer" })}>{business.identity.email}</a>{/if}
    <span data-release-version="footer" hidden></span>
  </div>
  <div class="footer-actions">
    <div class="footer-links">
      {#if business.services.length > 0}
        <ul aria-label={serviceWords.menu}>
          <li aria-hidden="true">{serviceWords.menu}</li>
          {#each business.services as item (item)}<li><a href={`${home}${item}/`}>{serviceWords.services[item].title}</a></li>{/each}
          <li><a href={`${home}#services`}>{serviceWords.prices.title}</a></li>
        </ul>
      {/if}
      <ul aria-label="Devantler Tech">
        <li aria-hidden="true">Devantler Tech</li>
        <li><a href={`${home}about/`}>{business.footer.about}</a></li>
        <li><a href={`${home}projects/`}>{business.footer.projects}</a></li>
        <li><a href={danishList ? "/da/blog/" : "/blog/"}>{danishList ? "Journal" : t.journal}</a></li>
        <li><a href={`${home}#contact`} {...track(statisticsEvents.contact, { location: "footer" })}>{business.footer.contact}</a></li>
        <li><a href={portal.href} {...track(statisticsEvents.login, { location: "footer" })}>{portal.login}</a></li>
      </ul>
      {#if business.identity}
        <ul aria-label={t.practical}>
          <li aria-hidden="true">{t.practical}</li>
          <li><a href={`${home}company/`}>{locale === "da" ? "Virksomhedsoplysninger" : "Company information"}</a></li>
          <li><a href={`${home}terms/`}>{locale === "da" ? "Handelsbetingelser" : "Terms"}</a></li>
          <li><a href={`${home}privacy/`}>{locale === "da" ? "Privatliv og cookies" : "Privacy and cookies"}</a></li>
          {#if business.statistics}<li><a href={`${home}privacy/#statistics`} data-statistics-settings>{statisticsConsentCopy[locale].settings}</a></li>{/if}
          <li><a href={`https://portal.devantler.tech/report-a-problem?lang=${locale}`}>{locale === "da" ? "Meld et problem" : "Report a problem"}</a></li>
        </ul>
      {/if}
    </div>
    {#if business.identity}<TrustpilotLink {locale} />{/if}
  </div>
</footer>

<style>
  header {
    border-bottom: 1px solid var(--line);
    background: var(--canvas);
  }
  .business-header {
    display: flex;
    align-items: center;
    gap: 1.5rem;
    min-height: 90px;
  }
  .brand {
    display: inline-flex;
    align-items: center;
    min-height: 44px;
    flex-shrink: 0;
    font-size: 1.25rem;
    font-weight: 600;
    letter-spacing: -0.04em;
    text-decoration: none;
    color: var(--ink);
  }
  /* The Devantler Tech wordmark: the dark-background version by default, the
     light-background one when the page is light, following theme.css. */
  .brand-logo {
    display: block;
    width: auto;
    height: 32px;
  }
  .brand-logo-light {
    display: none;
  }
  :global(:root[data-theme="light"]) .brand-logo-dark {
    display: none;
  }
  :global(:root[data-theme="light"]) .brand-logo-light {
    display: block;
  }
  @media (prefers-color-scheme: light) {
    :global(:root:not([data-theme])) .brand-logo-dark {
      display: none;
    }
    :global(:root:not([data-theme])) .brand-logo-light {
      display: block;
    }
  }
  #site-menu {
    position: static;
    inset: auto;
    display: flex;
    flex: 1;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
    gap: 0 1.35rem;
    inline-size: auto;
    block-size: auto;
    margin: 0;
    padding: 0;
    border: 0;
    background: none;
    color: var(--ink);
    overflow: visible;
  }
  #site-menu a,
  .services-button,
  .menu-button {
    display: inline-flex;
    align-items: center;
    min-height: 44px;
    font-family: inherit;
    font-size: 0.875rem;
    text-decoration: none;
    color: var(--ink);
  }
  .services-button,
  .menu-button {
    gap: 0.35rem;
    padding: 0;
    border: 0;
    background: none;
    cursor: pointer;
  }
  .services-button svg {
    transition: rotate 0.2s ease-out;
  }
  .services:has(:popover-open) .services-button svg {
    rotate: 180deg;
  }
  #site-menu a:hover,
  #site-menu a[aria-current],
  .services-button:hover,
  .services-button.current {
    color: var(--accent);
  }
  #site-menu a[aria-current],
  .services-button.current {
    text-decoration: underline;
    text-underline-offset: 0.45em;
  }
  button:focus-visible {
    outline: 3px solid var(--accent);
    outline-offset: 5px;
  }
  .services {
    position: relative;
    anchor-scope: --services-button;
  }
  .services-button {
    anchor-name: --services-button;
  }
  #services-menu {
    position: absolute;
    inline-size: 23rem;
    max-inline-size: calc(100vw - 2rem);
    margin: 0;
    padding: 0.6rem;
    border: 1px solid var(--line);
    border-radius: 16px;
    background: var(--card);
    color: var(--ink);
    list-style: none;
    box-shadow: 0 24px 60px -20px #00000059;
  }
  /* An open popover is drawn above everything and no longer counts from its parent, so it is tied to its button.
     A browser that cannot do that yet shows it under the header, at the right edge of the page. */
  #services-menu:popover-open { inset: 5.6rem 1.5rem auto auto; }
  @supports (top: anchor(bottom)) {
    #services-menu:popover-open {
      position-anchor: --services-button;
      inset: calc(anchor(bottom) + 0.6rem) auto auto calc(anchor(left) - 1rem);
    }
  }
  #services-menu a {
    display: flex;
    gap: 0.9rem;
    padding: 0.7rem 0.8rem;
    border-radius: 10px;
    text-decoration: none;
  }
  #services-menu a:hover,
  #services-menu a[aria-current] {
    background: var(--paper);
    text-decoration: none;
  }
  #services-menu :global(svg) {
    flex: none;
    color: var(--accent);
  }
  #services-menu b {
    display: block;
    font-weight: 600;
  }
  #services-menu [aria-current] b {
    text-decoration: underline;
    text-underline-offset: 0.3em;
  }
  #services-menu small {
    display: block;
    font-size: 0.8rem;
    line-height: 1.45;
    color: var(--muted);
  }
  #services-menu:popover-open {
    animation: appear 0.18s ease-out;
  }
  @keyframes appear {
    from { opacity: 0; translate: 0 -6px; }
  }
  .menu-button {
    display: none;
    gap: 0.5rem;
    padding-inline: 0.85rem;
    border: 1px solid var(--line);
    border-radius: 6px;
    font-weight: 600;
  }
  #site-menu .client-login {
    border: 1px solid var(--line);
    border-radius: 6px;
    padding-inline: 0.85rem;
    font-weight: 600;
  }
  #site-menu .client-login:hover {
    border-color: var(--accent);
  }
  a:hover {
    color: var(--accent);
  }
  select {
    min-height: 44px;
    border: 1px solid var(--line);
    border-radius: 6px;
    padding: 0.4rem 0.35rem 0.4rem 0.65rem;
    background: var(--paper);
    color: var(--ink);
    font: inherit;
    font-size: 0.8rem;
    cursor: pointer;
  }
  .languages {
    display: flex;
    flex-shrink: 0;
    gap: 0.5rem;
    font-size: 0.8rem;
    color: var(--muted);
  }
  .languages a {
    display: inline-flex;
    align-items: center;
    min-height: 44px;
    text-decoration: none;
    color: inherit;
  }
  .languages [aria-current] {
    color: var(--accent);
    font-weight: 600;
  }
  .languages span {
    align-self: center;
  }
  .skip {
    position: fixed;
    top: -100%;
    left: 1rem;
    z-index: 100;
    padding: 0.6rem 1rem;
    background: var(--accent);
    color: var(--accent-ink);
  }
  .skip:focus {
    top: 1rem;
  }
  footer {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 2rem;
    padding-block: 2rem;
    border-top: 1px solid var(--line);
  }
  footer p {
    font-size: 0.875rem;
    margin-top: 0.5rem;
  }
  footer :global(.release-version) {
    display: block;
    inline-size: fit-content;
    padding-block: .3rem;
    font-size: .75rem;
    color: var(--muted);
    text-underline-offset: .2em;
  }
  .company-email, .footer-links a { display: inline-flex; align-items: center; min-height: 40px; font-size: .85rem; color: var(--ink); text-underline-offset: .2em; overflow-wrap: anywhere; }
  .footer-links a { color: var(--muted); text-decoration: none; }
  .footer-links a:hover { color: var(--accent); text-decoration: underline; }
  .footer-actions { min-inline-size: 0; }
  .footer-links { display: grid; grid-template-columns: repeat(3, auto); gap: 1.5rem 4rem; margin-bottom: 1.5rem; }
  .footer-links ul { margin: 0; padding: 0; list-style: none; }
  .footer-links li[aria-hidden] { padding-block: .35rem; font-size: .85rem; font-weight: 600; }
  @media (max-width: 1000px) {
    header {
      anchor-name: --site-header;
    }
    .business-header {
      flex-wrap: wrap;
      gap: 0 1rem;
      min-height: 72px;
    }
    .menu-button { display: inline-flex; margin-left: auto; }
    #site-menu:not(:popover-open) { display: none; }
    #site-menu:popover-open {
      position: absolute;
      inset: 72px 0 auto;
      display: grid;
      grid-template-columns: minmax(0, 1fr);
      gap: 0;
      inline-size: auto;
      max-block-size: calc(100dvh - 72px);
      padding: .75rem 1.25rem 1.5rem;
      border-block-end: 1px solid var(--line);
      background: var(--canvas);
      box-shadow: 0 24px 60px -20px #00000059;
      overflow-y: auto;
      animation: appear 0.18s ease-out;
    }
    /* With large text the header has two lines, and the menu opens under both. */
    @supports (top: anchor(bottom)) {
      #site-menu:popover-open { position-anchor: --site-header; inset-block-start: anchor(bottom); }
    }
    #site-menu > a { min-height: 48px; font-size: 1rem; }
    #site-menu .client-login { justify-content: center; margin-block: .75rem; }
    #theme-control select { inline-size: 100%; }
    .services { padding-bottom: .5rem; margin-bottom: .5rem; border-bottom: 1px solid var(--line); }
    .services-button { display: none; }
    #services-menu { position: static; display: block; inline-size: auto; max-inline-size: none; padding: 0; border: 0; background: none; box-shadow: none; }
    #services-menu a { padding-inline: 0; }
  }
  @media (max-width: 760px) {
    footer { flex-direction: column; gap: 1.5rem; }
    .footer-links { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 1.5rem; }
    .brand {
      font-size: 1.1rem;
    }
    .brand-logo {
      height: 26px;
    }
  }
  @media (max-width: 400px) {
    .business-header { gap: 0 .75rem; }
    .brand-logo { height: 23px; }
    .menu-button { padding-inline: .75rem; }
    /* The button keeps its name for screen readers and shows only its icon. */
    .menu-button span { position: absolute; inline-size: 1px; block-size: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
  }
</style>
