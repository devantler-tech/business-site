declare module 'virtual:journal' {
  const posts: Array<import('../../src/data/journal.mjs').JournalPost>
  export default posts
}
declare module 'virtual:journal-danish' {
  const posts: Array<import('../../src/data/journal.mjs').JournalPost>
  export default posts
}
declare module 'virtual:journal-covers' {
  const covers: Record<string, import('vite-imagetools').Picture>
  export default covers
}
declare module 'virtual:business-sharing' {
  const image: string | null
  export default image
}
declare module 'virtual:public-discovery' {
  const assets: Array<{ filename: string, source: string, digest: string }> | null
  export default assets
}
declare module 'virtual:journal-feed' {
  const feed: { xml: string, assets: Array<{ filename: string, source: string, digest: string }> } | null
  export default feed
}
declare module 'virtual:danish-journal-feed' {
  const feed: string | null
  export default feed
}
declare module 'virtual:journal-archives' {
  const archives: Array<{ kind: 'tags' | 'authors', path: string, label: string, posts: Array<import('../../src/data/journal.mjs').JournalPost> }>
  export default archives
}
declare module 'virtual:journal-reading' {
  const reading: Array<{
    path: string
    title: string
    description: string
    html: string
    modified: string
    headings: Array<{ id: string, title: string, level: number }>
    adjacent: Array<{ rel: string, href: string, title: string }>
    metadata: Array<{ name?: string, property?: string, content: string }>
    structuredData: string[]
    diagrams: Array<{ id: string, source: string }>
    diagramScript?: string
  }> | null
  export default reading
}
