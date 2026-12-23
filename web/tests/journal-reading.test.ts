import test from 'node:test'
import assert from 'node:assert/strict'

async function adapter (): Promise<typeof import('../../src/data/journal-reading.mjs')> {
  let module: typeof import('../../src/data/journal-reading.mjs') | undefined
  await assert.doesNotReject(async () => { module = await import('../../src/data/journal-reading.mjs') }, 'the maintained rendered-body bridge must exist')
  assert.ok(module)
  return module
}
const post = { title: 'A real article', description: 'A useful description', date: '2026-01-07T00:00:00.000Z', href: 'https://devantler.tech/blog/building-ksail-from-shell-to-dotnet-to-go/' }
const fixture = '<html><head><title>A real article | Devantler Tech</title><meta name="description" content="A useful description"><link rel="canonical" href="https://devantler.tech/blog/building-ksail-from-shell-to-dotnet-to-go/"></head><body><main><h1>A real article</h1><div class="sl-markdown-content"><p>Complete <strong>authored</strong> prose.</p><h2 id="the-problem">The problem</h2><div class="expressive-code"><pre><code><div class="ec-line">echo hello</div><div class="ec-line">echo world</div></code></pre><div class="copy"><button data-code="echo hello&#127;echo world" data-copied="Copied!" title="Copy to clipboard"></button><div aria-live="polite"></div></div></div><script type="module" src="/_astro/ec.fixture.js"></script></div><time datetime="2026-01-07T00:00:00.000Z">Jan 7, 2026</time><time datetime="2026-10-09T00:09:33.000Z">Oct 9, 2026</time><a rel="prev" href="/blog/newer/">A newer article</a><a rel="next" href="/blog/older/">An older article</a></main></body></html>'

void test('native Markdown retains duplicate heading bookmarks, complete tables and usable code controls', async () => {
  const { renderMarkdownBody } = await import('../../src/data/markdown.mjs')
  const { html } = await renderMarkdownBody('## A problem\n\n## A problem\n\n| Name | Value |\n| --- | --- |\n| Retained | **Complete** |\n\n```bash\n# instructions\necho hello\n```')
  assert.match(html, /id="a-problem"/)
  assert.match(html, /id="a-problem-1"/)
  assert.match(html, /href="#a-problem-1"/)
  assert.match(html, /class="sl-heading-wrapper level-h2"/)
  assert.match(html, /<td><strong>Complete<\/strong><\/td>/)
  assert.match(html, /class="expressive-code"/)
  assert.match(html, /data-code="echo hello"/)
  assert.ok(!html.includes('<script'), 'copying uses the retained Svelte controller')
})

void test('native Markdown preserves authored diagrams and rejects executable MDX and script content', async () => {
  const { renderMarkdownBody } = await import('../../src/data/markdown.mjs')
  const { html } = await renderMarkdownBody('```mermaid\nflowchart LR\n A --> B\n```')
  assert.match(html, /<pre class="mermaid">flowchart LR\n A --(?:&gt;|>) B<\/pre>/)
  for (const input of ['import Unsafe from "unsafe";\n\n<Unsafe />', '<Unsafe />', '<script>alert(1)</script>', '<img src="x" onerror="alert(1)">', '<a href="java&#x09;script:alert(1)">Bad link</a>']) {
    await assert.rejects(renderMarkdownBody(input), /unsupported|executable/i)
  }
})

