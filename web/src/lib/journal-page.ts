import type archives from 'virtual:journal-archives'
import type posts from 'virtual:journal'
import type { browseJournal, paginateJournal } from '../../../src/components/business/journal-pages.js'

export interface JournalArchiveData extends ReturnType<typeof paginateJournal<(typeof posts)[number]>> {
  browse: ReturnType<typeof browseJournal>
  authors: typeof archives
  slug: string
  heading: string
  title: string
  intro: string
  description: string
}
