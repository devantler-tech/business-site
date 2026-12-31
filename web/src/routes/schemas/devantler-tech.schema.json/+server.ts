/// <reference types="vite/client" />

import schema from '../../../../../server/internal/identity/application-file.schema.json?raw'

export const prerender = true
export const GET = (): Response => new Response(schema, { headers: { 'Content-Type': 'application/json' } })
