import { XMLBuilder } from "fast-xml-parser";
import { danishJournal } from "../components/business/journal-config.js";

const builder = new XMLBuilder({ ignoreAttributes: false, suppressBooleanAttributes: false, suppressEmptyNode: true });

/** Render the articles visible in the Danish Journal at the build's publication time.
 * @param {Pick<import("./journal.mjs").JournalPost, "title" | "description" | "href" | "date">[]} posts
 * @returns {string | null}
 */
export function danishJournalFeed(posts) {
  if (!posts.length) return null;

  return builder.build({
    "?xml": { "@_version": "1.0", "@_encoding": "UTF-8" },
    rss: {
      "@_version": "2.0",
      "@_xmlns:atom": "http://www.w3.org/2005/Atom",
      channel: {
        title: `Devantler Tech | ${danishJournal.title}`,
        description: danishJournal.intro,
        link: "https://devantler.tech/da/blog/",
        language: "da",
        "atom:link": {
          "@_rel": "self",
          "@_type": "application/rss+xml",
          "@_href": "https://devantler.tech/da/blog/rss.xml",
        },
        item: posts.map(post => ({
          title: post.title,
          link: post.href,
          guid: { "@_isPermaLink": "true", "#text": post.href },
          description: post.description,
          pubDate: new Date(post.date).toUTCString(),
        })),
      },
    },
  });
}
