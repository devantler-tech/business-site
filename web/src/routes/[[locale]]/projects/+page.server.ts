import { error } from '@sveltejs/kit'
import type { PageServerLoad } from './$types'
import { FEATURE_COMPANY_IDENTITY, FEATURE_COMPANY_SPONSORSHIP, FEATURE_PROJECT_INQUIRY } from '$app/env/private'
import { business } from '#lib/business.server.ts'
import { clientProducts } from '../../../../../src/components/business/client-products'
import { bookkeeperCase, coachingCase, coachingCaseId, professionalWork } from '../../../../../src/components/business/professional-work'
import { workshopCase } from '../../../../../src/components/business/workshop-case'
import { webAppCopy } from '../../../../../src/components/business/web-app-copy'
import { portfolioText, ksailStories, legacyAnchors } from '../../../../../src/components/business/portfolio-content'
import catalogue from '../../../../../src/data/public-products.json'
import { publicStarSnapshot, publicProducts, selectPublicTools } from '../../../../../src/data/public-products.ts'

export const load = (({ params }) => {
  if ((params.locale !== undefined && params.locale !== 'da')) error(404)
  const locale: 'en' | 'da' = params.locale === 'da' ? 'da' : 'en'
  const t = business.client[locale]
  const s = business.supporting[locale]
  const example = coachingCase[locale]
  const { sponsor, ...text } = portfolioText[locale]
  const exampleSubject = FEATURE_PROJECT_INQUIRY && locale === 'da'
    ? coachingCase.da.projectInquirySubject
    : example.subject
  const { subject, inquiryQuestions, ...integration } = bookkeeperCase[locale]
  const { subject: workshopSubject, inquiryPrompt, ...workshop } = workshopCase[locale]
  for (const product of publicProducts) {
    const description = clientProducts[product.repository]?.[locale]
    if (description == null || description === '') throw new Error(`Missing business description for ${product.repository} (${locale})`)
  }
  const products = selectPublicTools(catalogue, publicStarSnapshot)
  const checkedAt = publicStarSnapshot.fetchedAt
  if (checkedAt === undefined) throw new Error('Public tools need an observation timestamp')
  return {
    locale,
    title: s.projectsTitle,
    description: text.pageIntro,
    products: products.map(product => ({
      repository: product.repository,
      name: product.name,
      stars: product.stars,
      description: clientProducts[product.repository][locale],
      terms: product.terms?.[locale],
      anchors: legacyAnchors[product.repository] ?? []
    })),
    hiddenAnchors: publicProducts.filter(product => !products.some(item => item.repository === product.repository))
      .flatMap(product => legacyAnchors[product.repository] ?? []),
    checkedAt,
    text,
    ksail: ksailStories[locale],
    sponsorship: FEATURE_COMPANY_IDENTITY && FEATURE_COMPANY_SPONSORSHIP
      ? { label: sponsor, url: 'https://github.com/sponsors/devantler-tech' }
      : null,
    projectIndex: s.projectIndex,
    researchTitle: s.researchTitle,
    thesis: s.thesis,
    contact: s.contact,
    labels: {
      productVisit: t.productVisit,
      journal: t.journal,
      platformTitle: t.platformTitle,
      platformText: t.platformText,
      qualityBridge: t.qualityBridge,
      qualityAction: t.qualityAction,
      researchLabel: t.researchLabel,
      researchText: t.researchText,
      details: t.details,
      researchBackground: t.researchBackground,
      researchBackgroundText: t.researchBackgroundText,
      researchDiagram: t.researchDiagram
    },
    work: professionalWork[locale],
    caseStudy: business.coachingCaseEnabled
      ? {
          anchor: coachingCaseId,
          detail: example.detail,
          inquiryLabel: example.inquiryLabel,
          inquiryUrl: `${business.inquiryUrl}?subject=${encodeURIComponent(exampleSubject)}`
        }
      : null,
    bookkeeper: business.bookkeeperCaseEnabled
      ? {
          ...integration,
          url: bookkeeperCase.url,
          inquiryUrl: `${business.inquiryUrl}?subject=${encodeURIComponent(subject)}&body=${encodeURIComponent(inquiryQuestions.join('\r\n\r\n'))}`
        }
      : null,
    workshop: business.workshopCaseEnabled
      ? {
          copy: workshop,
          price: business.webAppOfferEnabled ? { href: `${locale === 'da' ? '/da/' : '/'}#offer-web-app`, label: webAppCopy[locale].casePriceLink } : null,
          inquiryUrl: `${business.inquiryUrl}?subject=${encodeURIComponent(workshopSubject)}&body=${encodeURIComponent(inquiryPrompt)}`
        }
      : null,
    workPreviewAlt: business.copy[locale].workPreviewAlt,
    workPreviewAction: business.copy[locale].workPreviewAction,
    workVisitAction: business.copy[locale].workVisitAction
  }
}) satisfies PageServerLoad
