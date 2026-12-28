import { error } from "@sveltejs/kit";
import { business } from "#lib/business.server.ts";
import { draftOf, guideOf, inquiryOf, publishedOfferOf } from "#lib/offer-page.server.ts";
import { websiteFaq } from "../../../../../src/components/business/faq-copy";
import { coachingCase, coachingCaseId, professionalWork } from "../../../../../src/components/business/professional-work";
import { websiteCopy } from "../../../../../src/components/business/website-copy";
import { isVisible, websiteCheckFrom } from "../../../../../src/data/schedule.mjs";
import type { PageServerLoad } from "./$types";

export const load: PageServerLoad = ({ params }) => {
  if (!business.websiteOfferEnabled || (params.locale !== undefined && params.locale !== "da")) error(404);
  const locale: "en" | "da" = params.locale === "da" ? "da" : "en";
  const home = locale === "da" ? "/da/" : "/";
  const t = business.copy[locale];
  const { check, ...offer } = websiteCopy[locale];
  // The homepage answers, so a changed price or term changes both places.
  const { entries } = websiteFaq(locale, business.launchOffered);
  const answers = (...ids: string[]) => ids.map((id) => {
    const entry = entries.find((item) => item.id === id);
    if (!entry) throw new Error(`The website answers have no entry ${id}`);
    return entry;
  });
  return {
    locale,
    offer,
    ...publishedOfferOf(locale, "website"),
    costAnswers: answers("first-year", "without-hosting", "hosting-end"),
    readyAnswers: answers("prepare", "domain"),
    costGuide: guideOf(locale, "what-a-small-website-costs"),
    guides: ["what-to-have-ready-before-you-order-a-website", "who-owns-the-website-you-pay-for"]
      .flatMap((id) => guideOf(locale, id) ?? []),
    processTitle: t.processTitle,
    steps: t.steps,
    example: business.coachingCaseEnabled ? {
      text: professionalWork[locale].text,
      visit: t.workVisitAction,
      href: `${home}projects/#${coachingCaseId}`,
      label: coachingCase[locale].link,
    } : null,
    check: isVisible(websiteCheckFrom) ? { title: check.title, text: check.text, label: check.label, href: draftOf(check.subject, check.questions) } : null,
    pricingHref: `${home}#services`,
    inquiry: inquiryOf(locale, offer),
  };
};
