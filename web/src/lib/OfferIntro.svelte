<script lang="ts">
  import ServiceVisual from "./ServiceVisual.svelte";
  import type { Service } from "../../../src/components/business/service-navigation";

  // The top of every offer page: what it is, the way to ask for it, and a picture.
  let { offer, inquiryHref, locale, service, more = null, structuredData }: {
    offer: { title: string; intro: string; inquiryLabel: string };
    inquiryHref: string;
    locale: "en" | "da";
    service: Service;
    more?: { href: string; label: string } | null;
    structuredData?: string;
  } = $props();
</script>

<svelte:head>
  {#if structuredData}{@html `<script type="application/ld+json">${structuredData}</script>`}{/if}
</svelte:head>

<div class="offer-hero">
  <div>
    <h1>{offer.title}</h1>
    <p>{offer.intro}</p>
    <p class="actions">
      <a class="inquiry" href={inquiryHref}>{offer.inquiryLabel}</a>
      {#if more}<a href={more.href}>{more.label}</a>{/if}
    </p>
  </div>
  <ServiceVisual {service} {locale} eager />
</div>
