import { error } from "@sveltejs/kit";
import { business } from "#lib/business.server.ts";
import { guideOf, inquiryDraft, publishedOfferOf } from "#lib/offer-page.server.ts";
import { webAppCopy } from "../../../../../src/components/business/web-app-copy";
import type { PageServerLoad } from "./$types";

export const load: PageServerLoad = ({ params }) => {
  if (!business.webAppOfferEnabled || (params.locale !== undefined && params.locale !== "da")) error(404);
  const locale: "en" | "da" = params.locale === "da" ? "da" : "en";
  const home = locale === "da" ? "/da/" : "/";
  const { subject, questions, homeLink: _homeLink, casePriceLink: _casePriceLink, ...offer } = webAppCopy[locale];
  return {
    locale,
    offer,
    ...publishedOfferOf(locale, "app"),
    guide: guideOf(locale, "when-a-web-app-beats-a-shared-spreadsheet"),
    pricingHref: `${home}#offer-web-app`,
    demoHref: business.workshopCaseEnabled ? `${home}projects/#workshop-demo` : null,
    inquiryHref: inquiryDraft(subject, questions),
  };
};
