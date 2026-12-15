import { error } from '@sveltejs/kit'
import assets from 'virtual:public-discovery'

/** Serve only the complete, input-bound app-owned asset inventory. */
export function discoveryResponse (filename: string): Response {
  const asset = assets?.find(item => item.filename === filename)
  if (asset === undefined) error(404)
  const type = filename.endsWith('.pdf') ? 'application/pdf' : filename.endsWith('.png') ? 'image/png' : 'text/plain; charset=utf-8'
  return new Response(new Uint8Array(Buffer.from(asset.source, 'base64')), { headers: { 'Content-Type': type } })
}
