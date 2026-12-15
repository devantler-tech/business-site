import type { JournalArchiveData } from '#lib/journal-page.ts'
import { error } from '@sveltejs/kit'
import posts from 'virtual:journal'
import archives from 'virtual:journal-archives'
import readings from 'virtual:journal-reading'
import { paginateJournal, browseJournal } from '../../../../../src/components/business/journal-pages.js'
import { journalConfig, journalIntro, journalDescription } from '../../../../../src/components/business/journal-config.js'

type JournalPage = { kind: 'reading', reading: NonNullable<typeof readings>[number] } | ({ kind: 'archive' } & JournalArchiveData)

export const load = ({ params }: { params: { page?: string } }): JournalPage => {
  const page = params.page ?? ''
  if (page !== '' && !/^\d+$/.test(page)) {
    const reading = readings?.find(item => item.path === `/blog/${page}/`)
    if (reading === undefined) error(404)
    return { kind: 'reading', reading }
  }
  let archive
  try { archive = paginateJournal(posts, params.page) } catch { error(404) }
  return {
    kind: 'archive',
    ...archive,
    browse: browseJournal(posts),
    authors: archives.filter(item => item.kind === 'authors'),
    slug: '',
    heading: 'Journal',
    title: journalConfig.title,
    intro: journalIntro,
    description: journalDescription
  }
}
