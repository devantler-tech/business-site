import { error } from "@sveltejs/kit";
import { business } from "#lib/business.server.ts";
import { formatDkk, launchSetupOf } from "../../../../../src/components/business/business-copy";
import { webAppCopy } from "../../../../../src/components/business/web-app-copy";
import type { PageServerLoad } from "./$types";

export const load: PageServerLoad = ({ params }) => {
  if (!business.webAppOfferEnabled || (params.locale !== undefined && params.locale !== "da")) error(404);
  const locale: "en" | "da" = params.locale === "da" ? "da" : "en";
  const home = locale === "da" ? "/da/" : "/";
  const t = business.copy[locale];
  const { subject, questions, homeLink: _homeLink, casePriceLink: _casePriceLink, ...offer } = webAppCopy[locale];
  // The homepage price card is the only source of the amounts and the fixed scope.
  const index = business.offers.findIndex(({ id }) => id === "app");
  const app = business.offers[index];
  const { includes, boundary } = t.offerCopy[index];
  return {
    locale,
    offer,
    includes,
    boundary,
    price: {
      starting: t.starting,
      vatMarker: business.vatMarker(locale),
      normalLabel: business.normalPriceLabel(locale),
      normal: formatDkk(locale, app.setup),
      launchOffered: business.launchOffered,
      launchLabel: t.launchLabel,
      launch: formatDkk(locale, launchSetupOf(app.setup)),
      hostingLabel: t.monthly,
      hosting: `${formatDkk(locale, app.monthly)} ${t.perMonth}`,
      hostingExcluded: t.hostingExcluded,
      launchNote: business.launchNote(locale),
    },
    pricingHref: `${home}#offer-web-app`,
    demoHref: business.workshopCaseEnabled ? `${home}projects/#workshop-demo` : null,
    inquiryHref: `${business.inquiryUrl}?subject=${encodeURIComponent(subject)}&body=${encodeURIComponent(questions.join("\r\n\r\n"))}`,
  };
};
