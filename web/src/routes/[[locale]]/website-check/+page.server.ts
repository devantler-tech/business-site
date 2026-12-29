import { error } from "@sveltejs/kit";
import { business } from "#lib/business.server.ts";
import { inquiryOf } from "#lib/offer-page.server.ts";
import { websiteCheckCopy } from "../../../../../src/components/business/website-check-copy";
import { isVisible, websiteCheckFrom } from "../../../../../src/data/schedule.mjs";
import type { PageServerLoad } from "./$types";

export const load: PageServerLoad = ({ params }) => {
  if (!business.websiteOfferEnabled || !isVisible(websiteCheckFrom) || (params.locale !== undefined && params.locale !== "da")) error(404);
  const locale: "en" | "da" = params.locale === "da" ? "da" : "en";
  const home = locale === "da" ? "/da/" : "/";
  const { blockLink: _blockLink, ...offer } = websiteCheckCopy[locale];
  return { locale, home, offer, inquiry: inquiryOf(locale, offer) };
};
