import { error } from "@sveltejs/kit";
import { business } from "#lib/business.server.ts";
import { draftOf, guideOf, inquiryOf, publishedOfferOf } from "#lib/offer-page.server.ts";
import { standardAddons } from "../../../../../src/components/business/addons";
import { formatDkk } from "../../../../../src/components/business/business-copy";
import { websiteFaq } from "../../../../../src/components/business/faq-copy";
import { coachWebsiteCopy } from "../../../../../src/components/business/coach-website-copy";
import { coachingCase, coachingCaseId, professionalWork } from "../../../../../src/components/business/professional-work";
import { websiteCheckCopy } from "../../../../../src/components/business/website-check-copy";
import { websiteCopy } from "../../../../../src/components/business/website-copy";
import { coachPageFrom, isVisible, websiteCheckFrom } from "../../../../../src/data/schedule.mjs";
import type { PageServerLoad } from "./$types";

export const load: PageServerLoad = ({ params }) => {
  if (!business.websiteOfferEnabled || (params.locale !== undefined && params.locale !== "da")) error(404);
  const locale: "en" | "da" = params.locale === "da" ? "da" : "en";
  const home = locale === "da" ? "/da/" : "/";
  const t = business.copy[locale];
  const { check, news, homeLink: _homeLink, ...offer } = websiteCopy[locale];
  // The name and the price are the ones the portal sells.
  const section = standardAddons.find(({ id }) => id === "news");
  if (!section) throw new Error("The portal sells no news section");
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
    ...publishedOfferOf(locale, "website", { route: "websites", title: offer.title, intro: offer.intro }),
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
    news: {
      ...news,
      price: news.price.replace("{name}", section.text[locale].title).replace("{price}", `${formatDkk(locale, section.price)} ${business.vatMarker(locale)}`),
    },
    check: isVisible(websiteCheckFrom) ? { title: check.title, text: check.text, label: check.label, href: draftOf(check.subject, check.questions), more: websiteCheckCopy[locale].blockLink, moreHref: `${home}website-check/` } : null,
    coaches: business.coachingCaseEnabled && isVisible(coachPageFrom) ? { title: coachWebsiteCopy[locale].blockTitle, text: coachWebsiteCopy[locale].blockText, label: coachWebsiteCopy[locale].blockLink, href: `${home}websites/coaches-and-therapists/` } : null,
    pricingHref: `${home}#services`,
    inquiry: inquiryOf(locale, offer),
  };
};
