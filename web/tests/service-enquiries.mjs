import assert from "node:assert/strict";

export const serviceEnquiries = {
  websites: {
    en: { title: "Fixed-price website development", subject: "Fixed-price website enquiry" },
    da: { title: "Få lavet en hjemmeside til fast pris", subject: "Forespørgsel om hjemmeside til fast pris" },
  },
  "web-apps": {
    en: { title: "Fixed-price web app development", subject: "Fixed-price web app enquiry" },
    da: { title: "Få lavet en webapp til fast pris", subject: "Forespørgsel om webapp til fast pris" },
  },
  integrations: {
    en: { title: "Fixed-price systems integration", subject: "Systems integration enquiry" },
    da: { title: "Systemintegration til fast pris", subject: "Forespørgsel om systemintegration" },
  },
};

/** @param {string} html @param {string} route @param {string} locale @param {{title: string, subject: string}} offer */
export function checkServiceEnquiry(html, route, locale, offer) {
  assert.ok(html.includes(`<html lang="${locale}">`), `${route} has the expected language`);
  assert.equal(html.match(/<h1\b[^>]*>([^<]+)<\/h1>/)?.[1], offer.title, `${route} has its localized heading`);
  const href = html.match(/href="(mailto:[^"]+\?subject=[^"]+)"/)?.[1];
  assert.ok(href, `${route} has a native email enquiry`);
  const enquiry = new URL(href.replaceAll("&amp;", "&"));
  assert.equal(enquiry.pathname, "ned@devantler.tech", `${route} addresses the company`);
  assert.equal(enquiry.searchParams.get("subject"), offer.subject, `${route} has its localized enquiry subject`);
  return enquiry;
}
