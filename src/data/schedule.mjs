/** The front page says "Open for new projects" from the launch on. */
export const openForProjectsFrom = "2027-01-14T17:00:00+01:00";

/** The website page offers a free check of the website an owner already has from here on (#1990). */
export const websiteCheckFrom = "2027-01-19T07:00:00+01:00";

/** The page about websites for coaches and therapists appears from here on (#2067). */
export const coachPageFrom = "2027-01-26T07:00:00+01:00";

/** The pages about web apps and integrations answer the questions about cost from here on (#2309). It follows the
 * readings of 20 and 22 January, and shares its moment with the page above, so the package needs no extra version. */
export const serviceAnswersFrom = "2027-01-26T07:00:00+01:00";

/** Each price also says what it is without VAT from here on, because companies compare prices that way (#2441).
 * It follows the same readings and shares the same moment. */
export const netPricesFrom = "2027-01-26T07:00:00+01:00";

/** The public pages stop showing the introductory offer from here on, when the portal stops giving it. */
export const launchOfferEnds = "2027-04-01T00:00:00+02:00";

const moment = /^(\d{4})-(\d{2})-(\d{2})T([01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:Z|[+-](?:0\d|1[0-4]):[0-5]\d)$/;

/** Read an exact moment. Every value must name its own UTC offset, so no build machine's time zone decides.
 * @param {unknown} value @param {string} name @returns {number} */
export function parseMoment(value, name) {
  const parts = typeof value === "string" ? moment.exec(value) : null;
  if (!parts) throw new Error(`${name} must be quoted text such as "2027-01-01T09:00:00+01:00"`);
  const [year, month, day] = parts.slice(1, 4).map(Number);
  // JavaScript would silently read 31 February as 3 March.
  if (month < 1 || month > 12 || day < 1 || day > new Date(Date.UTC(year, month, 0)).getUTCDate()) throw new Error(`${name} must be a real date`);
  return Date.parse(String(value));
}

/** The moment this build shows the site at, which is now unless it is set. The packager sets it once
 * for the ordinary site and once for every later version, and the server chooses between them.
 * @param {string|undefined} value @returns {number} */
export function siteMoment(value = process.env.PUBLIC_SITE_AT) {
  return value === undefined || value === "" ? Date.now() : parseMoment(value, "PUBLIC_SITE_AT");
}

/** @param {string} from @param {number} at */
export const isVisible = (from, at = siteMoment()) => parseMoment(from, "Visible-from time") <= at;

/** Whether the introductory offer still counts. @param {number} at */
export const launchOffered = (at = siteMoment()) => !isVisible(launchOfferEnds, at);
