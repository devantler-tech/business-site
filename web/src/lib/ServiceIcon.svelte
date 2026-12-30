<script lang="ts">
  import type { Service } from "../../../src/components/business/service-navigation";

  let { name }: { name: Service | "prices" } = $props();
  const shapes = {
    websites: "M3 5.5h18v13H3zM3 9.5h18M6 7.5h.01M8.5 7.5h.01",
    "web-apps": "M4 4h16v16H4zM8 9l1.5 1.5L12 8M8 15l1.5 1.5L12 14M15 9.5h2M15 15.5h2",
    integrations: "M9 8H6a4 4 0 0 0 0 8h3M15 8h3a4 4 0 0 1 0 8h-3M8.5 12h7",
    hosting: "M4 4h16v6H4zM4 14h16v6H4zM8 7h.01M8 17h.01M12 7h4M12 17h4",
    prices: "M4 12V4h8l8 8-8 8zM8 8h.01",
  };
</script>

<svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d={shapes[name]} /></svg>
