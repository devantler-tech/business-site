import { error } from "@sveltejs/kit";
import { business } from "#lib/business.server.ts";
import { costAnswersOf, guideOf, inquiryOf, publishedOfferOf } from "#lib/offer-page.server.ts";
import { integrationCopy } from "../../../../../src/components/business/integration-copy";
import { integrationExampleCopy } from "../../../../../src/components/business/integration-example-copy";
import type { PageServerLoad } from "./$types";

export const load: PageServerLoad = ({ params }) => {
  if (!business.integrationOfferEnabled || (params.locale !== undefined && params.locale !== "da")) error(404);
  const locale: "en" | "da" = params.locale === "da" ? "da" : "en";
  const home = locale === "da" ? "/da/" : "/";
  const offer = integrationCopy[locale];
  return {
    locale,
    offer,
    ...publishedOfferOf(locale, "service", { route: "integrations", title: offer.title, intro: offer.intro }),
    answers: costAnswersOf(locale, "service"),
    pricingHref: `${home}#offer-service`,
    exampleHref: business.bookkeeperCaseEnabled ? `${home}projects/#bookkeeper-integration` : null,
    example: business.integrationExampleEnabled ? { href: `${home}integrations/example/`, title: integrationExampleCopy[locale].link } : null,
    guides: ["when-to-connect-two-systems", "connect-to-e-conomic-or-dinero-cost"].flatMap((id) => guideOf(locale, id) ?? []),
    inquiry: inquiryOf(locale, offer),
  };
};
