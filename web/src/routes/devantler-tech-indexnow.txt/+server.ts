import { indexNowKey } from "../../public-routes.ts";

export const prerender = true;
/** Shows search engines that this site sent its own update notice. The key is public by design. */
export const GET = () => new Response(indexNowKey,{headers:{"Content-Type":"text/plain; charset=utf-8"}});
