import { error } from "@sveltejs/kit";
import { business } from "#lib/business.server.ts";
import { inquiryOf, publishedOfferOf } from "#lib/offer-page.server.ts";
import { coachWebsiteCopy } from "../../../../../../src/components/business/coach-website-copy";
import { coachingCaseId } from "../../../../../../src/components/business/professional-work";
import { coachPageFrom, isVisible } from "../../../../../../src/data/schedule.mjs";
import type { PageServerLoad } from "./$types";

export const load: PageServerLoad = ({ params }) => {
  // The page is about a real website, so it needs that case released too.
  if (!business.websiteOfferEnabled || !business.coachingCaseEnabled || !isVisible(coachPageFrom) || (params.locale !== undefined && params.locale !== "da")) error(404);
  const locale: "en" | "da" = params.locale === "da" ? "da" : "en";
  const home = locale === "da" ? "/da/" : "/";
  const { blockTitle: _title, blockText: _text, blockLink: _link, ...offer } = coachWebsiteCopy[locale];
  return { locale, offer, ...publishedOfferOf(locale, "website"), caseHref: `${home}projects/#${coachingCaseId}`, websitesHref: `${home}websites/`, inquiry: inquiryOf(locale, offer) };
};
