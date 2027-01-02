import { error } from '@sveltejs/kit'
import type { PageServerLoad } from './$types'
import { FEATURE_ADDONS, FEATURE_OFFER_COPY, FEATURE_PORTAL_SIGN_UP, FEATURE_PROJECT_INQUIRY } from '$app/env/private'
import { business } from '#lib/business.server.ts'
import { launchSetupOf } from '../../../../src/components/business/business-copy'
import { coachingCase, coachingCaseId, professionalWork } from '../../../../src/components/business/professional-work'
import { addonsCopy, standardAddons } from '../../../../src/components/business/addons'
import { companyFacts } from '../../../../src/components/business/company-copy'
import { publishedFaq, websiteFaq } from '../../../../src/components/business/faq-copy'
import { filmCopy } from '../../../../src/components/business/film-copy'
import { homePortalCopy } from '../../../../src/components/business/portal-copy'
import { hostingCopy } from '../../../../src/components/business/hosting-copy'
import { integrationCopy } from '../../../../src/components/business/integration-copy'
import { isVisible, openForProjectsFrom } from '../../../../src/data/schedule.mjs'
import { webAppCopy } from '../../../../src/components/business/web-app-copy'
import { websiteCopy } from '../../../../src/components/business/website-copy'

export const load = (({ params }) => {
  if ((params.locale !== undefined && params.locale !== 'da')) error(404)
  const locale: 'en' | 'da' = params.locale === 'da' ? 'da' : 'en'
  const t = business.copy[locale]
  const c = business.client[locale]
  const projectInquiryEnabled = business.companyEnabled && FEATURE_PROJECT_INQUIRY
  const email = business.companyEnabled ? companyFacts().email : undefined
  return {
    locale,
    danishJournal: locale === 'da' && business.danishJournal,
    title: t.title.replace(/ \| Devantler Tech$/, ''),
    description: t.description,
    home: {
      eyebrow: t.eyebrow,
      headline: t.headline,
      intro: t.intro,
      primary: t.primary,
      secondary: t.secondary,
      availability: isVisible(openForProjectsFrom) ? t.availabilityOpen : t.availability,
      developerRole: t.developerRole,
      developerNote: t.developerNote,
      profile: t.profile,
      promise: t.promise,
      servicesTitle: t.servicesTitle,
      servicesIntro: t.servicesIntro,
      starting: t.starting,
      monthly: t.monthly,
      perMonth: t.perMonth,
      currency: t.currency,
      offers: business.offers.map((offer, i) => ({ ...offer, launchSetup: launchSetupOf(offer.setup), net: business.netPrices(locale, offer), ...t.offerCopy[i] })),
      integrationOffer: business.integrationOfferEnabled ? integrationCopy[locale].homeLink : null,
      webAppOffer: business.webAppOfferEnabled ? webAppCopy[locale].homeLink : null,
      websiteOffer: business.websiteOfferEnabled ? websiteCopy[locale].homeLink : null,
      hostingOffer: business.hostingOfferEnabled ? { text: hostingCopy[locale].blockText, link: hostingCopy[locale].blockLink } : null,
      normalLabel: business.normalPriceLabel(locale),
      launchOffered: business.launchOffered,
      launchLabel: t.launchLabel,
      launchAfter: t.launchAfter,
      launchNote: business.launchNote(locale),
      hostingExcluded: t.hostingExcluded,
      // Listed only once they can be ordered: the portal sells them (#21).
      addons: !FEATURE_ADDONS ? undefined : { ...addonsCopy[locale], intro: addonsCopy[locale].intro(business.launchOffered), items: standardAddons.map((a) => ({ id: a.id, price: a.price, monthly: a.kind === 'monthly', each: (a.max ?? 1) > 1, ...a.text[locale] })) },
      otherRequest: t.otherRequest,
      vatMarker: business.vatMarker(locale),
      priceNote: t.priceNote,
      hostingTitle: t.hostingTitle,
      hostingText: t.hostingText,
      hostingLocation: t.hostingLocation,
      fitTitle: t.fitTitle,
      fitText: t.fitText,
      qualityEyebrow: c.qualityEyebrow,
      qualityTitle: c.qualityTitle,
      qualityIntro: c.qualityIntro,
      quality: c.quality,
      qualityScope: c.qualityScope,
      work: professionalWork[locale],
      workPreviewAlt: t.workPreviewAlt,
      workPreviewAction: t.workPreviewAction,
      workCase: business.coachingCaseEnabled ? { anchor: coachingCaseId, label: coachingCase[locale].link } : null,
      workVisitAction: t.workVisitAction,
      portfolioBridge: c.portfolioBridge,
      portfolioLink: t.portfolioLink,
      film: filmCopy[locale],
      steps: t.steps,
      contact: t.contact,
      contactAbout: t.contactAbout,
      contactTitle: t.contactTitle,
      contactText: t.contactText,
      contactAction: t.contactAction,
      contactNote: t.contactNote,
      contactAlternative: t.contactAlternative,
      copyAddress: t.copyAddress,
      addressCopied: t.addressCopied,
      addressCopyFailed: t.addressCopyFailed
    },
    // Answers restate the offer and terms, which are public only with company identity
    // (/terms/ is otherwise 404). Each offer has its own questions (#18, #1717).
    faq: !business.companyEnabled ? null : FEATURE_OFFER_COPY ? websiteFaq(locale, business.launchOffered) : publishedFaq(locale, business.launchOffered),
    websiteQuestions: business.companyEnabled && FEATURE_OFFER_COPY ? websiteFaq(locale).cardLink : null,
    email,
    contactEmail: projectInquiryEnabled ? email : undefined,
    inquiryUrl: projectInquiryEnabled
      ? `${business.inquiryUrl}?subject=${encodeURIComponent(t.inquirySubject)}&body=${encodeURIComponent(t.inquiryPrompts.join('\r\n\r\n'))}`
      : business.inquiryUrl,
    portal: homePortalCopy(locale, FEATURE_PORTAL_SIGN_UP),
    companyEnabled: business.companyEnabled,
    statistics: business.statisticsEnabled
  }
}) satisfies PageServerLoad
