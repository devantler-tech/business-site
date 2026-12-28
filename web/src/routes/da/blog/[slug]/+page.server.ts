import { error } from '@sveltejs/kit'
import readings from 'virtual:journal-reading'

/** The Danish version of a post, at the address of the English one with /da/ in front. */
export const load = ({ params }: { params: { slug: string } }) => {
  const reading = readings?.find(item => item.path === `/da/blog/${params.slug}/`)
  if (!reading) error(404)
  return { reading }
}