void test('GitHub alerts render as titled Devantler Tech notes with their authored kind', async () => {
  const { renderMarkdownBody } = await import('../../src/data/markdown.mjs')
  for (const [marker, kind, title] of [['NOTE', 'note', 'Note'], ['TIP', 'tip', 'Tip'], ['IMPORTANT', 'important', 'Important'], ['WARNING', 'warning', 'Warning'], ['CAUTION', 'caution', 'Caution'], ['note', 'note', 'Note']]) {
    const { html } = await renderMarkdownBody(`> [!${marker}]\n> Read **this** first.\n`)
    assert.match(html, new RegExp(`^<aside class="reading-note reading-note--${kind}"><p class="reading-note__title">${title}</p>\\s*<p>Read <strong>this</strong> first.</p>\\s*</aside>$`))
  }
  const spaced = await renderMarkdownBody('> [!TIP]\n>\n> A separate paragraph.\n')
  assert.match(spaced.html, /<p class="reading-note__title">Tip<\/p>\s*<p>A separate paragraph.<\/p>/)
  assert.equal((spaced.html.match(/<p/g) ?? []).length, 2, 'the marker line leaves no empty paragraph')
  const broken = await renderMarkdownBody('> [!NOTE]\\\n> After a hard break.\n')
  assert.match(broken.html, /^<aside class="reading-note reading-note--note"><p class="reading-note__title">Note<\/p>\s*<p>\s*After a hard break.<\/p>\s*<\/aside>$/)
  for (const quote of ['> An ordinary quotation.\n', '> Quoted first.\n>\n> [!NOTE] is only an alert on the first line.\n', '> [!DANGER]\n> GitHub has no danger alert.\n', '> [!note]worthy prose stays a quotation.\n', '> [!NOTE] **Text** on the marker line.\n']) {
    const { html } = await renderMarkdownBody(quote)
    assert.match(html, /^<blockquote>/)
    assert.ok(!html.includes('class="reading-note'), 'an ordinary quotation stays a quotation')
  }
})

