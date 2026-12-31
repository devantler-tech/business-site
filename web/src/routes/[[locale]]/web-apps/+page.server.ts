import { error } from "@sveltejs/kit";
import { business } from "#lib/business.server.ts";
import { costAnswersOf, guideOf, inquiryOf, publishedOfferOf } from "#lib/offer-page.server.ts";
import { webAppCopy } from "../../../../../src/components/business/web-app-copy";
import type { PageServerLoad } from "./$types";

export const load: PageServerLoad = ({ params }) => {
  if (!business.webAppOfferEnabled || (params.locale !== undefined && params.locale !== "da")) error(404);
  const locale: "en" | "da" = params.locale === "da" ? "da" : "en";
  const home = locale === "da" ? "/da/" : "/";
  const { homeLink: _homeLink, ...offer } = webAppCopy[locale];
  return {
    locale,
    offer,
    ...publishedOfferOf(locale, "app", { route: "web-apps", title: offer.title, intro: offer.intro }),
    answers: costAnswersOf(locale, "app"),
    guides: ["when-a-web-app-beats-a-shared-spreadsheet", "what-a-web-app-costs"].flatMap((id) => guideOf(locale, id) ?? []),
    pricingHref: `${home}#offer-web-app`,
    demoHref: business.workshopCaseEnabled ? `${home}projects/#workshop-demo` : null,
    inquiry: inquiryOf(locale, offer),
  };
};
