import { discoveryResponse } from '#lib/public-discovery.server.ts'

export const prerender = true
export const GET = ({ params }: { params: { file: string } }): Response => discoveryResponse(`pdfs/${params.file}`)
