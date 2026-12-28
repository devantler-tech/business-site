import { error } from '@sveltejs/kit'
import posts from 'virtual:journal-danish'
import { danishJournal } from '../../../../../src/components/business/journal-config.js'

/** The Danish posts, newest first. The list exists only once one of them may be seen. */
export const load = () => {
  if (!posts.length) error(404)
  const { title, heading, intro } = danishJournal
  return { page: 1, count: 1, previous: null, next: null, slug: '', authors: [], listed: true, title, heading, intro, description: intro, posts }
}
