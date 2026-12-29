<script lang="ts">
  import CustomerScope from "#lib/CustomerScope.svelte";
  import PageOpening from "#lib/PageOpening.svelte";
  import Shell from "#lib/Shell.svelte";
  import type { load } from "./+page.server";
  let { data }: { data: ReturnType<typeof load> } = $props();
</script>

<Shell locale={data.locale} title={data.about.title} description={data.about.description}>
  <main id="main" tabindex="-1" class="container supporting-page">
    <PageOpening title={data.about.title} intro={data.about.intro} />
    <section class="founder" aria-labelledby="founder-title">
      <enhanced:img
        src="../../../../../src/assets/profile.jpg?w=320;600"
        alt="Nikolai Emil Damm"
        sizes="(max-width: 760px) 320px, 320px"
        fetchpriority="high"
      />
      <div>
        <p class="role">{data.about.founderRole}</p>
        <h2 id="founder-title">Nikolai Emil Damm</h2>
        <p>{data.about.founderText}</p>
        <p>{data.about.founderNote}</p>
      </div>
    </section>
    <section aria-labelledby="approach-title">
      <h2 id="approach-title">{data.about.approachTitle}</h2>
      <div class="principles">
        {#each data.about.principles as item}<article>
            <h3>{item.title}</h3>
            <p>{item.text}</p>
          </article>{/each}
      </div>
    </section>
    <section class="background" aria-labelledby="background-title">
      <h2 id="background-title">{data.about.backgroundTitle}</h2>
      <p>{data.about.backgroundBeforeProjects}<a href={data.locale === "da" ? "/da/projects/" : "/projects/"}>{data.about.backgroundProjects}</a>{data.about.backgroundAfterProjects}</p>
      <div class="links">
        <a href="/pdfs/nikolai-emil-damm-cv.pdf" download>{data.about.cv}</a><a
          href="/blog/">{data.locale === "da" ? "Læs journalen (engelsk)" : "Read the Journal"}</a
        >
      </div>
    </section>
    <CustomerScope locale={data.locale} href={`${data.locale === "da" ? "/da/" : "/"}#contact`} label={data.about.contact} />
  </main>
</Shell>

<style>
  .supporting-page {
    padding-block: 4rem;
  }
  h2 {
    font-size: clamp(1.6rem, 3vw, 2.2rem);
  }
  h3 {
    font-size: 1.2rem;
  }
  section {
    padding-block: 2.5rem;
    border-top: 1px solid var(--line);
  }
  .founder {
    display: grid;
    grid-template-columns: 320px minmax(0, 1fr);
    gap: 4rem;
    align-items: center;
  }
  .founder :global(img) {
    width: 100%;
    height: auto;
    aspect-ratio: 5 / 6;
    object-fit: cover;
    border-radius: 8px;
    border: 1px solid var(--line);
  }
  .founder p:not(.role) {
    margin-top: 1.2rem;
    max-width: 660px;
  }
  .role {
    color: var(--accent);
    font-size: 0.85rem;
    margin-bottom: 0.5rem;
  }
  .principles {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 2.5rem;
    margin-top: 2rem;
  }
  .principles p {
    margin-top: 1rem;
    font-size: 0.95rem;
  }
  .background > p {
    margin-top: 1.2rem;
    max-width: 760px;
  }
  .links {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem 2rem;
    margin-top: 1.25rem;
  }
  a {
    color: var(--accent);
    text-underline-offset: 0.2em;
  }
  .background > p a {
    text-decoration: underline;
  }
  .links a {
    display: inline-flex;
    align-items: center;
    min-height: 44px;
  }
  @media (max-width: 760px) {
    .supporting-page {
      padding-block: 2.5rem;
    }
    .founder,
    .principles {
      grid-template-columns: 1fr;
      gap: 1.5rem;
    }
    .founder :global(img) {
      max-width: 320px;
    }
    .supporting-page :global(.opening) {
      padding-bottom: 2rem;
    }
    section {
      padding-block: 2rem;
    }
  }
</style>
