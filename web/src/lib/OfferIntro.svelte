<script lang="ts">
  let { offer, inquiryHref }: { offer: { title: string; intro: string; inquiryLabel: string }; inquiryHref: string } = $props();
</script>

<h1>{offer.title}</h1>
<p>{offer.intro}</p>
<p><a class="inquiry" href={inquiryHref}>{offer.inquiryLabel}</a></p>
