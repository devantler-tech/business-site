<script lang="ts">
  import "#lib/supporting.css";
  import type { OfferInquiry } from "#lib/offer-page.server.ts";

  let { inquiry }: { inquiry: OfferInquiry } = $props();
</script>

<!-- The questions and the address are plain text, so a visitor whose mail is not an app on this device can still write. -->
<section aria-labelledby="closing-title">
  <h2 id="closing-title">{inquiry.title}</h2>
  <p>{inquiry.intro}</p>
  <ul>{#each inquiry.questions as question (question)}<li>{question}</li>{/each}</ul>
  <p><a class="inquiry" href={inquiry.href}>{inquiry.label}</a></p>
  <p>{inquiry.withoutApp}</p>
</section>
