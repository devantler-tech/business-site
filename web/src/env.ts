import { defineEnvVars } from '@sveltejs/kit/env'
import { parseBooleanRelease } from './public-routes.ts'

export const variables = defineEnvVars({
  FEATURE_COMPANY_IDENTITY: { static: true, schema: parseBooleanRelease },
  FEATURE_OFFER_COPY: { static: true, schema: parseBooleanRelease },
  FEATURE_PROJECT_PRICE_CLARITY: { static: true, schema: parseBooleanRelease },
  FEATURE_PROJECT_INQUIRY: { static: true, schema: parseBooleanRelease },
  FEATURE_AGENT_PLUGINS_SETUP: { static: true, schema: parseBooleanRelease },
  FEATURE_COACHING_CASE_STUDY: { static: true, schema: parseBooleanRelease },
  FEATURE_BOOKKEEPER_CASE_STUDY: { static: true, schema: parseBooleanRelease },
  FEATURE_WORKSHOP_CASE_STUDY: { static: true, schema: parseBooleanRelease },
  FEATURE_COMPANY_SPONSORSHIP: { static: true, schema: parseBooleanRelease },
  FEATURE_INTEGRATION_OFFER_PAGE: { static: true, schema: parseBooleanRelease },
  FEATURE_WEB_APP_OFFER_PAGE: { static: true, schema: parseBooleanRelease },
  FEATURE_WEBSITE_OFFER_PAGE: { static: true, schema: parseBooleanRelease },
  FEATURE_HOSTING_OFFER_PAGE: { static: true, schema: parseBooleanRelease },
  FEATURE_INTEGRATION_EXAMPLE: { static: true, schema: parseBooleanRelease },
  FEATURE_INDEXNOW: { static: true, schema: parseBooleanRelease },
  FEATURE_PORTAL_PRIVACY: { static: true, schema: parseBooleanRelease },
  FEATURE_PORTAL_SIGN_UP: { static: true, schema: parseBooleanRelease },
  FEATURE_ADDONS: { static: true, schema: parseBooleanRelease },
  FEATURE_VISITOR_STATISTICS: { static: true, schema: parseBooleanRelease },
  FEATURE_STATISTICS_QUESTION: { static: true, schema: parseBooleanRelease },
  COMPANY_POSTAL_ADDRESS: { static: true, schema: (value) => value },
  PUBLIC_CONTENT_PROFILE: {
    static: true,
    schema: (value) => {
      if (value === undefined || value === 'default') return 'default'
      if (value === 'production-template') return value
      throw new Error('PUBLIC_CONTENT_PROFILE must be default or production-template')
    }
  }
})
