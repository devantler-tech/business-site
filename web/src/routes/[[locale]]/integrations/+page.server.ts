import { error } from "@sveltejs/kit";
import { business } from "#lib/business.server.ts";
import { guideOf, inquiryDraft } from "#lib/offer-page.server.ts";
import { integrationCopy } from "../../../../../src/components/business/integration-copy";
import type { PageServerLoad } from "./$types";

export const load: PageServerLoad = ({ params }) => {
  if (!business.integrationOfferEnabled || (params.locale !== undefined && params.locale !== "da")) error(404);
  const locale: "en" | "da" = params.locale === "da" ? "da" : "en";
  const home = locale === "da" ? "/da/" : "/";
  const { subject, questions, ...offer } = integrationCopy[locale];
  return {
    locale,
    offer,
    pricingHref: `${home}#offer-service`,
    exampleHref: business.bookkeeperCaseEnabled ? `${home}projects/#bookkeeper-integration` : null,
    guide: guideOf(locale, "when-to-connect-two-systems"),
    inquiryHref: inquiryDraft(subject, questions),
  };
};
