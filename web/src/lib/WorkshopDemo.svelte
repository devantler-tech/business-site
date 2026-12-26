<script lang="ts">
  import type { workshopCase } from "../../../src/components/business/workshop-case";

  let { copy }: { copy: Omit<(typeof workshopCase)["en" | "da"], "subject" | "inquiryPrompt"> } = $props();
</script>

<details
  id="workshop-demo"
  data-workshop-demo
  data-attending={copy.attending}
  data-declined={copy.declined}
  data-requested={copy.requested}
  data-none={copy.none}
  data-saved-attending={copy.savedAttending}
  data-saved-with-room={copy.savedWithRoom}
  data-saved-declined={copy.savedDeclined}
>
  <summary>{copy.tryDemo}</summary>
  <div class="workflow">
    <div>
      <p>{copy.demoIntro}</p>
      <p data-demo-fallback>{copy.fallback}</p>
      <fieldset hidden>
        <legend>{copy.question}</legend>
        <label><input type="radio" name="workshop-attendance" value="attend" />{copy.attend}</label>
        <label><input type="radio" name="workshop-attendance" value="decline" />{copy.decline}</label>
        <label data-room-option hidden><input type="checkbox" disabled />{copy.requestRoom}</label>
        <button type="button" disabled>{copy.save}</button>
      </fieldset>
      <p class="feedback" role="status"></p>
    </div>
    <div>
      <table>
        <caption>{copy.organiser}</caption>
        <thead>
          <tr><th scope="col">{copy.participant}</th><th scope="col">{copy.response}</th><th scope="col">{copy.room}</th></tr>
        </thead>
        <tbody>
          <tr><th scope="row">{copy.sampleA}</th><td>{copy.attending}</td><td>{copy.requested}</td></tr>
          <tr><th scope="row">{copy.sampleB}</th><td>{copy.declined}</td><td>{copy.none}</td></tr>
          <tr class="demo-row"><th scope="row">{copy.yourResponse}</th><td data-demo-response>{copy.pending}</td><td data-demo-room>{copy.none}</td></tr>
        </tbody>
      </table>
      <button type="button" data-demo-download={copy.filename} hidden>{copy.download}</button>
    </div>
  </div>
</details>

<style>
  details { scroll-margin-top: 1.5rem; margin-block: 1rem .5rem; border-block: 1px solid var(--line); }
  summary { min-height: 44px; padding-block: .7rem; font-weight: 650; color: var(--accent); cursor: pointer; }
  .workflow { display: grid; grid-template-columns: minmax(0, .9fr) minmax(0, 1.1fr); gap: 1.5rem 2rem; padding: 1rem; background: var(--paper); }
  .workflow p { margin: 0 0 .75rem; }
  fieldset { border: 0; padding: 0; margin: 0; min-width: 0; }
  legend, caption { font-weight: 650; }
  label { display: flex; align-items: center; gap: .65rem; min-height: 44px; }
  input { flex: none; inline-size: 1.1rem; block-size: 1.1rem; margin: 0; accent-color: var(--accent); }
  button { min-height: 44px; margin-block: .65rem .25rem; padding: .45rem .8rem; font: inherit; font-weight: 650; color: var(--accent); background: transparent; border: 1px solid currentColor; border-radius: 6px; cursor: pointer; }
  button:disabled { color: var(--muted); cursor: default; }
  summary:focus-visible, button:focus-visible, input:focus-visible { outline: 3px solid var(--accent); outline-offset: 3px; }
  .workflow .feedback { margin: .35rem 0 0; }
  table { inline-size: 100%; border-collapse: collapse; text-align: start; font-size: .9rem; }
  caption { text-align: start; margin-bottom: .35rem; }
  th, td { padding: .5rem .3rem; text-align: start; vertical-align: top; border-bottom: 1px solid var(--line); overflow-wrap: anywhere; }
  .demo-row { border-inline-start: 3px solid var(--accent); }
  [hidden] { display: none; }
  @media (max-width: 650px) {
    .workflow { grid-template-columns: minmax(0, 1fr); padding: .75rem; }
  }
</style>
