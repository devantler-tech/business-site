import { error } from '@sveltejs/kit'
import type { PageServerLoad } from './$types'
import { FEATURE_AGENT_PLUGINS_SETUP, FEATURE_COMPANY_IDENTITY, FEATURE_COMPANY_SPONSORSHIP, FEATURE_PROJECT_INQUIRY } from '$app/env/private'
import { business } from '#lib/business.server.ts'
import { agentPluginsSetup, clientProducts } from '../../../../../src/components/business/client-products'
import { bookkeeperCase, coachingCase, coachingCaseId, professionalWork } from '../../../../../src/components/business/professional-work'
import { workshopCase } from '../../../../../src/components/business/workshop-case'
import type { Service } from '../../../../../src/components/business/service-navigation'
import { portfolioText, projectInquiryFallback, ksailStories, legacyAnchors } from '../../../../../src/components/business/portfolio-content'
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
  const setup = FEATURE_AGENT_PLUGINS_SETUP ? agentPluginsSetup[locale] : null
  // Each example leads to the page about that service, or to the prices until the page is released.
  const home = locale === 'da' ? '/da/' : '/'
  const serviceLink = (released: boolean, service: Service): string => released ? `${home}${service}/` : `${home}#services`
  return {
    locale,
    title: s.projectsTitle,
    description: text.pageIntro,
    products: products.map(product => ({
      repository: product.repository,
      name: product.name,
      stars: product.stars,
      description: product.repository === 'agent-plugins' && setup ? setup.description : clientProducts[product.repository][locale],
      terms: product.terms?.[locale],
      anchors: legacyAnchors[product.repository] ?? []
    })),
    agentPluginsSetupLabel: setup?.label,
    hiddenAnchors: publicProducts.filter(product => !products.some(item => item.repository === product.repository))
      .flatMap(product => legacyAnchors[product.repository] ?? []),
    text,
    serviceLinks: {
      websites: serviceLink(business.websiteOfferEnabled, 'websites'),
      'web-apps': serviceLink(business.webAppOfferEnabled, 'web-apps'),
      integrations: serviceLink(business.integrationOfferEnabled, 'integrations')
    },
    ksail: ksailStories[locale],
    sponsorship: FEATURE_COMPANY_IDENTITY && FEATURE_COMPANY_SPONSORSHIP
      ? { label: sponsor, url: 'https://github.com/sponsors/devantler-tech' }
      : null,
    contact: s.contact,
    inquiryFallback: projectInquiryFallback[locale](business.inquiryUrl.replace('mailto:', '')),
    labels: { productVisit: t.productVisit, journal: t.journal },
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
          inquiryUrl: `${business.inquiryUrl}?subject=${encodeURIComponent(workshopSubject)}&body=${encodeURIComponent(inquiryPrompt)}`
        }
      : null,
    workVisitAction: business.copy[locale].workVisitAction
  }
}) satisfies PageServerLoad