void test('Markdown note blocks render as the same notes, with optional formatted titles', async () => {
  const { renderMarkdownBody } = await import('../../src/data/markdown.mjs')
  for (const kind of ['note', 'tip', 'important', 'warning', 'caution', 'danger']) {
    const { html } = await renderMarkdownBody(`:::${kind}\nKeep **going**.\n:::\n`)
    assert.equal(html, `<aside class="reading-note reading-note--${kind}"><p class="reading-note__title">${kind[0].toUpperCase() + kind.slice(1)}</p><p>Keep <strong>going</strong>.</p></aside>`)
  }
  const titled = await renderMarkdownBody(':::caution[Mind *the* gap]\nFirst.\n\n- A list\n\n```bash\necho kept\n```\n:::\n')
  assert.match(titled.html, /^<aside class="reading-note reading-note--caution"><p class="reading-note__title">Mind <em>the<\/em> gap<\/p><p>First.<\/p><ul>/)
  assert.match(titled.html, /data-code="echo kept"/, 'code in a note keeps its copy control')
  const untitled = await renderMarkdownBody(':::tip[]\nEmpty titles use the kind.\n:::\n')
  assert.match(untitled.html, /<p class="reading-note__title">Tip<\/p><p>Empty titles use the kind.<\/p>/)
  // A title image goes through the build's image resolver, like any article image.
  const pictured = await renderMarkdownBody(':::note[![Diagram](./diagram.png)]\nx\n:::\n', { image: async src => ({ src: `/_astro/${src.slice(2, -4)}.abc123.png`, width: 10, height: 5 }) })
  assert.match(pictured.html, /<p class="reading-note__title"><img src="\/_astro\/diagram\.abc123\.png" alt="Diagram" width="10" height="5"><\/p>/, 'an image-only title keeps its resolved image')
  const literal = await renderMarkdownBody(':::note[# **Heading**]\nx\n:::\n\n:::tip[- **Item**]\ny\n:::\n')
  assert.match(literal.html, /<p class="reading-note__title"># <strong>Heading<\/strong><\/p>/, 'a title is inline Markdown')
  assert.match(literal.html, /<p class="reading-note__title">- <strong>Item<\/strong><\/p>/)
  const bom = await renderMarkdownBody('﻿:::note\nAfter a byte order mark.\n:::\n')
  assert.equal(bom.html, '<aside class="reading-note reading-note--note"><p class="reading-note__title">Note</p><p>After a byte order mark.</p></aside>')
  for (const ending of ['\r', '\r\n']) {
    const lines = await renderMarkdownBody([':::note', 'Other line endings.', ':::', '## After', ''].join(ending))
    assert.match(lines.html, /^<aside class="reading-note reading-note--note"><p class="reading-note__title">Note<\/p><p>Other line endings.<\/p><\/aside>\s*<div class="sl-heading-wrapper level-h2"><h2 id="after">After<\/h2>/)
  }
  const prose = await renderMarkdownBody(':::tip[export a report]\nThen import it.\n:::\n')
  assert.match(prose.html, /<p class="reading-note__title">export a report<\/p><p>Then import it.<\/p>/, 'a title is prose, not an MDX statement')
  const formatted = await renderMarkdownBody(':::tip[*export a report*]\nx\n:::\n\n:::note[[guide](/guide)export a report]\ny\n:::\n')
  assert.match(formatted.html, /<p class="reading-note__title"><em>export a report<\/em><\/p>/, 'the title exception holds inside inline formatting')
  assert.match(formatted.html, /<p class="reading-note__title"><a href="\/guide">guide<\/a>export a report<\/p>/)
  await assert.rejects(renderMarkdownBody(':::note\nexport const unsafe = 1\n:::\n'), /Executable MDX is unsupported/)
  await assert.rejects(renderMarkdownBody('<p class="reading-note__title">export const unsafe = 1</p>\n'), /Executable MDX is unsupported/)
  const nested = await renderMarkdownBody('> :::warning\n> Quoted **note**.\n> :::\n\n- item\n\n  :::tip[Listed]\n  Inside.\n  :::\n')
  assert.match(nested.html, /^<blockquote>\s*<aside class="reading-note reading-note--warning"><p class="reading-note__title">Warning<\/p><p>Quoted <strong>note<\/strong>.<\/p><\/aside>\s*<\/blockquote>/)
  assert.match(nested.html, /<li>\s*<p>item<\/p>\s*<aside class="reading-note reading-note--tip"><p class="reading-note__title">Listed<\/p><p>Inside.<\/p><\/aside>\s*<\/li>/)
  const html = await renderMarkdownBody(':::note\n<div>Raw HTML last.</div>\n:::\n## After\n\n> :::tip\n> <div>Quoted.</div>\n> :::\n> Still quoted.\n')
  assert.match(html.html, /<div>Raw HTML last.<\/div><\/aside>\s*<div class="sl-heading-wrapper level-h2"><h2 id="after">After<\/h2>/, 'a note ending in HTML keeps the next heading')
  assert.match(html.html, /<div>Quoted.<\/div><\/aside>\s*<p>Still quoted.<\/p>\s*<\/blockquote>/)
  const referenced = await renderMarkdownBody(':::note[See [the guide][g]]\nBody.\n:::\n\n[G]: https://example.com/guide "Guide"\n')
  assert.match(referenced.html, /<p class="reading-note__title">See <a href="https:\/\/example.com\/guide" title="Guide">the guide<\/a><\/p>/, "a title resolves the document's link definitions")
  const entities = await renderMarkdownBody(':::note[[k]]\nx\n:::\n\n[k]\n\n[k]: /x?v=&amp;amp;copy; "a &amp;amp; b"\n')
  const links = entities.html.match(/<a [^>]*>/g) ?? []
  assert.equal(links.length, 2)
  assert.equal(links[0], links[1], 'a title links exactly where the same reference does')
  const references = String.raw`[one][a\]b] [two][A&amp;B] [three][c\\d]`
  const labelled = await renderMarkdownBody(`:::note[${references}]\nx\n:::\n\n${references}\n\n` + String.raw`[a\]b]: /one
[A&amp;B]: /two
[c\\d]: /three
`)
  const labelledLinks = labelled.html.match(/<a [^>]*>[^<]*<\/a>/g) ?? []
  assert.deepEqual(labelledLinks.slice(3), ['<a href="/one">one</a>', '<a href="/two">two</a>', '<a href="/three">three</a>'])
  assert.deepEqual(labelledLinks.slice(0, 3), labelledLinks.slice(3), 'a title matches labels with escapes and entities as the document does')
  const indented = await renderMarkdownBody(':::note\n- <div>Listed HTML.</div>\n  :::\n## After\n\n- :::tip\n  Item note.\n  :::\n- plain\n')
  assert.match(indented.html, /<li>\s*<div>Listed HTML.<\/div>\s*<\/li>\s*<\/ul><\/aside>\s*<div class="sl-heading-wrapper level-h2"><h2 id="after">After<\/h2>/, 'an indented closing fence closes its own note')
  assert.match(indented.html, /<li>\s*<aside class="reading-note reading-note--tip"><p class="reading-note__title">Tip<\/p><p>Item note.<\/p><\/aside>\s*<\/li>\s*<li>plain<\/li>/, 'a note in a tight list keeps its paragraphs, and the list stays tight')
})

void test('prose that looks like a directive renders as ordinary Markdown, and unknown blocks fail closed', async () => {
  const { renderMarkdownBody } = await import('../../src/data/markdown.mjs')
  const { html } = await renderMarkdownBody('Æ 🎉 open localhost:8080, pull :latest, :abbr[**x**]{title=y} and smile :D\n\n::leaf[kept]\n')
  assert.equal(html, '<p>Æ 🎉 open localhost:8080, pull :latest, :abbr[<strong>x</strong>]{title=y} and smile :D</p>\n<p>::leaf[kept]</p>')
  // A `::name` line stays part of its paragraph, list item, hard break or heading.
  const lines = await renderMarkdownBody('First line\n::before\n::after\nLast line\n\n> Quoted\n> ::marker\n\n::lead\nThen text.\n\n- item\n  ::x\n  more\n- ::y\n')
  assert.equal(lines.html, '<p>First line\n::before\n::after\nLast line</p>\n<blockquote>\n<p>Quoted\n::marker</p>\n</blockquote>\n<p>::lead\nThen text.</p>\n<ul>\n<li>item\n::x\nmore</li>\n<li>::y</li>\n</ul>')
  const blocks = await renderMarkdownBody('Broken  \n::line\n\n::heading\n---\n')
  assert.match(blocks.html, /^<p>Broken<br>\n::line<\/p>/)
  assert.match(blocks.html, /<h2 id="heading">::heading<\/h2>/)
  await assert.rejects(renderMarkdownBody(':::details\nHidden.\n:::\n'), /Unsupported Markdown directive/)
  await assert.rejects(renderMarkdownBody(':::note\nNever closed.\n'), /Unclosed Markdown note/)
  await assert.rejects(renderMarkdownBody(':::note[<div>Block</div>]\nx\n:::\n'), /Markdown note title must be inline Markdown/)
  for (const authored of ['<aside data-note="unknown">Authored.</aside>', '<aside data-note="note" data-note-titled="true"><div>Authored.</div></aside>']) {
    assert.equal((await renderMarkdownBody(authored)).html, authored, 'authored HTML stays as written')
  }
})

void test('the reading bridge preserves actual prose, bookmarks, dates and title-labelled neighbours', async () => {
  const { extractReading } = await adapter()
  const reading = extractReading(fixture, post)
  assert.match(reading.html, /Complete <strong>authored<\/strong> prose/)
  assert.deepEqual(reading.headings, [{ id: 'the-problem', title: 'The problem', level: 2 }])
  assert.equal(reading.modified, '2026-10-09T00:09:33.000Z')
  assert.deepEqual(reading.adjacent, [{ rel: 'prev', href: 'https://devantler.tech/blog/newer/', title: 'A newer article' }, { rel: 'next', href: 'https://devantler.tech/blog/older/', title: 'An older article' }])
  assert.doesNotMatch(reading.html, /<script/, 'the body cannot bring the old framework runtime into the candidate')
})

void test('each authored article uses its own canonical route and relative destinations', async () => {
  const { extractReading } = await adapter()
  const html = fixture.replaceAll('building-ksail-from-shell-to-dotnet-to-go', 'another-article').replace('<strong>authored</strong>', '<a href="../welcome/">authored</a>')
  const reading = extractReading(html, { ...post, href: 'https://devantler.tech/blog/another-article/' })
  assert.match(reading.html, /href="https:\/\/devantler.tech\/blog\/welcome\/"/)
})

void test('a complete prose-only article needs neither headings nor clipboard controls', async () => {
  const { extractReading } = await adapter()
  const html = fixture.replace(/<h2[\s\S]*?<\/script>/, '')
  const reading = extractReading(html, post)
  assert.deepEqual(reading.headings, [])
  assert.match(reading.html, /Complete <strong>authored<\/strong> prose/)
})

void test("the renderer's comment-only shell instructions retain their deliberately empty copy payload", async () => {
  const { extractReading } = await adapter()
  const html = fixture.replaceAll('echo hello', '# instructions').replaceAll('echo world', '# continued instructions').replace('data-code="# instructions&#127;# continued instructions"', 'data-code=""')
  assert.match(extractReading(html, post).html, /data-code=""/)
})

void test('every native table gets its own named keyboard-scrollable boundary without changing cells', async () => {
  const { extractReading } = await adapter()
  const table = '<table style="min-width:800px"><thead><tr><th>Comparison</th><th>Details</th></tr></thead><tbody><tr><td>VeryLongUnbrokenValue</td><td>Retained content</td></tr></tbody></table>'
  const html = fixture.replace('<p>Complete', `${table}${table}<p>Complete`)
  const reading = extractReading(html, post)
  assert.equal((reading.html.match(/class="reading-table" tabindex="0" role="region" aria-label="Scrollable table"/g) ?? []).length, 2)
  assert.equal((reading.html.match(new RegExp(table, 'g')) ?? []).length, 2, 'native table/header/cell semantics and content are retained')
})

const diagrams = ['flowchart LR\n A["First"] --> B["Second"]', 'mindmap\n root((Work))\n  Review\n  Deliver']
const withDiagrams = fixture.replace('<p>Complete', `<pre class="mermaid">${diagrams[0]}</pre><pre class="mermaid">${diagrams[1]}</pre><p>Complete`)

void test('real diagrams are bound to authored definitions independently of ordinary copy controls', async () => {
  const { extractReading } = await adapter()
  const reading = extractReading(withDiagrams, post, diagrams)
  assert.deepEqual(reading.diagrams.map((diagram: { source: string }) => diagram.source), diagrams)
  assert.equal(new Set(reading.diagrams.map((diagram: { id: string }) => diagram.id)).size, 2)
  assert.equal((reading.html.match(/class="reading-diagram"/g) ?? []).length, 2)
  assert.equal((reading.html.match(/<summary>Diagram text<\/summary>/g) ?? []).length, 2)
  assert.equal((reading.html.match(/data-code=/g) ?? []).length, 1, 'ordinary code keeps its actual copy payload')
})

for (const [name, html, authored] of [
  ['empty diagram', withDiagrams.replace(diagrams[0], ''), ['', diagrams[1]]],
  ['whitespace-only diagram', withDiagrams.replace(diagrams[0], ' \n\t'), [' \n\t', diagrams[1]]],
  ['missing second diagram', withDiagrams.replace(`<pre class="mermaid">${diagrams[1]}</pre>`, ''), diagrams],
  ['changed diagram', withDiagrams.replace('B["Second"]', 'B["Wrong"]'), diagrams],
  ['unrecorded diagram', withDiagrams, []],
  ['unexpected interactive diagram child', withDiagrams.replace('A["First"]', '<button data-code="hello">First</button>'), diagrams]
] as const) {
  void test(`diagram projection rejects ${name}`, async () => {
    const { extractReading } = await adapter()
    assert.throws(() => extractReading(html, post, authored), /Journal diagram/)
  })
}

for (const [name, mutate] of [
  ['missing body', (v: string) => v.replace('sl-markdown-content', 'missing-body')],
  ['wrong article', (v: string) => v.replace('A real article |', 'Another article |')],
  ['missing bookmark', (v: string) => v.replace('id="the-problem"', '')],
  ['duplicate bookmark', (v: string) => v.replace('</h2>', '</h2><h3 id="the-problem">Duplicate</h3>')],
  ['missing copy payload', (v: string) => v.replace('data-code="echo hello&#127;echo world"', '')],
  ['empty copy payload', (v: string) => v.replace('echo hello&#127;echo world', '')],
  ['unreviewed script', (v: string) => v.replace('/_astro/ec.fixture.js', '/unreviewed.js')],
  ['missing committed date', (v: string) => v.replace('datetime="2026-10-09T00:09:33.000Z"', '')]
] as const) {
  void test(`incomplete or unsupported reading input fails closed: ${name}`, async () => {
    const { extractReading } = await adapter()
    assert.throws(() => extractReading(mutate(fixture), post), /Journal/)
  })
}
