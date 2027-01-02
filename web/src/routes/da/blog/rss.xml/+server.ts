import { error } from '@sveltejs/kit'
import feed from 'virtual:danish-journal-feed'

export const prerender = true

export function GET (): Response {
  if (feed === null) error(404)
  return new Response(feed, { headers: { 'Content-Type': 'application/rss+xml; charset=utf-8' } })
}
