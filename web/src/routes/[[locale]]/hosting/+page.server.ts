import { error } from "@sveltejs/kit";
import { business } from "#lib/business.server.ts";
import { guideOf, inquiryOf } from "#lib/offer-page.server.ts";
import { paceHostingCopy } from "../../../../../src/components/business/addons";
import { formatDkk } from "../../../../../src/components/business/business-copy";
import { websiteFaq } from "../../../../../src/components/business/faq-copy";
import { hostingCopy, hostingGuides } from "../../../../../src/components/business/hosting-copy";
import type { PageServerLoad } from "./$types";

export const load: PageServerLoad = ({ params }) => {
  if (!business.hostingOfferEnabled || (params.locale !== undefined && params.locale !== "da")) error(404);
  const locale: "en" | "da" = params.locale === "da" ? "da" : "en";
  const { kinds, blockText: _blockText, blockLink: _blockLink, guideText: _guideText, guideLink: _guideLink, ...offer } = hostingCopy[locale];
  const t = business.copy[locale];
  const home = locale === "da" ? "/da/" : "/";
  return {
    locale,
    offer,
    // The monthly prices are the ones on the homepage cards.
    prices: business.offers.map(({ id, monthly }) => ({ id, kind: kinds[id], amount: formatDkk(locale, monthly) })),
    perMonth: t.perMonth,
    vatMarker: business.vatMarker(locale),
    covers: paceHostingCopy[locale].hosting,
    basis: paceHostingCopy[locale].basis,
    approval: paceHostingCopy[locale].priceApproval,
    location: t.hostingLocation,
    answers: websiteFaq(locale, business.launchOffered).entries.filter(({ id }) => id === "domain" || id === "hosting-end"),
    guides: hostingGuides.flatMap((id) => guideOf(locale, id) ?? []),
    websitesHref: `${home}websites/`,
    pricingHref: `${home}#services`,
    termsHref: `${home}terms/`,
    inquiry: inquiryOf(locale, offer),
  };
};
